// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Which functions of the workspace give a value away.
//
// The packages that the test binaries hold are checked with go/types, from
// their source in the tree under test. Neither the go command nor the source
// of a dependency is asked: a name from outside the workspace has no type,
// but for the few parts of the standard library that are written down
// (outsidetypes.go).
//
// A value is given away where it goes from code that knows its type to code
// that does not (codeReader.give): as an interface, to a generic function, to
// code outside the workspace. Of an interface type or a type parameter that
// has a name the workspace says who gets a value of it, and there it is asked
// again (typeFacts.holders). Whoever else gets a value may read it whole.
//
// # What cannot be judged
//
// A test that is left out and breaks is the worst that can happen here, and a
// test too many costs no more than its time. So what the reader cannot judge
// counts as a value that is read whole. These are all the places:
//
//   - a value goes where no type is known: it is given away (codeReader.give);
//   - code has no type, for something in it is from outside: each value and
//     each type that is written in it is given away (codeReader.doubt). What
//     comes back from outside needs no more: it holds a value of the type only
//     where a function of the workspace gave it away before, in the same
//     process;
//   - a function from outside is taken for one of a known type: it is given
//     what a function of that type is given (codeReader.give);
//   - a function literal that the checker passed over, a function that has no
//     Go code, and one that may run code in another process, which no recording
//     holds: they count for every type (typeFacts.wide);
//   - a file that is not there or cannot be read, and a name that no file
//     declares: every test is picked that a change of the type reaches
//     (typeFacts.unreadable, typeFacts.lacks).
//
// Of two builds of a package each is read as it stands (eachBuild).

// typeFacts is what the types of the workspace's source say of the values
// that its functions give away. It names a type by the place of its name in
// the source.
type typeFacts struct {
	// declared are the types of package level, each by its file and name.
	declared map[codeAt]token.Pos
	// leads says of a type through which others code may get at a value of
	// it, and given which functions give one away as what may be read whole.
	leads map[token.Pos]map[lead]bool
	given map[token.Pos]map[codeAt]bool
	// selected are, by name, the fields and methods that code selects on a
	// type that embeds others: one may be a name of theirs.
	selected map[string]map[selected]bool
	// methods are the names of the methods of each interface type that has a
	// name, params the type parameters that a value goes as, and asks the
	// files, by the name of a method, in which a type parameter stands for an
	// interface type with it. The name is anyMethod where a part of the
	// interface type is not known.
	methods map[token.Pos]map[string]bool
	params  map[token.Pos]bool
	asks    map[string]map[string]bool
	// wide are the functions that count for every type.
	wide map[codeAt]bool
	// room are, by struct type, the names of the fields that take room in
	// memory for certain (takesRoom).
	room map[token.Pos]map[string]bool
	// names are the types that the declarations of each package directory
	// lead to, and imports the directories of the packages it imports.
	names   map[string]map[token.Pos]bool
	imports map[string]map[string]bool
	// unread is, by package directory, why a file of it cannot be read, unseen
	// a file that the tree does not hold, and names those that nothing
	// declares in the files of the package.
	unread, unseen map[string]string
	undeclared     map[string]*undeclared
	// lent are the directories of the packages where a file that is no test
	// file uses what the test files declare, and only builds with them.
	lent map[string]bool
}

func newTypeFacts() typeFacts {
	return typeFacts{
		declared: map[codeAt]token.Pos{}, leads: map[token.Pos]map[lead]bool{}, given: map[token.Pos]map[codeAt]bool{}, selected: map[string]map[selected]bool{},
		methods: map[token.Pos]map[string]bool{}, params: map[token.Pos]bool{}, asks: map[string]map[string]bool{}, wide: map[codeAt]bool{}, room: map[token.Pos]map[string]bool{},
		names: map[string]map[token.Pos]bool{}, imports: map[string]map[string]bool{},
		unread: map[string]string{}, unseen: map[string]string{}, undeclared: map[string]*undeclared{}, lent: map[string]bool{},
	}
}

// anyMethod is the name of the methods of an interface type that are not
// known.
const anyMethod = ""

// codeAt is a function of a Go file, as a recording names it; fn is "" for
// the initialiser of a package-level variable, which runs as a process
// starts.
type codeAt struct{ file, fn string }

// lead says that code which is given a value of the type to may get at one of
// the type that it leads from, by what is written at a place; as is set where
// a value goes there as one of the interface type or type parameter to.
type lead struct {
	to token.Pos
	at codeAt
	as bool
}

// selected is a name that code selects on a value of the type of.
type selected struct {
	of token.Pos
	at codeAt
}

// lead notes that a value of the type to leads to those of the types that t
// is made of (parts).
func (f *typeFacts) lead(t types.Type, to token.Pos, at codeAt, as bool) {
	parts(t, func(part types.Type) {
		if from := nameAt(part); from.IsValid() && from != to {
			add(f.leads, from, lead{to: to, at: at, as: as})
		}
	})
}

// give notes that a function gives a value of the type t away.
func (f *typeFacts) give(t types.Type, at codeAt) {
	parts(t, func(part types.Type) {
		if from := nameAt(part); from.IsValid() {
			add(f.given, from, at)
		}
	})
}

// standsFor notes what a type parameter stands for in a file: where a generic
// function or type is used, and where a method names the parameters of its
// receiver anew.
func (f *typeFacts) standsFor(param *types.TypeParam, arg types.Type, file string) {
	f.lead(arg, param.Obj().Pos(), codeAt{file: file}, false)
	f.ask(arg, file)
}

// ask notes the methods of the interface type that a type parameter stands
// for in a file.
func (f *typeFacts) ask(arg types.Type, file string) {
	if is, ok := madeOf(arg).(*types.Interface); ok {
		for name := range methodsOf(is) {
			add(f.asks, name, file)
		}
	}
}

func add[K, V comparable](sets map[K]map[V]bool, key K, value V) {
	if sets[key] == nil {
		sets[key] = map[V]bool{}
	}
	sets[key][value] = true
}

// parts calls is with each type that code which is given a value of the type t
// may get at, of those that have a name in the workspace, type parameters
// among them, and of interface types without one: the type itself, what a part
// of it is, an element, or what a pointer of it points to, and what a function
// or an exported method of it takes or returns. What a type that has a name is
// made of is noted where it is declared.
func parts(t types.Type, is func(types.Type)) {
	switch t := types.Unalias(t).(type) {
	case *types.Named:
		is(t)
		if outside(t) {
			parts(t.Underlying(), is)
		}
	case *types.TypeParam:
		is(t)
	case *types.Pointer:
		parts(t.Elem(), is)
	case *types.Slice:
		parts(t.Elem(), is)
	case *types.Array:
		parts(t.Elem(), is)
	case *types.Chan:
		parts(t.Elem(), is)
	case *types.Map:
		parts(t.Key(), is)
		parts(t.Elem(), is)
	case *types.Struct:
		for field := range t.Fields() {
			parts(field.Type(), is)
		}
	case *types.Signature:
		parts(t.Params(), is)
		parts(t.Results(), is)
	case *types.Tuple:
		for v := range t.Variables() {
			parts(v.Type(), is)
		}
	case *types.Interface:
		is(t)
		for method := range t.Methods() {
			if method.Exported() {
				parts(method.Signature(), is)
			}
		}
	}
}

// nameAt is the place of the name of a type, or of a type parameter.
func nameAt(t types.Type) token.Pos {
	if named, ok := t.(interface{ Obj() *types.TypeName }); ok {
		return named.Obj().Pos()
	}
	return token.NoPos
}

// typeReader reads the types of the workspace's packages from their own
// source in the tree under test, each once.
type typeReader struct {
	typeFacts
	s    *selection
	fset *token.FileSet
	// files are the files of the packages under test, which are checked twice:
	// as others import them, and with their test files. A declaration stands
	// at one place in both. The tree of any other file is let go.
	files map[string]*goSource
	// packages are the packages of the workspace by import path, and written
	// those of outsideTypes; tested says of the directory of each package that
	// has tests whether its test files were read, and binaries is what the
	// test binaries hold that link each package (typesIn).
	packages map[string]*workPackage
	written  map[string]*types.Package
	tested   map[string]bool
	binaries map[string]*typesIn
	// under is the package under test with its test files, while its external
	// test package is checked, and build the build that is read (eachBuild).
	under *workPackage
	build string
	// turns are the tests that may take another way than the one they were
	// recorded on (turnsOff), nil until they are asked for.
	turns map[int]bool
}

// workPackage is a package of the workspace as its builds have it: base in
// the plain pass of the tests, and apart in each other build that holds other
// files of it. differs holds those builds in which a name that base has means
// another thing.
type workPackage struct {
	base    *types.Package
	apart   map[string]*types.Package
	differs map[string]bool
}

// goSource is a Go file that a test binary may hold; build is "" where the
// plain pass of the tests builds it, else what says when it is built.
type goSource struct {
	name, build string
	file        *ast.File
}

// typesIn is what the types say of the code that the test binaries hold which
// link one package: the packages they link, and the test files of those they
// test, by directory.
type typesIn struct {
	*typeFacts
	linked, tested map[string]bool
}

// typeFacts reads the packages that the test binaries hold which link the
// package in dir, and the test files of the packages these binaries test. The
// plans of one change share what was read, and each is told of it what these
// binaries hold alone.
func (s *selection) typeFacts(dir string) *typesIn {
	r := s.wholes
	if r.fset == nil {
		*r = typeReader{
			typeFacts: newTypeFacts(), fset: token.NewFileSet(), files: map[string]*goSource{}, packages: map[string]*workPackage{},
			written: map[string]*types.Package{}, tested: map[string]bool{}, binaries: map[string]*typesIn{},
		}
		for _, t := range s.in.Map.Tests {
			r.tested[t.Package] = false
		}
	}
	if in, ok := r.binaries[dir]; ok {
		return in
	}
	r.s = s
	in := &typesIn{typeFacts: &r.typeFacts, linked: map[string]bool{}, tested: map[string]bool{}}
	r.binaries[dir] = in
	for _, at := range s.ix.linkers[dir] {
		in.tested[s.in.Map.Tests[at].Package] = true
	}
	for linked, tests := range s.ix.linkers {
		in.linked[linked] = slices.ContainsFunc(tests, func(at int) bool { return in.tested[s.in.Map.Tests[at].Package] })
	}
	for _, linked := range slices.Sorted(maps.Keys(in.linked)) {
		if in.linked[linked] {
			r.read(linked)
		}
	}
	for _, tested := range slices.Sorted(maps.Keys(in.tested)) {
		if !r.tested[tested] {
			r.tested[tested] = true
			r.readTests(tested)
		}
	}
	return in
}

// hold reports whether the test binaries hold a file.
func (f *typesIn) hold(file string) bool {
	if strings.HasSuffix(file, "_test.go") {
		return f.tested[path.Dir(file)]
	}
	return f.linked[path.Dir(file)]
}

// holders returns the types through which code may get at a value of one of
// the types: these themselves, those that hold one, the interface types that
// one was given away as, and the type parameters that stand for one.
func (f *typesIn) holders(types []token.Pos) map[token.Pos]bool {
	h := map[token.Pos]bool{}
	for left := slices.Clone(types); len(left) > 0; {
		at := left[len(left)-1]
		left = left[:len(left)-1]
		if h[at] {
			continue
		}
		h[at] = true
		for l := range f.leads[at] {
			if !h[l.to] && f.hold(l.at.file) {
				left = append(left, l.to)
			}
		}
	}
	return h
}

// tell yields the functions that count for the types of h (holders), of which
// one gained or lost fields of the names moved: those that give a value away,
// select one of these names on a type that embeds others, or ask whether a
// value has a method of such a name, which the field hides or uncovers where a
// struct has it from a type beside; and those that count for every type.
func (f *typesIn) tell(h map[token.Pos]bool, moved map[string]bool) func(yield func(codeAt) bool) {
	param := false
	for _, name := range slices.Concat([]string{anyMethod}, slices.Collect(maps.Keys(moved))) {
		param = param || slices.ContainsFunc(slices.Collect(maps.Keys(f.asks[name])), f.hold)
	}
	asks := func(to token.Pos) bool {
		if f.params[to] {
			return param
		}
		methods := f.methods[to]
		for name := range moved {
			if methods[name] {
				return true
			}
		}
		return methods[anyMethod]
	}
	return func(yield func(codeAt) bool) {
		tell := func(at codeAt) bool { return !f.hold(at.file) || yield(at) }
		for at := range f.wide {
			if !tell(at) {
				return
			}
		}
		for name := range moved {
			for sel := range f.selected[name] {
				if h[sel.of] && !tell(sel.at) {
					return
				}
			}
		}
		for from := range h {
			for at := range f.given[from] {
				if !tell(at) {
					return
				}
			}
			for l := range f.leads[from] {
				if l.as && asks(l.to) && !tell(l.at) {
					return
				}
			}
		}
	}
}

// unreadable says why the source tells nothing at all, "" where it does.
func (f *typesIn) unreadable() string {
	for _, dir := range slices.Sorted(maps.Keys(f.unread)) {
		if f.linked[dir] || f.tested[dir] {
			return f.unread[dir]
		}
	}
	return ""
}

// lacks says what the tree does not hold that may have a value of one of the
// types of h (holders), "" where nothing is missing that may: code comes to
// one by what its own package declares, and by what it imports.
func (f *typesIn) lacks(h map[token.Pos]bool) string {
	leads := func(dir string) bool {
		for at := range f.names[dir] {
			if h[at] {
				return true
			}
		}
		return false
	}
	lacks := map[string]bool{}
	note := func(dir, what string) {
		if leads(dir) || slices.ContainsFunc(slices.Collect(maps.Keys(f.imports[dir])), leads) {
			lacks[what] = true
		}
	}
	for dir, file := range f.unseen {
		if f.linked[dir] || f.tested[dir] {
			note(dir, file)
		}
	}
	for dir, names := range f.undeclared {
		if !f.linked[dir] && !f.tested[dir] {
			continue
		}
		for id, m := range names.missing {
			if m.times == names.reads[m.file] {
				note(m.dir, "what declares "+id.Name+" in "+m.dir)
			}
		}
	}
	if len(lacks) == 0 {
		return ""
	}
	return "the tree does not hold " + slices.Min(slices.Collect(maps.Keys(lacks))) + ", which may hold a value of it"
}

// read reads the package in dir, without its test files, and returns it.
func (r *typeReader) read(dir string) *workPackage {
	importPath := r.s.in.Config.ImportPath(dir)
	if pkg, ok := r.packages[importPath]; ok {
		return pkg
	}
	// Go refuses packages that import each other: one of a tree that does
	// not compile finds this one here.
	pkg := &workPackage{base: types.NewPackage(importPath, path.Base(importPath)), apart: map[string]*types.Package{}, differs: map[string]bool{}}
	r.packages[importPath] = pkg
	for _, imported := range r.s.in.Map.Packages[dir].Imports {
		add(r.imports, dir, imported)
	}
	r.eachBuild(r.sources(dir, r.s.in.Source.GoFiles(dir)), func(build string, held []*goSource) {
		checked, info := r.check(importPath, held)
		r.code(checked, info, held)
		if build == "" {
			pkg.base = checked
		} else {
			pkg.apart[build] = checked
			pkg.differs[build] = r.compare(pkg.base, checked, held)
		}
		for _, name := range checked.Scope().Names() {
			parts(checked.Scope().Lookup(name).Type(), func(part types.Type) { add(r.names, dir, nameAt(part)) })
		}
	})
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
	code := r.sources(dir, r.s.in.Source.GoFiles(dir))
	var own, external []*goSource
	for _, f := range r.sources(dir, r.s.in.Source.TestFiles(dir)) {
		if name := f.file.Name.Name; strings.HasSuffix(name, "_test") && (len(code) == 0 || code[0].file.Name.Name != name) {
			external = append(external, f)
		} else {
			own = append(own, f)
		}
	}
	under := r.packages[importPath]
	if len(own) > 0 {
		under = &workPackage{apart: map[string]*types.Package{}, differs: map[string]bool{}}
		inTest := func(at token.Pos) bool { return strings.HasSuffix(r.fset.File(at).Name(), "_test.go") }
		r.eachBuild(slices.Concat(code, own), func(build string, held []*goSource) {
			pkg, info := r.check(importPath, held)
			for id, used := range info.Uses {
				if used.Pkg() == pkg && inTest(used.Pos()) && !inTest(id.Pos()) {
					r.lent[dir] = true
				}
			}
			if !r.lent[dir] {
				held = slices.DeleteFunc(slices.Clone(held), func(f *goSource) bool { return !strings.HasSuffix(f.name, "_test.go") })
			}
			r.code(pkg, info, held)
			if build == "" {
				under.base = pkg
			} else {
				under.apart[build] = pkg
				under.differs[build] = r.compare(under.base, pkg, held)
			}
		})
	}
	if len(external) > 0 {
		r.under = under
		r.eachBuild(external, func(_ string, held []*goSource) {
			pkg, info := r.check(importPath+"_test", held)
			r.code(pkg, info, held)
		})
		r.under = nil
	}
	for _, f := range slices.Concat(code, own, external) {
		delete(r.files, f.name)
	}
}

// eachBuild calls check with the files that each build of a package holds,
// the plain pass of the tests first, whose files are built "". A file that
// this pass does not build may declare what another file declares too, and is
// read with those that can stand beside it; so is a package in which something
// that it imports means another thing in such a build.
func (r *typeReader) eachBuild(files []*goSource, check func(build string, files []*goSource)) {
	outer := r.build
	defer func() { r.build = outer }()
	r.build = ""
	held := together(files, "")
	check("", held)
	builds := map[string]bool{}
	for _, f := range files {
		if f.build == "" && !slices.Contains(held, f) {
			// Two files of the pass declare one name.
			f.build = f.name
		}
		if f.build != "" {
			builds[f.build] = true
		}
		for _, imported := range f.file.Imports {
			if pkg := r.workspace(importOf(imported)); pkg != nil {
				for build, differs := range pkg.differs {
					builds[build] = builds[build] || differs
				}
			}
		}
	}
	for _, build := range slices.Sorted(maps.Keys(builds)) {
		if builds[build] {
			r.build = build
			check(build, together(files, build))
		}
	}
}

// together returns those of the files of a package that a build holds of which
// no two declare one name: the build's own first, then those of the plain
// pass, and in another build any that can stand beside them.
func together(files []*goSource, build string) []*goSource {
	var held []*goSource
	declared := map[string]bool{}
	for _, is := range []func(f *goSource) bool{
		func(f *goSource) bool { return f.build == build },
		func(f *goSource) bool { return f.build == "" && build != "" },
		func(f *goSource) bool { return f.build != "" && f.build != build && build != "" },
	} {
		for _, f := range files {
			if !is(f) {
				continue
			}
			names := declares(f.file)
			if !slices.ContainsFunc(names, func(name string) bool { return declared[name] }) {
				held = append(held, f)
				for _, name := range names {
					declared[name] = true
				}
			}
		}
	}
	return held
}

// declares returns the names that a Go file declares at package level, a
// method by "<type>.<name>".
func declares(file *ast.File) []string {
	var names []string
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if name := funcName(d); name != "init" && d.Name.Name != "_" {
				names = append(names, name)
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					names = append(names, s.Name.Name)
				case *ast.ValueSpec:
					for _, id := range s.Names {
						names = append(names, id.Name)
					}
				}
			}
		}
	}
	return slices.DeleteFunc(names, func(name string) bool { return name == "_" })
}

// compare notes that a type which two builds of a package declare is one type
// for whoever names it, and reports whether a name that others may know from
// base means another thing in the other build.
func (r *typeReader) compare(base, other *types.Package, files []*goSource) bool {
	differs := slices.ContainsFunc(other.Scope().Names(), func(name string) bool {
		return ast.IsExported(name) && base.Scope().Lookup(name) == nil
	})
	for _, name := range base.Scope().Names() {
		was, is := base.Scope().Lookup(name), other.Scope().Lookup(name)
		_, isType := was.(*types.TypeName)
		if is == nil {
			differs = differs || was.Exported()
			continue
		}
		if was.Pos() != is.Pos() {
			at := codeAt{file: r.fset.File(is.Pos()).Name()}
			if isType {
				r.lead(was.Type(), is.Pos(), at, false)
				r.lead(is.Type(), was.Pos(), at, false)
			}
			these, those := typeParams(was), typeParams(is)
			for i := range min(these.Len(), those.Len()) {
				r.lead(these.At(i), those.At(i).Obj().Pos(), at, false)
				r.lead(those.At(i), these.At(i).Obj().Pos(), at, false)
			}
		}
		differs = differs || (isType || was.Exported()) && shape(was) != shape(is)
	}
	return differs
}

// typeParams returns the type parameters of a function or a type.
func typeParams(of types.Object) *types.TypeParamList {
	switch t := of.Type().(type) {
	case *types.Signature:
		return t.TypeParams()
	case *types.Named:
		return t.Origin().TypeParams()
	case *types.Alias:
		return t.Origin().TypeParams()
	}
	return nil
}

// shape is what others may know of a declaration, as a text: its type, and of
// a type what it is made of and its methods.
func shape(of types.Object) string {
	text := types.ObjectString(of, nil)
	if named, ok := types.Unalias(of.Type()).(*types.Named); ok {
		if _, isType := of.(*types.TypeName); isType {
			text += "\n" + types.TypeString(named.Underlying(), nil)
			for method := range named.Methods() {
				text += "\n" + types.ObjectString(method, nil)
			}
		}
	}
	return text
}

// sources reads those of the Go files that a test binary may hold.
func (r *typeReader) sources(dir string, names []string) []*goSource {
	var files []*goSource
	for _, name := range names {
		f, read := r.files[name]
		if !read {
			f = r.source(dir, name)
			if _, twice := r.tested[dir]; twice {
				r.files[name] = f
			}
		}
		if f != nil {
			files = append(files, f)
		}
	}
	// A program that go run starts may stand beside the package.
	if at := slices.IndexFunc(files, func(f *goSource) bool { return f.build == "" }); at >= 0 {
		pkg := strings.TrimSuffix(files[at].file.Name.Name, "_test")
		files = slices.DeleteFunc(files, func(f *goSource) bool {
			return f.build != "" && strings.TrimSuffix(f.file.Name.Name, "_test") != pkg
		})
	}
	return files
}

// source reads a Go file, nil for one that no test binary holds: neither a
// pass of the tests builds it, by the config and for the system that the plan
// is made on, nor can the map's recording have, on a system or with tags of its
// own.
func (r *typeReader) source(dir, name string) *goSource {
	cfg, src := r.s.in.Config, r.s.in.Source.New(name)
	if src == nil {
		r.unread[dir] = name + " cannot be read"
		return nil
	}
	file, err := parser.ParseFile(r.fset, name, src, parser.SkipObjectResolution)
	if file != nil && file.Name.Name == "documentation" {
		// The go command leaves it out.
		return nil
	}
	cgo := file != nil && slices.ContainsFunc(file.Imports, func(imported *ast.ImportSpec) bool { return importOf(imported) == "C" })
	builds := func(tags []string) bool { return cfg.builds(name, src, tags) && (cfg.Build.Cgo || !cgo) }
	plain := builds(cfg.Build.Tags)
	if !plain && !slices.ContainsFunc(cfg.Variants, func(v Variant) bool { return builds(slices.Concat(cfg.Build.Tags, v.Tags)) }) && !r.recorded(dir, name, file, err != nil) {
		return nil
	}
	if err != nil {
		r.unread[dir] = name + " does not parse"
		return nil
	}
	f := &goSource{name: name, file: file}
	if !plain {
		f.build = strings.Join(slices.Concat(constraints(src), systemOf(cfg, name)), " ")
		if cgo || f.build == "" {
			f.build += " cgo"
		}
	}
	return f
}

// recorded reports whether the binaries that the map was recorded with may
// have held a file that no pass of the tests builds here. The map holds each
// function of these binaries that has code, and each test, but neither tells
// of a file that declares none.
func (r *typeReader) recorded(dir, name string, file *ast.File, broken bool) bool {
	if len(r.s.ix.byFile[name]) > 0 {
		return true
	}
	if broken {
		return false
	}
	tells := false
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		switch {
		case !ok:
		case !strings.HasSuffix(name, "_test.go"):
			tells = tells || fn.Body != nil && len(fn.Body.List) > 0
		case fn.Recv == nil && isTestName(fn.Name.Name):
			if _, held := r.s.place[dir+" "+fn.Name.Name]; held {
				return true
			}
			tells = true
		}
	}
	return !tells
}

// constraints returns the lines of a Go file that say when it is built.
func constraints(src []byte) []string {
	var lines []string
	for line := range bytes.Lines(src) {
		text := string(bytes.TrimSpace(line))
		if constraint.IsGoBuild(text) || constraint.IsPlusBuild(text) {
			lines = append(lines, text)
		} else if strings.HasPrefix(text, "package ") {
			break
		}
	}
	return lines
}

// systemOf returns the parts of a file's name that say on which system it is
// built, where this is another one.
func systemOf(cfg *Config, name string) []string {
	if cfg.builds(name, []byte("package p\n"), cfg.Build.Tags) {
		return nil
	}
	elements := strings.Split(strings.TrimSuffix(strings.TrimSuffix(path.Base(name), ".go"), "_test"), "_")
	return elements[max(1, len(elements)-2):]
}

// importOf returns the path that an import names.
func importOf(imported *ast.ImportSpec) string {
	importPath, _ := strconv.Unquote(imported.Path.Value)
	return importPath
}

// check checks files as the package of an import path, and returns what the
// names of all of them stand for.
func (r *typeReader) check(importPath string, files []*goSource) (*types.Package, *types.Info) {
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{}, Instances: map[*ast.Ident]types.Instance{},
	}
	parsed := make([]*ast.File, len(files))
	for i, f := range files {
		parsed[i] = f.file
	}
	// Every name from outside is an error: none counts.
	config := types.Config{Importer: r, Error: func(error) {}, FakeImportC: true}
	pkg, _ := config.Check(importPath, r.fset, parsed, info)
	for _, f := range files {
		dir := path.Dir(f.name)
		if f.file.Name.Name != pkg.Name() {
			// The checker reads nothing of it.
			r.unread[dir] = f.name + " is of another package than the files beside it"
		}
		for _, imported := range f.file.Imports {
			if inner, ok := r.s.in.Config.PackageDir(importOf(imported)); ok {
				add(r.imports, dir, inner)
			}
		}
	}
	for id, use := range info.Instances {
		var params *types.TypeParamList
		switch generic := info.Uses[id].(type) {
		case *types.Func:
			params = generic.Origin().Signature().TypeParams()
		case *types.TypeName:
			params = typeParams(generic)
		}
		for i := range min(params.Len(), use.TypeArgs.Len()) {
			r.standsFor(params.At(i), use.TypeArgs.At(i), r.fset.File(id.Pos()).Name())
		}
	}
	return pkg, info
}

// code reads the facts of checked files.
func (r *typeReader) code(pkg *types.Package, info *types.Info, files []*goSource) {
	for _, f := range files {
		if f.build != "" && f.build != r.build {
			// It stands here for what it declares.
			continue
		}
		dir := path.Dir(f.name)
		if r.undeclared[dir] == nil {
			r.undeclared[dir] = &undeclared{reads: map[string]int{}, missing: map[*ast.Ident]undeclaredName{}}
		}
		reader := codeReader{
			facts: &r.typeFacts, fset: r.fset, info: info, pkg: pkg, at: codeAt{file: f.name}, dir: r.s.in.Config.PackageDir,
			over: map[*ast.FuncLit]bool{}, system: map[ast.Expr]bool{}, names: r.undeclared[dir], bases: map[string]*ast.Ident{},
		}
		reader.file(f.file)
	}
}

// workspace returns a package of the workspace by its import path, nil for
// one that is none.
func (r *typeReader) workspace(importPath string) *workPackage {
	if r.under != nil && r.under.base.Path() == importPath {
		return r.under
	}
	if dir, ok := r.s.in.Config.PackageDir(importPath); ok {
		return r.read(dir)
	}
	return nil
}

// Import returns a package by its import path (types.Importer). One from
// outside has no contents, and no name that a file can hold: what a guessed
// one hides would have no type either.
func (r *typeReader) Import(importPath string) (*types.Package, error) {
	if importPath == "unsafe" {
		return types.Unsafe, nil
	}
	if pkg := r.workspace(importPath); pkg != nil {
		if apart := pkg.apart[r.build]; apart != nil {
			return apart, nil
		}
		return pkg.base, nil
	}
	if pkg, ok := r.written[importPath]; ok {
		return pkg, nil
	}
	if text, ok := outsideTypes[importPath]; ok {
		file, err := parser.ParseFile(r.fset, importPath, text, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		config := types.Config{Importer: r, Error: func(error) {}}
		r.written[importPath], _ = config.Check(importPath, r.fset, []*ast.File{file}, nil)
		return r.written[importPath], nil
	}
	pkg := types.NewPackage(importPath, "?")
	pkg.MarkComplete()
	return pkg, nil
}
