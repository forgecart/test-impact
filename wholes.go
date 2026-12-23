// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
)

// A struct type that gained or lost fields.
//
// Every function that names the type, and every type that holds it, changed
// with it. But a function reads the fields it names, and none that was there
// names a field that came or went: it did not compile before, or would not
// now. A test can tell the difference only where something reads a value of
// the type whole, whatever its fields are:
//
//   - code that gets the value as an interface and looks into it by
//     reflection, as fmt and encoding/json do;
//   - code outside the workspace, which is not read here;
//   - a comparison of interfaces, or a map with keys of an interface type,
//     which fails where the value cannot be compared any more;
//   - unsafe, and what measures memory;
//   - tests that a test starts in a child process, for a recording may not
//     hold what they execute there;
//
// or where the name of the field had a meaning before: the type, or one that
// embeds it, has a field or a method of that name from a type that it embeds
// too.
//
// What reads a value whole need not know the type. But the value got there
// from a function of the workspace that did, and that gave it away (handing).
// The types of the workspace's own source, in the tree under test, tell which
// functions do (typeReader). So of the tests that a change of the type
// reaches (users), those stay that executed such a function for the type, or
// for one that holds it (fieldReaders).
//
// And one test runs of each package that they reach (compile). A literal
// without keys, a conversion between two struct types or a comparison may
// compile no more: any test of the package shows that.

// fieldsChange picks the tests that may tell that struct types of the package
// in dir gained or lost fields in the file origin, and changed in nothing
// else (GoChange.Fields).
func (s *selection) fieldsChange(dir, pkg string, fields map[string][]string, origin string) bool {
	names := slices.Sorted(maps.Keys(fields))
	what := strings.Join(names, ", ")
	readers, open := s.fieldReaders(fields, origin)
	if open != "" {
		s.notes = append(s.notes, origin+" only gives fields to "+what+" or takes some: every test that a change of a type reaches is picked, for "+open)
		return s.users(dir, pkg, names, nil, origin)
	}
	// What a change of the types reaches is found apart, by the same rule:
	// codeReached holds every test of it, at any level the same.
	all := s.aside()
	reached := all.users(dir, pkg, names, nil, origin)
	for _, note := range all.notes {
		s.note(note)
	}
	tests := slices.Sorted(maps.Keys(all.codeReached))
	left := 0
	for _, at := range tests {
		t, pick := s.in.Map.Tests[at], all.picks[at]
		if s.compiles == nil {
			s.compiles = map[string]compiling{}
		}
		one, ok := s.compiles[t.Package]
		if !ok {
			one = compiling{at: at, why: "compiles its package, of which a test executed or holds code that uses " + what + ", changed in " + origin}
		} else if t.Millis < s.in.Map.Tests[one.at].Millis {
			one.at = at
		}
		one.asked = one.asked || pick != nil
		s.compiles[t.Package] = one
		switch {
		case !readers[at]:
			left++
		case pick == nil:
			s.withhold(func() bool { return s.pick(at, one.why) })
		default:
			for _, reason := range pick.All {
				s.pick(at, all.texts[reason])
			}
		}
	}
	if left > 0 {
		s.notes = append(s.notes, fmt.Sprintf("%s only gives fields to %s or takes some: of %d tests that a change of a type reaches, %d executed no code that may read a value of it whole", origin, what, len(tests), left))
	}
	// A record older than its code may lack such code: the stale pass
	// follows the types to those tests.
	s.recent = append(s.recent, recentNames{dir: dir, pkg: pkg, file: origin, types: names})
	return reached
}

// compiling is a package that may compile no more since a struct type gained
// or lost fields: at is the cheapest of its tests that a change of the type
// reaches, and asked says whether it reaches one at the levels of the rules.
type compiling struct {
	at    int
	why   string
	asked bool
}

// compile picks one test of each package that may compile no more
// (fieldsChange), once every rule of the change has picked: where one runs
// anyway, none is added. A level that leaves out what the widest one picks in
// the package gets one of these, for a narrower level adds no test. So the
// stale pass is not waited for: what it picks hangs on the level.
func (s *selection) compile() {
	reached, runs := map[string]int{}, map[string]bool{}
	for at, t := range s.in.Map.Tests {
		if !s.codeReached[at] {
			continue
		}
		if best, ok := reached[t.Package]; !ok || t.Millis < s.in.Map.Tests[best].Millis {
			reached[t.Package] = at
		}
		runs[t.Package] = runs[t.Package] || s.picks[at] != nil
	}
	for _, dir := range slices.Sorted(maps.Keys(s.compiles)) {
		one := s.compiles[dir]
		if at, ok := reached[dir]; ok {
			one.at = at
		}
		pick := func() bool { return s.pick(one.at, one.why) }
		switch {
		case runs[dir]:
		case one.asked:
			pick()
		default:
			s.withhold(pick)
		}
	}
}

// aside returns a selection for the same change that has picked nothing.
func (s *selection) aside() *selection {
	apart := s.read.selection(s.in)
	apart.landings, apart.sinceBase = s.landings, s.sinceBase
	return apart
}

// fieldReaders returns the tests that executed code which may tell that struct
// types of the file origin gained or lost fields: which reads a value of one
// whole, selects a name that means another thing now, measures memory, or
// starts tests in a child process.
// fields holds the types by name, each with the names of these fields. open
// says why the tests cannot be told, "" where they can.
func (s *selection) fieldReaders(fields map[string][]string, origin string) (readers map[int]bool, open string) {
	if s.in.Map.Imported {
		return nil, "the map holds no Go tests"
	}
	facts := s.typeFacts(path.Dir(origin))
	if facts.unread != "" {
		return nil, facts.unread
	}
	h, moved := holders{}, map[string]bool{}
	for name, names := range fields {
		found := false
		for _, t := range facts.types {
			if t.name == name && t.in == (codeAt{file: origin}) {
				h[t.at], found = true, true
			}
		}
		if !found {
			return nil, "no test binary holds the declaration of " + name
		}
		for _, field := range names {
			moved[field] = true
		}
	}
	h.spread(facts)
	holding := map[string]bool{}
	for _, t := range facts.types {
		holding[path.Dir(t.in.file)] = holding[path.Dir(t.in.file)] || h[t.at]
	}
	for dir, file := range facts.unseen {
		if holding[dir] || slices.ContainsFunc(s.in.Map.Packages[dir].Imports, func(imported string) bool { return holding[imported] }) {
			return nil, "the tree does not hold " + file + ", which may hold a value of it"
		}
	}
	readers = map[int]bool{}
	add := func(tests []int) {
		for _, at := range tests {
			readers[at] = true
		}
	}
	asked := map[codeAt]bool{}
	executed := func(at codeAt) {
		if asked[at] {
			return
		}
		asked[at] = true
		dir := path.Dir(at.file)
		if strings.HasSuffix(at.file, "_test.go") {
			add(s.testsNaming(dir, at))
			return
		}
		// One that lost a function of the package may execute this one now.
		add(s.ix.lost[dir])
		place, recorded := s.ix.place[FuncKey(at.file, at.fn)]
		switch {
		case at.fn == "" || at.fn == "init":
			add(s.ix.linkers[dir])
		case recorded && s.ix.sometimes[place]:
			add(s.funcsTests(s.ix.byDir[dir]))
		case recorded:
			add(s.funcsTests([]int{place}))
		}
	}
	// A field hides a method of its name that a struct beside it has, or
	// uncovers one: what the struct can be used as then is another.
	hides := func(t types.Type) bool {
		is, ok := madeOf(t).(*types.Interface)
		return ok && slices.ContainsFunc(slices.Collect(is.Methods()), func(method *types.Func) bool { return moved[method.Name()] })
	}
	anyHides := slices.ContainsFunc(facts.standFor, func(p standsFor) bool { return hides(p.arg) })
	for g := range facts.handings {
		if (g.to == nil || hides(g.to) || anyHides && !isInterface(g.to)) && h.hands(g.from) {
			executed(g.at)
		}
	}
	for p := range facts.promoted {
		if moved[p.name] && h.hold(p.of) {
			executed(p.at)
		}
	}
	for at := range facts.wide {
		executed(at)
	}
	return readers, ""
}

// testsNaming returns the recorded tests of the package in dir that come to a
// function of its test files: the test it is, and those that come to it by
// the names that their code holds, directly or through other declarations of
// the test files (testRefs.reach); every test of the package for a function
// that is no test itself where names do not tell, as they do of none where
// other files use what the test files declare (typeFacts.lent).
func (s *selection) testsNaming(dir string, fn codeAt) []int {
	var every, naming []int
	for at, t := range s.in.Map.Tests {
		if t.Package == dir {
			every = append(every, at)
		}
	}
	if s.wholes.lent[dir] {
		return every
	}
	if own, ok := s.place[dir+" "+fn.fn]; ok {
		every, naming = []int{own}, []int{own}
	}
	refs := s.testRefsOf(dir)
	receiver, _, method := strings.Cut(fn.fn, ".")
	reach := refs.reach([]changedDecl{{key: fn.fn, triggers: []string{receiver}}})
	known := refs.why == "" && refs.lent(reach) == ""
	for at, d := range refs.decls {
		_, reached := reach.next[at]
		switch itself := d.key == fn.fn && d.file == fn.file; {
		case itself && (d.start || method && !refs.own[d.pkg+"."+receiver]), reached && d.start:
			known = false
		case reached:
			if test, ok := s.place[dir+" "+d.key]; ok {
				naming = append(naming, test)
			}
		}
	}
	if fn.fn == "" || !known {
		return every
	}
	return naming
}

// typeFacts is what the types of the workspace's source say of the values
// that its functions give away.
type typeFacts struct {
	types    []declaredType
	standFor []standsFor
	handings map[handing]bool
	promoted map[promoted]bool
	// wide are the functions that count for every type: those that measure
	// memory, for how much a value takes hangs on the fields of its type, and
	// those that hold the flag by which a test starts others in a child
	// process, for a recording may not hold what these execute there.
	wide map[codeAt]bool
	// unseen holds a file of each package directory that the map knows and
	// the tree does not hold: generated code. unread is why the source tells
	// nothing at all.
	unseen map[string]string
	unread string
	// lent are the directories of the packages where a file that is no test
	// file uses what the test files declare, and only builds with them.
	lent map[string]bool
}

// codeAt is a function of a Go file, as a recording names it; fn is "" for
// the initialiser of a package-level variable, which runs as a process
// starts.
type codeAt struct{ file, fn string }

// declaredType is a type that the source declares, by the place of its name,
// and what it is made of.
type declaredType struct {
	at   token.Pos
	in   codeAt
	name string
	of   types.Type
}

// standsFor says that a type parameter, by the place of its name, stands for
// a type: where a generic function or type is used, and where a method names
// the parameters of its receiver anew.
type standsFor struct {
	at  token.Pos
	arg types.Type
}

// handing is a place where a value of the type from is given away: as the
// interface type to, or as what a type parameter stands for, or, where to is
// nil, to code that may read it whole.
type handing struct {
	at       codeAt
	from, to types.Type
}

// promoted is a name that code selects on a value of the type of, which embeds
// other types: it may be a name of theirs.
type promoted struct {
	at   codeAt
	of   types.Type
	name string
}

// holders are the types through which code may get at a value of a type, each
// by the place of its name: the type itself, those that hold one, the
// interfaces that one was given away as, and the type parameters that stand
// for one.
type holders map[token.Pos]bool

// spread adds the types that hold one of those that are there.
func (h holders) spread(facts *typeFacts) {
	for grew := true; grew; {
		grew = false
		add := func(at token.Pos, of types.Type) {
			if !h[at] && h.hands(of) {
				h[at], grew = true, true
			}
		}
		for _, t := range facts.types {
			add(t.at, t.of)
		}
		for _, p := range facts.standFor {
			add(p.at, p.arg)
		}
		for g := range facts.handings {
			if to, ok := types.Unalias(orInvalid(g.to)).(interface{ Obj() *types.TypeName }); ok {
				add(to.Obj().Pos(), g.from)
			}
		}
	}
}

// hold reports whether a value of the type may lead to one of the holders: it
// is one, or a part of it is, an element, or what a pointer of it points to.
func (h holders) hold(t types.Type) bool {
	switch t := types.Unalias(orInvalid(t)).(type) {
	case *types.Named:
		return h[t.Obj().Pos()] || outside(t) && h.hold(t.Underlying())
	case *types.TypeParam:
		return h[t.Obj().Pos()]
	case *types.Pointer:
		return h.hold(t.Elem())
	case *types.Slice:
		return h.hold(t.Elem())
	case *types.Array:
		return h.hold(t.Elem())
	case *types.Chan:
		return h.hold(t.Elem())
	case *types.Map:
		return h.hold(t.Key()) || h.hold(t.Elem())
	case *types.Struct:
		for field := range t.Fields() {
			if h.hold(field.Type()) {
				return true
			}
		}
	}
	return false
}

// hands reports whether code that is given a value of the type may get at one
// of the holders: the value leads to one (hold), or it is a function that
// takes or returns one.
func (h holders) hands(t types.Type) bool {
	switch t := types.Unalias(orInvalid(t)).(type) {
	case *types.Named:
		// An iter.Seq is a function too.
		if outside(t) && h.hands(t.Underlying()) {
			return true
		}
	case *types.Signature:
		return h.hands(t.Params()) || h.hands(t.Results())
	case *types.Tuple:
		for v := range t.Variables() {
			if h.hands(v.Type()) {
				return true
			}
		}
		return false
	case *types.Pointer:
		return h.hands(t.Elem())
	case *types.Slice:
		return h.hands(t.Elem())
	}
	return h.hold(t)
}

// typeReader reads the types of the workspace's packages from their own
// source in the tree under test, each once. Neither the go command nor the
// source of a dependency is asked: what an import from outside gives has no
// known type, and takes every value whole, but for the few parts of the
// standard library whose types are written down here (outsideTypes). A value
// that comes back from outside has no known type either. That loses none: a
// function of the workspace gave it away before, in the same process.
type typeReader struct {
	typeFacts
	s    *selection
	fset *token.FileSet
	// files are the files of the packages under test, which are checked twice:
	// as others import them, and with their test files. A declaration stands
	// at one place in both. The tree of any other file is let go.
	files map[string]*ast.File
	// packages are the packages by import path, those of the workspace and
	// those of outsideTypes; tested says of the directory of each package that
	// has tests whether its test files were read.
	packages map[string]*types.Package
	tested   map[string]bool
	// under is the package under test with its test files, while its external
	// test package is checked.
	under *types.Package
}

// typeFacts reads the packages that the test binaries hold which link the
// package in dir, and the test files of the packages these binaries test. The
// plans of one change share what was read.
func (s *selection) typeFacts(dir string) *typeFacts {
	r := s.wholes
	if r.fset == nil {
		*r = typeReader{
			typeFacts: typeFacts{handings: map[handing]bool{}, promoted: map[promoted]bool{}, wide: map[codeAt]bool{}, unseen: map[string]string{}, lent: map[string]bool{}},
			fset:      token.NewFileSet(), files: map[string]*ast.File{}, packages: map[string]*types.Package{}, tested: map[string]bool{},
		}
		for _, t := range s.in.Map.Tests {
			r.tested[t.Package] = false
		}
	}
	r.s = s
	binaries := map[string]bool{}
	for _, at := range s.ix.linkers[dir] {
		binaries[s.in.Map.Tests[at].Package] = true
	}
	for _, linked := range slices.Sorted(maps.Keys(s.ix.linkers)) {
		if slices.ContainsFunc(s.ix.linkers[linked], func(at int) bool { return binaries[s.in.Map.Tests[at].Package] }) {
			r.read(linked)
		}
	}
	for _, binary := range slices.Sorted(maps.Keys(binaries)) {
		if !r.tested[binary] {
			r.tested[binary] = true
			r.readTests(binary)
		}
	}
	return &r.typeFacts
}

// read reads the package in dir, without its test files, and returns it.
func (r *typeReader) read(dir string) *types.Package {
	importPath := r.s.in.Config.ImportPath(dir)
	if pkg, ok := r.packages[importPath]; ok {
		return pkg
	}
	// Go refuses packages that import each other: one of a tree that does
	// not compile finds this one here.
	r.packages[importPath] = types.NewPackage(importPath, path.Base(importPath))
	files := r.parse(r.s.in.Source.GoFiles(dir))
	pkg, _ := r.check(importPath, files, files)
	r.packages[importPath] = pkg
	if file := r.untracked(dir); file != "" {
		r.unseen[dir] = file
	}
	return pkg
}

// untracked returns a Go file that the package in dir was built from when the
// map was recorded, that the tree under test does not hold, and that neither
// the change nor a landing took away: the code that a generator writes at every
// build. It returns "" where there is none.
func (r *typeReader) untracked(dir string) string {
	in, held := r.s.in, map[string]bool{}
	for _, file := range slices.Concat(in.Source.GoFiles(dir), in.Source.TestFiles(dir)) {
		held[file] = true
	}
	removed := false
	for _, c := range slices.Concat(in.Changes, in.Since) {
		if c.Status == 'D' && path.Dir(c.Path) == dir {
			held[c.Path], removed = true, true
		}
	}
	for _, at := range r.s.ix.byDir[dir] {
		if file, _ := splitKey(in.Map.Funcs[at]); !held[file] {
			return file
		}
	}
	// A recording names no file that holds no function. And an external test
	// package, which the map knows too, has no directory of its own.
	under, external := strings.CutSuffix(dir, "_test")
	_, tested := r.tested[under]
	if _, known := in.Map.Packages[dir]; known && len(held) == 0 && !removed && !(external && tested) {
		return "a Go file of " + dir
	}
	return ""
}

// readTests reads the test files of the package in dir: those of the package
// itself, which are checked with its other files, and those of its external
// test package, which imports it so.
func (r *typeReader) readTests(dir string) {
	importPath := r.s.in.Config.ImportPath(dir)
	files := r.parse(r.s.in.Source.GoFiles(dir))
	var own, external []*ast.File
	for _, file := range r.parse(r.s.in.Source.TestFiles(dir)) {
		if name := file.Name.Name; strings.HasSuffix(name, "_test") && (len(files) == 0 || files[0].Name.Name != name) {
			external = append(external, file)
		} else {
			own = append(own, file)
		}
	}
	under := r.packages[importPath]
	if len(own) > 0 {
		var info *types.Info
		under, info = r.check(importPath, slices.Concat(files, own), own)
		inTest := func(at token.Pos) bool { return strings.HasSuffix(r.fset.File(at).Name(), "_test.go") }
		for id, used := range info.Uses {
			if used.Parent() == under.Scope() && inTest(used.Pos()) && !inTest(id.Pos()) {
				r.lent[dir] = true
			}
		}
	}
	if len(external) > 0 {
		r.under = under
		r.check(importPath+"_test", external, external)
		r.under = nil
	}
}

// parse returns those of the Go files that a pass of the tests builds.
func (r *typeReader) parse(names []string) []*ast.File {
	var files []*ast.File
	cfg := r.s.in.Config
	for _, name := range names {
		file, parsed := r.files[name]
		if !parsed {
			src := r.s.in.Source.New(name)
			if src != nil && (cfg.builds(name, src, cfg.Build.Tags) || slices.ContainsFunc(cfg.Variants, func(v Variant) bool {
				return cfg.builds(name, src, slices.Concat(cfg.Build.Tags, v.Tags))
			})) {
				var err error
				if file, err = parser.ParseFile(r.fset, name, src, parser.SkipObjectResolution); err != nil {
					file, r.unread = nil, name+" does not parse"
				}
			}
			if _, twice := r.tested[path.Dir(name)]; twice {
				r.files[name] = file
			}
		}
		if file != nil {
			files = append(files, file)
		}
	}
	return files
}

// check checks files as the package of an import path, reads the facts of
// those of read, and returns what the names of all of them stand for.
func (r *typeReader) check(importPath string, files, read []*ast.File) (*types.Package, *types.Info) {
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{}, Instances: map[*ast.Ident]types.Instance{},
	}
	// Every name from outside is an error: none counts.
	config := types.Config{Importer: r, Error: func(error) {}, FakeImportC: true}
	pkg, _ := config.Check(importPath, r.fset, files, info)
	for id, use := range info.Instances {
		var params *types.TypeParamList
		switch generic := info.Uses[id].(type) {
		case *types.Func:
			params = generic.Signature().TypeParams()
		case *types.TypeName:
			if named, ok := types.Unalias(generic.Type()).(*types.Named); ok {
				params = named.Origin().TypeParams()
			}
		}
		for at := range min(params.Len(), use.TypeArgs.Len()) {
			r.standFor = append(r.standFor, standsFor{at: params.At(at).Obj().Pos(), arg: use.TypeArgs.At(at)})
		}
	}
	for _, file := range read {
		reader := codeReader{facts: &r.typeFacts, fset: r.fset, info: info, pkg: pkg}
		reader.at.file = r.fset.Position(file.FileStart).Filename
		for _, decl := range file.Decls {
			reader.decl(decl)
		}
	}
	return pkg, info
}

// Import returns a package by its import path (types.Importer). One from
// outside has no contents, and no name that a file can hold: what a guessed
// one hides would have no type either.
func (r *typeReader) Import(importPath string) (*types.Package, error) {
	if importPath == "unsafe" {
		return types.Unsafe, nil
	}
	if r.under != nil && r.under.Path() == importPath {
		return r.under, nil
	}
	if dir, ok := r.s.in.Config.PackageDir(importPath); ok {
		return r.read(dir), nil
	}
	if pkg, ok := r.packages[importPath]; ok {
		return pkg, nil
	}
	if text, ok := outsideTypes[importPath]; ok {
		file, err := parser.ParseFile(r.fset, importPath, text, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		config := types.Config{Importer: r, Error: func(error) {}}
		r.packages[importPath], _ = config.Check(importPath, r.fset, []*ast.File{file}, nil)
		return r.packages[importPath], nil
	}
	pkg := types.NewPackage(importPath, "?")
	pkg.MarkComplete()
	return pkg, nil
}

// codeReader reads the facts of one checked file.
type codeReader struct {
	facts *typeFacts
	fset  *token.FileSet
	info  *types.Info
	pkg   *types.Package
	at    codeAt
	// results are the types of the results of the function whose body is read.
	results []types.Type
}

// decl reads a declaration at package level. Two builds of a package may each
// declare a function: the checker knows the first of them, and reads the code
// of both.
func (r *codeReader) decl(decl ast.Decl) {
	d, isFunc := decl.(*ast.FuncDecl)
	if !isFunc {
		r.code(decl)
		return
	}
	if fn, ok := r.info.Defs[d.Name].(*types.Func); ok {
		r.method(fn)
		if d.Body == nil {
			// Its code is no Go code, and no recording names who executes it.
			r.give(fn.Signature(), nil)
		}
	}
	if d.Body != nil {
		r.at.fn = funcName(d)
		r.function(d.Type, d.Body)
		r.at.fn = ""
	}
}

// method notes what the receiver of a method stands for.
func (r *codeReader) method(fn *types.Func) {
	receiver := fn.Signature().Recv()
	if receiver == nil {
		return
	}
	named, ok := types.Unalias(deref(receiver.Type())).(*types.Named)
	if !ok {
		return
	}
	params, of := fn.Signature().RecvTypeParams(), named.Origin().TypeParams()
	for at := range min(params.Len(), of.Len()) {
		r.facts.standFor = append(r.facts.standFor, standsFor{at: params.At(at).Obj().Pos(), arg: of.At(at)})
	}
	// Who gets a value may call its exported methods by reflection, as a
	// template does, and read what they return whole.
	if fn.Exported() {
		r.facts.standFor = append(r.facts.standFor, standsFor{at: named.Obj().Pos(), arg: fn.Signature()})
	}
}

// function reads the code of a function.
func (r *codeReader) function(of *ast.FuncType, body *ast.BlockStmt) {
	outer := r.results
	r.results = nil
	if of.Results != nil {
		for _, field := range of.Results.List {
			for range max(len(field.Names), 1) {
				r.results = append(r.results, r.info.TypeOf(field.Type))
			}
		}
	}
	r.code(of)
	r.code(body)
	r.results = outer
}

// code reads a declaration, or a part of a function.
func (r *codeReader) code(node ast.Node) {
	of := r.info.TypeOf
	ast.Inspect(node, func(n ast.Node) bool {
		switch e := n.(type) {
		case *ast.FuncLit:
			r.function(e.Type, e.Body)
			return false
		case *ast.TypeSpec:
			declared := r.info.Defs[e.Name]
			if declared == nil {
				// Another build of the package declares it too.
				declared = r.pkg.Scope().Lookup(e.Name.Name)
			}
			if declared != nil {
				r.facts.types = append(r.facts.types, declaredType{at: declared.Pos(), in: r.at, name: e.Name.Name, of: of(e.Type)})
			}
		case *ast.Ident:
			r.comparedOutside(e)
		case *ast.BasicLit:
			if startFlagIn.MatchString(e.Value) {
				r.facts.wide[r.at] = true
			}
		case *ast.IndexExpr:
			r.key(e.Index, of(e.X))
			r.unknownOf(e, e.Index)
		case *ast.IndexListExpr:
			r.unknownOf(e, e.Indices...)
		case *ast.ArrayType:
			r.unknownOf(e, e.Elt)
		case *ast.ValueSpec:
			if e.Type != nil {
				r.each(e.Values, func(at int) types.Type { return r.target(e.Names[at], of(e.Type)) })
			}
		case *ast.AssignStmt:
			r.each(e.Rhs, func(at int) types.Type { return r.target(e.Lhs[at], of(e.Lhs[at])) })
		case *ast.RangeStmt:
			if e.Tok == token.ASSIGN {
				for _, to := range []ast.Expr{e.Key, e.Value} {
					if to != nil {
						r.give(of(e.X), r.target(to, of(to)))
					}
				}
			}
		case *ast.ReturnStmt:
			r.each(e.Results, func(at int) types.Type {
				if at < len(r.results) {
					return r.results[at]
				}
				return nil
			})
		case *ast.SendStmt:
			if channel, ok := madeOf(of(e.Chan)).(*types.Chan); ok {
				r.give(of(e.Value), channel.Elem())
			} else {
				r.give(of(e.Value), nil)
			}
		case *ast.TypeAssertExpr:
			if e.Type != nil {
				r.give(of(e.X), of(e.Type))
			}
		case *ast.TypeSwitchStmt:
			r.typeSwitch(e)
		case *ast.SwitchStmt:
			if e.Tag != nil {
				r.compared(of(e.Tag))
				for _, clause := range e.Body.List {
					for _, value := range clause.(*ast.CaseClause).List {
						r.compared(of(value))
					}
				}
			}
		case *ast.BinaryExpr:
			// Only == and != take a value that is not basic.
			switch {
			case r.info.Types[e.Y].IsNil():
				// any(v) == nil asks whether there is a value alone.
				if to, ok := ast.Unparen(e.X).(*ast.CallExpr); ok && len(to.Args) == 1 && r.info.Types[to.Fun].IsType() {
					r.code(to.Args[0])
					return false
				}
			case !r.info.Types[e.X].IsNil():
				r.compared(of(e.X))
				r.compared(of(e.Y))
			}
		case *ast.CallExpr:
			r.call(e)
		case *ast.CompositeLit:
			r.literal(e)
		case *ast.SelectorExpr:
			r.selects(of(e.X), e.Sel.Name)
			if r.info.Selections[e] == nil && outside(of(e.X)) {
				// It is not written down what this does.
				r.give(of(e.X), nil)
			}
			if r.measuresMemory(e) {
				r.facts.wide[r.at] = true
			}
		}
		return true
	})
}

// selects notes a name by which code comes to a field or a method of a value,
// where a type that embeds others gives it a meaning: a field of that name may
// hide one that lies deeper, or uncover it as it goes.
func (r *codeReader) selects(of types.Type, name string) {
	is, ok := madeOf(deref(orInvalid(of))).(*types.Struct)
	if ok && slices.ContainsFunc(slices.Collect(is.Fields()), (*types.Var).Embedded) {
		r.facts.promoted[promoted{at: r.at, of: of, name: name}] = true
	}
}

// measuresMemory reports whether a selector is one by which a test measures
// how much memory something takes. Code of the workspace that reads the
// metrics of the runtime to report them measures nothing for a test.
func (r *codeReader) measuresMemory(e *ast.SelectorExpr) bool {
	switch e.Sel.Name {
	case "AllocsPerRun", "AllocsPerOp", "AllocedBytesPerOp", "MemStats", "ReadMemStats":
		return true
	}
	id, _ := e.X.(*ast.Ident)
	of, ok := r.info.Uses[id].(*types.PkgName)
	return ok && of.Imported().Path() == "runtime/metrics" && strings.HasSuffix(r.at.file, "_test.go")
}

// startFlagIn finds startFlag in a text, and no longer name that begins with
// it.
var startFlagIn = regexp.MustCompile(`\b` + regexp.QuoteMeta(startFlag) + `\b`)

// known reports whether a type is known at all.
func known(t types.Type) bool { return t != nil && t != types.Typ[types.Invalid] }

func orInvalid(t types.Type) types.Type {
	if t == nil {
		return types.Typ[types.Invalid]
	}
	return t
}

func deref(t types.Type) types.Type {
	if pointer, ok := types.Unalias(t).(*types.Pointer); ok {
		return pointer.Elem()
	}
	return t
}

// outside reports whether a type, or what it points to, is one of
// outsideTypes.
func outside(t types.Type) bool {
	named, ok := types.Unalias(deref(orInvalid(t))).(*types.Named)
	return ok && named.Obj().Pkg() != nil && outsideTypes[named.Obj().Pkg().Path()] != ""
}

// madeOf is the type that a type is made of, nil for one that is not known.
func madeOf(t types.Type) types.Type {
	if !known(t) {
		return nil
	}
	return t.Underlying()
}

// isInterface reports whether a value of the type is an interface; one of a
// type parameter is of the type that this stands for.
func isInterface(t types.Type) bool {
	_, param := types.Unalias(orInvalid(t)).(*types.TypeParam)
	_, is := madeOf(t).(*types.Interface)
	return is && !param
}

// give notes that a value of the type from goes where one of the type to is
// wanted, nil for one that is not known. Who gets it as an interface that has
// no name, or as an error, may read it whole. As any other interface it may go
// on: who gets that is noted there. Two are no such interfaces: one from
// outside (stored) may be the key of a map, and all of a key is read but of a
// pointer; and one that a map from outside goes as gives what the map holds
// away as any value.
func (r *codeReader) give(from, to types.Type) {
	if _, basic := madeOf(from).(*types.Basic); basic || !known(from) || known(to) && types.Identical(from, to) {
		return
	}
	if is, ok := madeOf(from).(*types.Signature); ok {
		// Code from outside calls it with what it stored.
		if wanted, ok := madeOf(to).(*types.Signature); ok {
			for at := range min(is.Params().Len(), wanted.Params().Len()) {
				if stored := wanted.Params().At(at).Type(); outside(stored) {
					r.give(stored, is.Params().At(at).Type())
				}
			}
		}
	}
	named, _ := types.Unalias(orInvalid(to)).(*types.Named)
	_, pointer := madeOf(from).(*types.Pointer)
	switch {
	case !known(to), isInterface(to) && (named == nil || named.Obj().Pkg() == nil || outside(from) || outside(to) && !pointer):
		r.facts.handings[handing{at: r.at, from: from}] = true
	case types.IsInterface(to):
		r.facts.handings[handing{at: r.at, from: from, to: to}] = true
	}
}

// each gives the values of a list of expressions, or the results of the one
// call it is, to places whose types to returns.
func (r *codeReader) each(from []ast.Expr, to func(at int) types.Type) {
	if len(from) == 1 {
		if results, ok := r.info.TypeOf(from[0]).(*types.Tuple); ok {
			for at := range results.Len() {
				r.give(results.At(at).Type(), to(at))
			}
			return
		}
	}
	for at, value := range from {
		r.give(r.info.TypeOf(value), to(at))
	}
}

// target returns the type of what a value is assigned to: one that takes no
// interface for a blank name, which nobody reads.
func (r *codeReader) target(to ast.Expr, of types.Type) types.Type {
	if id, ok := to.(*ast.Ident); ok && id.Name == "_" {
		return types.Typ[types.Int]
	}
	return of
}

// unknownOf gives away what an expression of no known type is made of: the
// types that a generic type or function from outside is given, or the
// elements of an array whose length is a constant from outside. The code
// there may make a value of such a type by itself. One that a declaration at
// package level holds counts for every test whose binary links the package.
func (r *codeReader) unknownOf(e ast.Expr, parts ...ast.Expr) {
	if known(r.info.TypeOf(e)) {
		return
	}
	for _, part := range parts {
		if r.info.TypeOf(part) == nil {
			// The checker reads nothing of what it gives to a type that it
			// does not know. An error leaves the part unknown.
			_ = types.CheckExpr(r.fset, r.pkg, part.Pos(), part, r.info)
		}
		r.give(r.info.TypeOf(part), nil)
	}
}

// compared gives away the interfaces of a value that is compared, or that is
// the key of a map: that fails where one holds a type that cannot be compared
// any more. A field that came is empty on both sides, or somebody gave it a
// value: code that changed, or code that got the value whole. A type that is
// compared itself, and cannot be any more, does not compile.
func (r *codeReader) compared(t types.Type) {
	switch of := madeOf(t).(type) {
	case *types.Interface:
		r.give(t, nil)
	case *types.Struct:
		for field := range of.Fields() {
			r.compared(field.Type())
		}
	case *types.Array:
		r.compared(of.Elem())
	}
}

// key reads a value that a map is given as a key, one of a type that has
// keys of its own type or takes it as an interface.
func (r *codeReader) key(key ast.Expr, of types.Type) {
	if is, ok := madeOf(of).(*types.Map); !ok {
		return
	} else if known(is.Key()) && !isInterface(is.Key()) {
		r.compared(is.Key())
	} else {
		r.give(r.info.TypeOf(key), nil)
	}
}

// comparedOutside reads the name of a generic function of outsideTypes, whose
// code is not read: it compares the values of a type parameter that has to be
// comparable.
func (r *codeReader) comparedOutside(name *ast.Ident) {
	fn, ok := r.info.Uses[name].(*types.Func)
	if !ok || fn.Pkg() == nil || outsideTypes[fn.Pkg().Path()] == "" {
		return
	}
	params, args := fn.Signature().TypeParams(), r.info.Instances[name].TypeArgs
	for at := range min(params.Len(), args.Len()) {
		if of, ok := params.At(at).Constraint().Underlying().(*types.Interface); ok && of.IsComparable() {
			r.compared(args.At(at))
		}
	}
}

func (r *codeReader) typeSwitch(e *ast.TypeSwitchStmt) {
	var from types.Type
	ast.Inspect(e.Assign, func(n ast.Node) bool {
		if assertion, ok := n.(*ast.TypeAssertExpr); ok {
			from = r.info.TypeOf(assertion.X)
		}
		return from == nil
	})
	for _, clause := range e.Body.List {
		for _, to := range clause.(*ast.CaseClause).List {
			r.give(from, r.info.TypeOf(to))
		}
	}
}

func (r *codeReader) literal(e *ast.CompositeLit) {
	var elem types.Type
	is := madeOf(deref(orInvalid(r.info.TypeOf(e))))
	fields, isStruct := is.(*types.Struct)
	switch is := is.(type) {
	case *types.Map:
		elem = is.Elem()
	case *types.Slice:
		elem = is.Elem()
	case *types.Array:
		elem = is.Elem()
	}
	for at, element := range e.Elts {
		pair, keyed := element.(*ast.KeyValueExpr)
		to, value := elem, element
		if keyed {
			value = pair.Value
		}
		if isStruct && !keyed && at < fields.NumFields() {
			to = fields.Field(at).Type()
		} else if name, ok := keyName(pair); isStruct && ok {
			for field := range fields.Fields() {
				if field.Name() == name {
					to = field.Type()
				}
			}
			r.selects(r.info.TypeOf(e), name)
		}
		r.give(r.info.TypeOf(value), to)
		if keyed {
			r.key(pair.Key, is)
		}
	}
}

// keyName returns the name of the field that an element of a struct literal
// is for, where it says so.
func keyName(pair *ast.KeyValueExpr) (name string, ok bool) {
	if pair != nil {
		if id, ok := pair.Key.(*ast.Ident); ok {
			return id.Name, true
		}
	}
	return "", false
}

func (r *codeReader) call(e *ast.CallExpr) {
	callee := r.info.Types[e.Fun]
	switch {
	case callee.IsBuiltin():
		r.builtin(e)
		return
	case callee.IsType():
		if len(e.Args) == 1 {
			r.convert(r.info.TypeOf(e.Args[0]), callee.Type)
		}
		return
	}
	sig, _ := madeOf(callee.Type).(*types.Signature)
	r.each(e.Args, func(at int) types.Type {
		if sig == nil || sig.Params().Len() == 0 {
			return nil
		}
		last := sig.Params().Len() - 1
		if !sig.Variadic() || at < last {
			return sig.Params().At(min(at, last)).Type()
		}
		rest, ok := madeOf(sig.Params().At(last).Type()).(*types.Slice)
		if !ok {
			return nil
		}
		return rest.Elem()
	})
}

// convert reads a conversion. One by unsafe reads a value by where its
// fields lie.
func (r *codeReader) convert(from, to types.Type) {
	for _, t := range []types.Type{from, to} {
		if basic, ok := madeOf(t).(*types.Basic); ok && basic.Kind() == types.UnsafePointer {
			r.give(from, nil)
			r.give(to, nil)
			return
		}
	}
	r.give(from, to)
}

func (r *codeReader) builtin(e *ast.CallExpr) {
	of := r.info.TypeOf
	name, _ := ast.Unparen(e.Fun).(*ast.Ident)
	if sel, ok := ast.Unparen(e.Fun).(*ast.SelectorExpr); ok {
		name = sel.Sel
	}
	fn := r.info.Uses[name]
	switch {
	case fn == nil || len(e.Args) == 0:
	case fn.Pkg() == types.Unsafe:
		for _, arg := range e.Args {
			if field, ok := ast.Unparen(arg).(*ast.SelectorExpr); ok && fn.Name() == "Offsetof" {
				arg = field.X
			}
			r.give(of(arg), nil)
		}
	case fn.Name() == "panic":
		r.give(of(e.Args[0]), nil)
	case fn.Name() == "append":
		if to, ok := madeOf(of(e.Args[0])).(*types.Slice); ok {
			for _, arg := range e.Args[1:] {
				r.give(of(arg), to.Elem())
			}
		}
	case fn.Name() == "delete" && len(e.Args) == 2:
		r.key(e.Args[1], of(e.Args[0]))
	}
}

// outsideTypes are the parts of the standard library, by import path, that
// give away no value and read none by its type. A value comes back from them
// with its type.
//
// An int stands for a value that a function reads, or prints, without a
// consequence for a test: two values that are deeply equal stay so when their
// type gains a field, errors.As only sets its target, and what a test logs
// decides nothing (but a testing.TB may be one of the workspace's own, that
// keeps the text). A value that is kept for who has its key comes back as an
// interface that has a name here, stored: who reads one of these whole is
// seen. And the name of a type tells nothing of its fields. What is not
// written down reads a value whole.
var outsideTypes = map[string]string{
	"cmp": `package cmp
type Ordered interface { ~int | ~int8 | ~int16 | ~int32 | ~int64 | ~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr | ~float32 | ~float64 | ~string }
func Compare[T Ordered](x, y T) int
func Less[T Ordered](x, y T) bool
func Or[T comparable](vals ...T) T`,
	"errors": `package errors
func As(err error, target int) bool
func AsType[E error](err error) (E, bool)
func Is(err, target error) bool
func Join(errs ...error) error
func New(text string) error
func Unwrap(err error) error`,
	"iter": `package iter
type Seq[V any] func(yield func(V) bool)
type Seq2[K, V any] func(yield func(K, V) bool)
func Pull[V any](seq Seq[V]) (next func() (V, bool), stop func())
func Pull2[K, V any](seq Seq2[K, V]) (next func() (K, V, bool), stop func())`,
	"maps": `package maps
import "iter"
func All[Map ~map[K]V, K comparable, V any](m Map) iter.Seq2[K, V]
func Clone[M ~map[K]V, K comparable, V any](m M) M
func Collect[K comparable, V any](seq iter.Seq2[K, V]) map[K]V
func Copy[M1 ~map[K]V, M2 ~map[K]V, K comparable, V any](dst M1, src M2)
func DeleteFunc[M ~map[K]V, K comparable, V any](m M, del func(K, V) bool)
func Equal[M1, M2 ~map[K]V, K, V comparable](m1 M1, m2 M2) bool
func EqualFunc[M1 ~map[K]V1, M2 ~map[K]V2, K comparable, V1, V2 any](m1 M1, m2 M2, eq func(V1, V2) bool) bool
func Insert[Map ~map[K]V, K comparable, V any](m Map, seq iter.Seq2[K, V])
func Keys[Map ~map[K]V, K comparable, V any](m Map) iter.Seq[K]
func Values[Map ~map[K]V, K comparable, V any](m Map) iter.Seq[V]`,
	"reflect": `package reflect
type about[T any] struct { of T }
func (about[T]) Name() string
func (about[T]) PkgPath() string
func (about[T]) String() string
func DeepEqual(x, y int) bool
func TypeFor[T any]() about[T]`,
	"runtime/metrics": `package metrics`,
	"slices": `package slices
import ("cmp"; "iter")
func All[Slice ~[]E, E any](s Slice) iter.Seq2[int, E]
func AppendSeq[Slice ~[]E, E any](s Slice, seq iter.Seq[E]) Slice
func Backward[Slice ~[]E, E any](s Slice) iter.Seq2[int, E]
func BinarySearch[S ~[]E, E cmp.Ordered](x S, target E) (int, bool)
func BinarySearchFunc[S ~[]E, E, T any](x S, target T, cmp func(E, T) int) (int, bool)
func Chunk[Slice ~[]E, E any](s Slice, n int) iter.Seq[Slice]
func Clip[S ~[]E, E any](s S) S
func Clone[S ~[]E, E any](s S) S
func Collect[E any](seq iter.Seq[E]) []E
func Compact[S ~[]E, E comparable](s S) S
func CompactFunc[S ~[]E, E any](s S, eq func(E, E) bool) S
func Compare[S ~[]E, E cmp.Ordered](s1, s2 S) int
func CompareFunc[S1 ~[]E1, S2 ~[]E2, E1, E2 any](s1 S1, s2 S2, cmp func(E1, E2) int) int
func Concat[S ~[]E, E any](slices ...S) S
func Contains[S ~[]E, E comparable](s S, v E) bool
func ContainsFunc[S ~[]E, E any](s S, f func(E) bool) bool
func Delete[S ~[]E, E any](s S, i, j int) S
func DeleteFunc[S ~[]E, E any](s S, del func(E) bool) S
func Equal[S ~[]E, E comparable](s1, s2 S) bool
func EqualFunc[S1 ~[]E1, S2 ~[]E2, E1, E2 any](s1 S1, s2 S2, eq func(E1, E2) bool) bool
func Grow[S ~[]E, E any](s S, n int) S
func Index[S ~[]E, E comparable](s S, v E) int
func IndexFunc[S ~[]E, E any](s S, f func(E) bool) int
func Insert[S ~[]E, E any](s S, i int, v ...E) S
func IsSorted[S ~[]E, E cmp.Ordered](x S) bool
func IsSortedFunc[S ~[]E, E any](x S, cmp func(a, b E) int) bool
func Max[S ~[]E, E cmp.Ordered](x S) E
func MaxFunc[S ~[]E, E any](x S, cmp func(a, b E) int) E
func Min[S ~[]E, E cmp.Ordered](x S) E
func MinFunc[S ~[]E, E any](x S, cmp func(a, b E) int) E
func Repeat[S ~[]E, E any](x S, count int) S
func Replace[S ~[]E, E any](s S, i, j int, v ...E) S
func Reverse[S ~[]E, E any](s S)
func Sort[S ~[]E, E cmp.Ordered](x S)
func Sorted[E cmp.Ordered](seq iter.Seq[E]) []E
func SortedFunc[E any](seq iter.Seq[E], cmp func(E, E) int) []E
func SortedStableFunc[E any](seq iter.Seq[E], cmp func(E, E) int) []E
func SortFunc[S ~[]E, E any](x S, cmp func(a, b E) int)
func SortStableFunc[S ~[]E, E any](x S, cmp func(a, b E) int)
func Values[Slice ~[]E, E any](s Slice) iter.Seq[E]`,
	"sort": `package sort
func Slice(x int, less func(i, j int) bool)
func SliceIsSorted(x int, less func(i, j int) bool) bool
func SliceStable(x int, less func(i, j int) bool)`,
	"sync": `package sync
type stored interface { stored() }
type Map struct { of stored }
func (*Map) Clear()
func (*Map) CompareAndDelete(key, old stored) (deleted bool)
func (*Map) CompareAndSwap(key, old, new stored) (swapped bool)
func (*Map) Delete(key stored)
func (*Map) Load(key stored) (value stored, ok bool)
func (*Map) LoadAndDelete(key stored) (value stored, loaded bool)
func (*Map) LoadOrStore(key, value stored) (actual stored, loaded bool)
func (*Map) Range(f func(key, value stored) bool)
func (*Map) Store(key, value stored)
func (*Map) Swap(key, value stored) (previous stored, loaded bool)
func OnceFunc(f func()) func()
func OnceValue[T any](f func() T) func() T
func OnceValues[T1, T2 any](f func() (T1, T2)) func() (T1, T2)`,
	"sync/atomic": `package atomic
type Pointer[T any] struct { v *T }
func (x *Pointer[T]) CompareAndSwap(old, new *T) (swapped bool)
func (x *Pointer[T]) Load() *T
func (x *Pointer[T]) Store(val *T)
func (x *Pointer[T]) Swap(new *T) (old *T)`,
	"testing": `package testing
import ("context"; "io")
type common struct{}
func (*common) Error(args ...int)
func (*common) Errorf(format string, args ...int)
func (*common) Fatal(args ...int)
func (*common) Fatalf(format string, args ...int)
func (*common) Log(args ...int)
func (*common) Logf(format string, args ...int)
func (*common) Skip(args ...int)
func (*common) Skipf(format string, args ...int)
type B struct{ common }
type F struct{ common }
type T struct{ common }
type TB interface {
	ArtifactDir() string
	Attr(key, value string)
	Chdir(dir string)
	Cleanup(func())
	Context() context.Context
	Error(args ...any)
	Errorf(format string, args ...any)
	Fail()
	FailNow()
	Failed() bool
	Fatal(args ...any)
	Fatalf(format string, args ...any)
	Helper()
	Log(args ...any)
	Logf(format string, args ...any)
	Name() string
	Output() io.Writer
	Setenv(key, value string)
	Skip(args ...any)
	SkipNow()
	Skipf(format string, args ...any)
	Skipped() bool
	TempDir() string
}`,
}
