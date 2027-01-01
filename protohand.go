// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"go/ast"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/forgecart/test-impact/internal/protofile"
)

// Which tests a changed proto file can reach that executed none of the code
// generated from it.
//
// Such a test holds no message of the file. What the file declares it can still
// have at hand, in one of three places:
//
//   - In its process. The package generated from the file registers all that the
//     file declares as a process starts, and a binary that links the package has
//     it there: a test that holds the rpcs of every service against a table of its
//     own lists the files of the registry (RangeFiles), and one that renders a page
//     of a service does so by the variable of the file's descriptor, by gRPC's
//     description of the service (OrderService_ServiceDesc) or by its full name.
//     None of them calls a function that was generated. So of the tests whose
//     binary links the package, those are asked too whether they can meet what
//     changed (meetProtos) that executed, or whose test files hold, code that names
//     one of these (atHand). The variable of a file that imports the changed one
//     counts as well, and so does the way from a message to the file it stands in
//     (ParentFile), for a test that executed code generated from such a file. A
//     function that reads of each file of the registry nothing but its path and its
//     services (Proto.ServicesOnly) has a new one that shows in no service at hand
//     by no list of them (showsInNoService, readsMore).
//   - In a file that a build wrote: a test reads a published set of descriptors, or
//     runs the go command on a package that imports the generated code. Its record
//     says of which directory of generated code it opened a file (readsGenerated).
//   - In a type written by hand that serves one of the file's services or stands in
//     for it, and lacks a method since an rpc came (protoserved.go), or has one
//     more by a generated type that it embeds (protogrown.go).
//
// Two ways are not seen. A library outside the workspace may read the registry of
// its own accord, as a server's reflection service does. And code may look a
// declaration up by a name that it was handed: that a test executed such code says
// nothing of this file, for a server asks the registry so for whatever it serves,
// and each of its tests executes that.

// atHand returns the tests that have at hand in their process what a changed proto
// file declares, each with how, at the levels of s.
func (s *selection) atHand(of *protoChange) *protoSeen {
	if of.places == nil {
		of.places = s.placesOf(of)
	}
	seen := &protoSeen{how: map[int]string{}, withheld: map[int]bool{}, asks: map[int]bool{}}
	for _, p := range of.places {
		tests, binaries := map[int]string{}, map[string]bool{}
		for _, at := range s.ix.linkers[of.dir] {
			if p.tests == nil || p.tests[at] {
				tests[at], binaries[s.in.Map.Tests[at].Package] = of.file, true
			}
		}
		o := s.withoutProtos()
		o.ix, o.keeps = s.ix.among(tests), true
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
		for _, dir := range slices.Sorted(maps.Keys(binaries)) {
			o.testsSee(p, dir)
		}
		asks := len(p.newcomers.hand.services) > 0
		for at := range tests {
			if pick := o.picks[at]; pick != nil {
				seen.how[at], seen.asks[at] = pick.Reason, asks
				delete(seen.withheld, at)
			} else if o.codeReached[at] && seen.how[at] == "" {
				seen.withheld[at], seen.asks[at] = true, asks
			}
		}
	}
	return seen
}

// placesOf makes what atHand asks for: what leads to a changed proto file's
// declarations, for every test, the way up from a message, for those that executed
// code generated from a file that imports it, and the interfaces of the services
// that have other rpcs now, for every test again.
func (s *selection) placesOf(of *protoChange) []*protoSources {
	shared, importers := s.protoSources(), map[int]bool{}
	hand := &inHand{names: map[string]bool{}, every: of.whole != "", changed: map[string]bool{}}
	for _, name := range registryLists {
		hand.names[name] = true
	}
	importing := s.importersOf(of.file)
	if of.whole != "" && len(s.servicesOnly()) > 0 && s.showsInNoService(of.file, importing) {
		// A test that came to the extensions as well ran for its list of the files.
		hand.passes = s.servicesOnly()
		for _, name := range extensionLists {
			hand.names[name] = true
		}
	}
	of.passes = hand.passes
	for file := range importing {
		for _, name := range DescriptorVars(file) {
			hand.names[name] = true
		}
		if dir, _, ok := goPackage(s.in.Source.New(file), s.in.Config); ok && file != of.file {
			for _, f := range s.generatedFuncs(file, dir) {
				for _, at := range s.ix.byFunc[f] {
					importers[at] = true
				}
			}
		}
	}
	for _, src := range append(s.former(of.file), s.in.Source.New(of.file)) {
		f, _ := protofile.Parse(src)
		hand.read(of.file, f, func(d protofile.Declared) bool {
			return of.change.Changed[d.Name()] || of.change.RPCs[d.Name()] || of.held[of.file][d.Name()]
		}, of.change.Members)
		for _, d := range f.Declared() {
			if d.Kind == "service" {
				hand.names[goTypeName(d.Path)+"_ServiceDesc"] = true
			}
		}
	}
	// What holds what changed in another file leads to it: a message by a field, a
	// service by an rpc.
	for file := range s.protoSources().tree {
		if file != of.file && (len(of.held[file]) > 0 || hand.every && importing[file]) {
			f, _ := protofile.Parse(s.in.Source.New(file))
			hand.read(file, f, func(d protofile.Declared) bool { return of.held[file][d.Name()] }, nil)
		}
	}
	asks := &inHand{services: slices.Collect(maps.Keys(s.regrown(of)))}
	s.otherNames(asks)
	var places []*protoSources
	for _, ask := range []struct {
		hand  *inHand
		tests map[int]bool
	}{{hand, nil}, {&inHand{names: map[string]bool{"ParentFile": true}}, importers}, {asks, nil}} {
		p := &protoSources{
			read: true, names: shared.names, tree: shared.tree, changed: map[string]bool{}, tests: ask.tests,
			gained: []gainedProto{{file: of.file, dir: of.dir, pkg: of.pkg}}, sighted: map[string]sighted{}, tested: map[string]tested{},
			newcomers: newcomers{hand: ask.hand, inner: s.packageNamed},
		}
		for _, c := range slices.Concat(s.in.Changes, s.in.Since) {
			p.changed[c.Path] = true
		}
		places = append(places, p)
	}
	return places
}

// registryLists are the methods of a registry that list or count what it holds.
var registryLists = []string{"RangeFiles", "RangeFilesByPackage", "RangeMessages", "RangeEnums", "NumFiles", "NumFilesByPackage", "NumMessages", "NumEnums"}

// extensionLists are those that lead to its extensions without a name: that list or
// count them, or find one by its number.
var extensionLists = []string{"RangeExtensions", "RangeExtensionsByMessage", "NumExtensions", "NumExtensionsByMessage", "FindExtensionByNumber"}

// registryFinds are those that look a name up.
var registryFinds = []string{"FindFileByPath", "FindDescriptorByName", "FindMessageByName", "FindMessageByURL", "FindEnumByName", "FindExtensionByName"}

// inHand is what code names that has at hand what a proto file declares.
type inHand struct {
	// names are the names of Go code that lead to it: registryLists, the variables
	// that generated code has for the file, for its services and for its
	// extensions, and the constants with the names of services and rpcs.
	names map[string]bool
	// texts are the full names of what changed or holds it, by which the registry
	// finds it, and the files' own, without the directories before them.
	texts []string
	// changed are the names of the declarations that changed or hold one that did,
	// of those they stand in, and of the fields, the values and the rpcs that did;
	// every is set where all of the file counts as changed.
	changed map[string]bool
	every   bool
	// services are the names in Go of the services that have other rpcs now, and
	// renamed the names that types of the workspace have for an interface of theirs
	// (asks).
	services []string
	renamed  map[string]bool
	// passes are the functions of Proto.ServicesOnly, by their key, where the file
	// shows in no service: by a call of RangeFiles they do not have it at hand.
	passes map[string]bool
}

// showsInNoService reports whether a proto file that counts as a whole changes what
// no service shows, and so nothing that code reads of the services of all files:
// the change brings it, it declares no service, and none of importing that do, which
// are the files that import it. What a service hands on, its options and the messages
// of its rpcs among it, stands in a file that its own imports. One that cannot be read
// may declare one.
//
// Nor may it take a name, or the number of an extension, that another file has: then
// no process starts that links both.
func (s *selection) showsInNoService(file string, importing map[string]bool) bool {
	if s.in.Source.Old(file) != nil || s.since(file) {
		return false
	}
	came, ok := protofile.Parse(s.in.Source.New(file))
	if !ok {
		return false
	}
	takes := slices.Concat(came.Registers(), came.Numbers())
	for other := range s.protoSources().tree {
		if !s.in.Config.ProtoSource(other) || strings.HasSuffix(other, "/") {
			continue
		}
		f, ok := protofile.Parse(s.in.Source.New(other))
		if !ok || importing[other] && slices.ContainsFunc(f.Declared(), func(d protofile.Declared) bool { return d.Kind == "service" }) {
			return false
		}
		if other != file && slices.ContainsFunc(slices.Concat(f.Registers(), f.Numbers()), func(name string) bool { return slices.Contains(takes, name) }) {
			return false
		}
	}
	return true
}

// servicesOnly returns the functions of Proto.ServicesOnly that the tree under test
// holds and that read no more, by their key. A note names each other one, which says
// nothing.
func (s *selection) servicesOnly() map[string]bool {
	return once(s, "services only", Change{}, func() map[string]bool {
		held := map[string]bool{}
		for _, entry := range s.in.Config.Generated.Proto.ServicesOnly {
			file, name := splitKey(entry.Function)
			const nothing = "generated.proto.servicesOnly: the entry does nothing"
			parsed, err := s.read.syntax.parse(s.in.Source.New(file))
			at := -1
			if err == nil {
				at = slices.IndexFunc(parsed.Decls, func(d ast.Decl) bool {
					fn, ok := d.(*ast.FuncDecl)
					return ok && funcName(fn) == name
				})
			}
			if at < 0 {
				s.note("the tree under test holds no function " + show(entry.Function) + ", which the config lists under " + nothing)
			} else if more := readsMore(parsed.Decls[at].(*ast.FuncDecl)); more != "" {
				s.note(show(entry.Function) + " " + more + ", and the config lists it under " + nothing)
			} else {
				held[entry.Function] = true
			}
		}
		return held
	})
}

// readsMore says what a function has of the registry but the path and the services of
// each file, which it reads in a function literal that it hands to RangeFiles, "" where
// that is all. What the text of the function does not show to be one of these two counts
// as more: a file that it hands on or keeps, a visitor that is written elsewhere.
func readsMore(fn *ast.FuncDecl) (more string) {
	known, lists := map[*ast.Ident]bool{}, false
	ast.Inspect(fn, func(node ast.Node) bool {
		if more != "" {
			return false
		}
		switch x := node.(type) {
		case *ast.CallExpr:
			if by, ok := x.Fun.(*ast.SelectorExpr); ok && by.Sel.Name == "RangeFiles" {
				lists, known[by.Sel], more = true, true, visitsMore(x.Args)
				if of, ok := by.X.(*ast.SelectorExpr); ok && of.Sel.Name == "GlobalFiles" {
					known[of.Sel] = true
				}
			}
		case *ast.Ident:
			if !known[x] && (x.Name == "GlobalFiles" || x.Name == "GlobalTypes" || slices.Contains(slices.Concat(registryLists, extensionLists, registryFinds), x.Name)) {
				more = "asks the registry for more than the services of each file (" + x.Name + ")"
			}
		}
		return more == ""
	})
	if more == "" && !lists {
		return "does not call RangeFiles"
	}
	return more
}

// visitsMore is readsMore for what RangeFiles is handed.
func visitsMore(args []ast.Expr) (more string) {
	if len(args) != 1 {
		return "hands RangeFiles more than a function"
	}
	visitor, ok := args[0].(*ast.FuncLit)
	if !ok {
		return "hands RangeFiles a function that is written elsewhere"
	}
	params := visitor.Type.Params.List
	if len(params) != 1 || len(params[0].Names) != 1 {
		return "reads the services of no file"
	}
	known, services := map[*ast.Ident]bool{}, false
	ast.Inspect(visitor.Body, func(node ast.Node) bool {
		switch x := node.(type) {
		case *ast.CallExpr:
			by, ok := x.Fun.(*ast.SelectorExpr)
			if !ok || by.Sel.Name != "Path" && by.Sel.Name != "Services" {
				break
			}
			if file, ok := by.X.(*ast.Ident); ok && file.Name == params[0].Names[0].Name {
				known[file], services = true, services || by.Sel.Name == "Services"
			}
		case *ast.SelectorExpr:
			known[x.Sel] = true
		case *ast.Ident:
			if x.Name == params[0].Names[0].Name && !known[x] {
				more = "does more with a file than read its path and its services"
			}
		}
		return more == ""
	})
	if more == "" && !services {
		return "reads the services of no file"
	}
	return more
}

// read notes what a version of a proto file declares that counts, and which of the
// members of each differ. Where every is set all that it declares does.
func (h *inHand) read(file string, f protofile.File, counts func(protofile.Declared) bool, members map[string][]string) {
	// A file is registered by its path from one of the directories that the
	// generator was given.
	h.texts = append(h.texts, path.Base(file))
	if h.every {
		h.texts = append(h.texts, f.Registers()...)
		for _, at := range f.Extensions() {
			name := goTypeName(at[len(at)-1:])
			if len(at) > 1 {
				name = goTypeName(at[:len(at)-1]) + "_" + name
			}
			h.names["E_"+name] = true
		}
	}
	full := func(path []string) string { return strings.TrimPrefix(f.Package()+"."+strings.Join(path, "."), ".") }
	for _, d := range f.Declared() {
		if !h.every && !counts(d) {
			continue
		}
		for at := range d.Path {
			h.changed[d.Path[at]] = true
			if d.Kind != "rpc" || at == 0 {
				h.texts = append(h.texts, full(d.Path[:at+1]))
			}
		}
		for _, member := range members[d.Name()] {
			if h.changed[member] = true; d.Kind == "enum" && len(d.Path) == 1 {
				// A value has its name beside the enum, not within it.
				h.texts = append(h.texts, full([]string{member}))
			}
		}
		// The constants that connect's generator has for the names, and gRPC's.
		switch service := goTypeName(d.Path[:1]); d.Kind {
		case "service":
			h.names[service+"Name"] = true
		case "rpc":
			rpc := goTypeName(d.Path[1:])
			h.names[service+"Name"], h.names[service+rpc+"Procedure"], h.names[service+"_"+rpc+"_FullMethodName"] = true, true, true
		}
	}
}

// near reports whether a text of Go code may name any of it.
func (h *inHand) near(src []byte) bool {
	return mentionsAny(src, h.texts...) || mentionsAny(src, h.services...) || mentionsAny(src, slices.Collect(maps.Keys(h.renamed))...) || mentionsAny(src, slices.Collect(maps.Keys(h.names))...)
}

// inDecl says how a declaration of a Go file has it at hand, "" where it does not:
// one of passes has not by a list of the files. This version of it is asked, which may
// be another than the one of the tree under test.
func (h *inHand) inDecl(file string, decl ast.Decl) string {
	fn, ok := decl.(*ast.FuncDecl)
	return h.in(decl, true, ok && h.passes[FuncKey(file, funcName(fn))] && readsMore(fn) == "")
}

// in says how a part of a Go file has it at hand, "" where it does not. What a
// name in the text looks one other declaration up by leads to that one alone. A
// function literal is asked where literals is set, and RangeFiles is not where passes
// is.
func (h *inHand) in(part ast.Node, literals, passes bool) (how string) {
	ast.Inspect(part, func(node ast.Node) bool {
		if how == "" {
			how = h.asks(node)
		}
		if how != "" {
			return false
		}
		switch x := node.(type) {
		case *ast.FuncLit:
			return literals
		case *ast.CallExpr:
			if by, ok := x.Fun.(*ast.SelectorExpr); ok && by.Sel.Name == "ByName" && len(x.Args) == 1 {
				if name, shown := literalName(x.Args[0]); shown && !h.every && !h.changed[name] {
					return false
				}
			}
		case *ast.Ident:
			if h.names[x.Name] && !(passes && x.Name == "RangeFiles") {
				how = "names " + x.Name
			}
		case *ast.BasicLit:
			if name := h.text(x.Value); name != "" {
				how = "holds the name " + name + " in a text"
			}
		}
		return how == ""
	})
	return how
}

// text returns which of texts a text holds, "" for none: with no letter behind it,
// or as the service in the path of a call ("orders.v1.OrderService/Place") of an
// rpc that changed.
func (h *inHand) text(text string) string {
	for _, name := range h.texts {
		for rest := text; ; {
			at := strings.Index(rest, name)
			if at < 0 {
				break
			}
			rest = rest[at+len(name):]
			end := 0
			for end < len(rest) && wordByte(rest[end]) {
				end++
			}
			if end > 0 {
				continue
			}
			rpc, call := strings.CutPrefix(rest, "/")
			for end < len(rpc) && wordByte(rpc[end]) {
				end++
			}
			if !call || end == 0 || h.every || h.changed[rpc[:end]] {
				return name
			}
		}
	}
	return ""
}

// namers returns a declaration with those of its group alone that have it at hand:
// a function literal that does is no value of a variable's, but for a test file,
// whose tests have no record of their own of what they hold.
func (h *inHand) namers(decl ast.Decl, test bool) ast.Decl {
	group, ok := decl.(*ast.GenDecl)
	if !ok {
		return decl
	}
	return &ast.GenDecl{Tok: group.Tok, Specs: slices.DeleteFunc(slices.Clone(group.Specs), func(spec ast.Spec) bool { return h.in(spec, test, false) == "" })}
}

// importersOf returns a proto file with those of the tree that import it, directly
// or through others. One that cannot be read may.
func (s *selection) importersOf(file string) map[string]bool {
	imports := map[string][]string{}
	for other := range s.protoSources().tree {
		if !s.in.Config.ProtoSource(other) || strings.HasSuffix(other, "/") {
			continue
		}
		f, ok := protofile.Parse(s.in.Source.New(other))
		if imports[other] = f.Imports; !ok {
			imports[other] = []string{file}
		}
	}
	found := map[string]bool{file: true}
	for queue := []string{file}; len(queue) > 0; queue = queue[1:] {
		for other, names := range imports {
			if !found[other] && slices.ContainsFunc(names, func(name string) bool { return strings.HasSuffix("/"+queue[0], "/"+name) }) {
				found[other], queue = true, append(queue, other)
			}
		}
	}
	return found
}

// readsGenerated picks the tests that read as files what may be generated from a
// changed proto file: those that opened a file in the directory its Go code goes
// to, or in one below or above it, or in another directory of generated code
// (generated.dirs) that is not known to hold the Go code of other proto files or
// of typed queries, and those that executed a package which embeds a file of such
// a directory. A test that listed one, and opened no file in it, can tell the two
// versions apart where a file more may be generated, or one less, as a generator
// does that writes one for each message; and one whose record is older than
// CoverVersion 3 may have opened any file below. A comment changes the files, for a
// generator may copy it, and not which there are.
func (s *selection) readsGenerated(of *protoChange) bool {
	p, reached := s.protoSources(), false
	lists := of.whole != "" || of.change.Moved || !of.same && s.in.Map.CoverVersion < CoverVersion
	// known are the packages of the Go code of proto files and of typed queries.
	known := append(slices.Collect(maps.Keys(p.clauses)), slices.Collect(maps.Keys(s.queryPackages()))...)
	for _, entries := range s.typed().entries {
		for _, entry := range entries {
			known = append(known, entry.outs...)
		}
	}
	for file := range p.tree {
		if out, ok := s.in.Config.sqlcConfig(file); ok {
			known = append(known, out)
		}
	}
	along := func(dir, other string) bool {
		return strings.HasPrefix(dir+"/", other+"/") || strings.HasPrefix(other+"/", dir+"/")
	}
	why := func(dir string) string {
		switch {
		case along(dir, of.dir):
			return ", where code generated from " + of.file + " stands, which changed"
		case !s.in.Config.GeneratedDir(dir), slices.ContainsFunc(known, func(other string) bool { return along(dir, other) }):
			return ""
		}
		return ", where what is generated from " + of.file + ", which changed, may stand"
	}
	for _, file := range slices.Sorted(maps.Keys(s.ix.readers)) {
		dir, listed := strings.CutSuffix(file, "/")
		if !listed {
			dir = strings.TrimSuffix(file, "/*")
		}
		if dir == file || inTestdata(file) {
			continue
		}
		// One that git tracks for what else it holds, as that of the module does,
		// lists nothing that was generated.
		if listed && (!lists || p.tree[file] && !s.in.Config.GeneratedDir(dir)) {
			continue
		}
		if stands := why(dir); stands != "" {
			for _, at := range s.ix.readers[file] {
				reached = s.pick(at, s.ix.opened(at, file)+stands) || reached
			}
		}
	}
	for _, dir := range slices.Sorted(maps.Keys(s.in.Map.Packages)) {
		for _, file := range s.in.Map.Packages[dir].Embeds {
			if stands := why(path.Dir(file)); !of.same && !p.tree[file] && stands != "" {
				reached = s.pickFuncs(s.ix.byDir[dir], func(string) string {
					return "executed the package " + dir + ", which embeds " + file + stands
				}) || reached
			}
		}
	}
	return reached
}
