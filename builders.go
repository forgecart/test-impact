// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"slices"
	"strconv"
	"strings"
)

// What the builders of shared state reach.
//
// A Share's paths stand for the code its builders reach: a change under
// them reaches every test that executed the share's entry, since only the
// process that built the state executed the code that built it. Most of a
// package under the paths is not that code. A change to the bodies of
// functions alone reaches the state only through a function the builders
// reach, so where the share names its builders (Share.Builders), such a
// change applies the share only where a changed function is among what the
// builders reach by name (builderReach); where none is, the file is judged
// as any Go file is, by the tests that executed what changed.
//
// The share is applied as before, to every test that executed its entry,
// wherever that cannot be shown (narrowable, reachesChange): for a share
// without builders, or of the kit's held fixture (Share.Held, which judges
// by what each holder executed, held.go); for a file added or removed, one
// a path of the share names by itself (the config lists such a file for
// what no name leads to, as the migrations a migrator opens through an
// fs.FS value), or one a package embeds; for a change beyond the bodies of
// functions (a declaration, an import, an init function, a variable, a
// //go: directive, a build constraint, a method that came, went or changed
// its signature, a version that does not parse); and where the reach cannot
// be worked out (a builder neither tree declares, a reached file that does
// not parse).
//
// The reach is by name, as a repository's guard that everything the
// builders reach lies under the share's paths follows it, and wider:
// from each builder it follows the names a reached declaration names, in
// its own package and, through an import, in the imported package of the
// workspace, the package's init functions with them. A method counts as
// reached where a method of its name is, where a reached body selects its
// name on any value (an interface's method may be any type's), or where its
// receiver's type is reached (code outside the workspace, such as fmt or
// sort, calls a value's methods). A function its package, test files
// included, names other than as what a call calls is a value that may be
// called from anywhere, and counts as reached; so does an exported one that
// a reached package names so.

// builderReach is what the builders of a Share reach by name, in the map's
// commit and in the tree under test together.
type builderReach struct {
	// problem says why the reach cannot judge a change; "" where it can.
	problem string
	// seen are the declarations reached, each "<file>#<name>", a method by
	// its name alone; selected the names a reached body selects on a value
	// other than an import; types the reached type declarations, each
	// "<dir> <name>"; values the names a package the walk entered names
	// other than as what a call calls, each "<dir> <name>" (namedAsValues).
	seen     map[string]bool
	selected map[string]bool
	types    map[string]bool
	values   map[string]bool
}

// reachWalk follows what the builders reach in one tree.
type reachWalk struct {
	src  Source
	cfg  *Config
	read func(string) []byte
	out  *builderReach
	// files are the parsed Go files of each package directory, test files
	// left out.
	files map[string][]*reachFile
	// entered are the package directories a declaration of which was
	// reached; visited the "<dir> <name>" already followed.
	entered map[string]bool
	visited map[string]bool
}

// reachFile is one parsed Go file and, once resolved, the packages of the
// workspace it imports, by the name the file knows each by; dots are those
// it imports with a dot.
type reachFile struct {
	path     string
	file     *ast.File
	resolved bool
	imports  map[string]string
	dots     []string
}

// builderReachOf returns what the builders of share reach, worked out once
// for the selection.
func (s *selection) builderReachOf(share Share) *builderReach {
	key := strings.Join(share.Builders, " ")
	if r, ok := s.builders[key]; ok {
		return r
	}
	r := &builderReach{seen: map[string]bool{}, selected: map[string]bool{}, types: map[string]bool{}, values: map[string]bool{}}
	for _, read := range []func(string) []byte{s.in.Source.Old, s.in.Source.New} {
		w := &reachWalk{src: s.in.Source, cfg: s.in.Config, read: read, out: r,
			files: map[string][]*reachFile{}, entered: map[string]bool{}, visited: map[string]bool{}}
		for _, builder := range share.Builders {
			file, fn := splitKey(builder)
			w.visit(path.Dir(file), fn[strings.LastIndexByte(fn, '.')+1:])
		}
	}
	for _, builder := range share.Builders {
		file, fn := splitKey(builder)
		if r.problem == "" && !r.seen[file+"#"+fn[strings.LastIndexByte(fn, '.')+1:]] {
			r.problem = "neither tree declares its builder " + show(builder)
		}
	}
	if s.builders == nil {
		s.builders = map[string]*builderReach{}
	}
	s.builders[key] = r
	return r
}

// parse returns the parsed Go files of the package in dir: those the tree
// under test lists, each as the walk's tree has it. A file that does not
// parse leaves the reach a problem.
func (w *reachWalk) parse(dir string) []*reachFile {
	if files, ok := w.files[dir]; ok {
		return files
	}
	var files []*reachFile
	for _, file := range w.src.GoFiles(dir) {
		data := w.read(file)
		if data == nil {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), "", data, parser.SkipObjectResolution)
		if err != nil {
			if w.out.problem == "" {
				w.out.problem = file + ", which the builders' package or one they reach holds, does not parse"
			}
			continue
		}
		files = append(files, &reachFile{path: file, file: parsed})
	}
	w.files[dir] = files
	return files
}

// resolve fills in the packages of the workspace f imports.
func (w *reachWalk) resolve(f *reachFile) {
	if f.resolved {
		return
	}
	f.resolved, f.imports = true, map[string]string{}
	for _, spec := range f.file.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		inner, ok := w.cfg.PackageDir(importPath)
		if !ok {
			continue
		}
		switch {
		case spec.Name == nil:
			// The name the package's clause gives it, which need not be
			// the last element of its path.
			name := path.Base(inner)
			if files := w.parse(inner); len(files) > 0 {
				name = files[0].file.Name.Name
			}
			f.imports[name] = inner
		case spec.Name.Name == ".":
			f.dots = append(f.dots, inner)
		case spec.Name.Name != "_":
			f.imports[spec.Name.Name] = inner
		}
	}
}

// enter notes, the first time a declaration of the package in dir is
// reached, the names the package names other than as what a call calls,
// and follows its init functions, which each process that links the
// package runs, the builder's too.
func (w *reachWalk) enter(dir string) {
	if w.entered[dir] {
		return
	}
	w.entered[dir] = true
	for _, f := range w.parse(dir) {
		w.resolve(f)
		namedAsValues(f.file, dir, f.imports, w.out.values)
	}
	w.visit(dir, "init")
}

// visit follows the declarations of name in the package in dir: its
// functions and methods of that name, and its type, constant or variable.
func (w *reachWalk) visit(dir, name string) {
	if w.visited[dir+" "+name] {
		return
	}
	w.visited[dir+" "+name] = true
	for _, f := range w.parse(dir) {
		for _, decl := range f.file.Decls {
			var body ast.Node
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Name.Name == name {
					body = d
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						if s.Name.Name == name {
							body = s
							w.out.types[dir+" "+name] = true
						}
					case *ast.ValueSpec:
						if slices.ContainsFunc(s.Names, func(n *ast.Ident) bool { return n.Name == name }) {
							body = s
						}
					}
				}
			}
			if body == nil {
				continue
			}
			w.out.seen[f.path+"#"+name] = true
			w.enter(dir)
			w.follow(dir, f, body)
		}
	}
}

// follow visits what a reached declaration of the file f in dir names.
func (w *reachWalk) follow(dir string, f *reachFile, body ast.Node) {
	w.resolve(f)
	ast.Inspect(body, func(n ast.Node) bool {
		switch e := n.(type) {
		case *ast.SelectorExpr:
			if x, ok := e.X.(*ast.Ident); ok {
				if inner, ok := f.imports[x.Name]; ok {
					w.visit(inner, e.Sel.Name)
					return false
				}
			}
			w.out.selected[e.Sel.Name] = true
			w.visit(dir, e.Sel.Name)
		case *ast.Ident:
			w.visit(dir, e.Name)
			for _, inner := range f.dots {
				w.visit(inner, e.Name)
			}
		}
		return true
	})
}

// namedAsValues adds to values each name file, of the package in dir,
// names other than as what a call calls or a declaration declares: "<dir>
// <name>" for a name alone or selected on a value, and "<package> <name>"
// for one selected on an import of the workspace (imports, by the name the
// file knows each by). A function named so is a value that code anywhere
// may call.
func namedAsValues(file *ast.File, dir string, imports map[string]string, values map[string]bool) {
	called := map[ast.Expr]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		switch e := n.(type) {
		case *ast.CallExpr:
			fun := ast.Unparen(e.Fun)
			for {
				// A generic function's instance is called as the function.
				if ix, ok := fun.(*ast.IndexExpr); ok {
					fun = ast.Unparen(ix.X)
				} else if ix, ok := fun.(*ast.IndexListExpr); ok {
					fun = ast.Unparen(ix.X)
				} else {
					break
				}
			}
			called[fun] = true
		case *ast.FuncDecl:
			called[e.Name] = true
		case *ast.SelectorExpr:
			if !called[e] {
				values[dir+" "+e.Sel.Name] = true
				if x, ok := e.X.(*ast.Ident); ok && imports[x.Name] != "" {
					values[imports[x.Name]+" "+e.Sel.Name] = true
				}
			}
			called[e.Sel] = true
		case *ast.Ident:
			if !called[e] {
				values[dir+" "+e.Name] = true
			}
		}
		return true
	})
}

// reaches reports whether the builders reach the function fn of file, a
// method by "<type>.<name>", or whether it is a value code anywhere may
// call (values, the own package's among them).
func (r *builderReach) reaches(file, fn string, values map[string]bool) bool {
	dir := path.Dir(file)
	receiver, name, method := strings.Cut(fn, ".")
	if !method {
		name = receiver
	}
	if r.seen[file+"#"+name] || r.values[dir+" "+name] || values[dir+" "+name] {
		return true
	}
	return method && (r.selected[name] || r.types[dir+" "+receiver])
}

// narrowable reports whether a changed Go file under the paths of share
// can be judged by what its builders reach (builderReach).
func (s *selection) narrowable(share Share, c Change, change GoChange) bool {
	switch {
	case share.Held, len(share.Builders) == 0, c.Status != 'M', share.names(c.Path), len(s.ix.embeds(c.Path)) > 0:
		return false
	case change.Unreadable || change.File || change.Directives || change.InitChanged || change.NewInit || change.Live ||
		len(change.Names)+len(change.Members)+len(change.Vars)+len(change.Imports) > 0:
		// Beyond the bodies of functions.
		return false
	}
	return len(change.Funcs)+len(change.Added) > 0
}

// reachesChange reports whether the builders of share reach a function of
// the changed file, with the functions that changed where they reach none;
// it reports true wherever the reach cannot say (narrowable).
func (s *selection) reachesChange(share Share, c Change, change GoChange) (bool, []string) {
	if !s.narrowable(share, c, change) {
		return true, nil
	}
	r := s.builderReachOf(share)
	if r.problem != "" {
		return true, nil
	}
	values, ok := s.valuesIn(path.Dir(c.Path))
	if !ok {
		return true, nil
	}
	changed := slices.Concat(change.Funcs, change.Added)
	slices.Sort(changed)
	for _, fn := range changed {
		if r.reaches(c.Path, fn, values) {
			return true, nil
		}
	}
	return false, changed
}

// valuesIn returns the names the package in dir names other than as what a
// call calls (namedAsValues), in either tree, its test files among its
// files: those the tree under test lists; false where a file does not
// parse.
func (s *selection) valuesIn(dir string) (map[string]bool, bool) {
	if values, ok := s.values[dir]; ok {
		return values, values != nil
	}
	values := map[string]bool{}
	for _, read := range []func(string) []byte{s.in.Source.Old, s.in.Source.New} {
		for _, file := range append(s.in.Source.GoFiles(dir), s.in.Source.TestFiles(dir)...) {
			data := read(file)
			if data == nil {
				continue
			}
			parsed, err := parser.ParseFile(token.NewFileSet(), "", data, parser.SkipObjectResolution)
			if err != nil {
				values = nil
				break
			}
			namedAsValues(parsed, dir, nil, values)
		}
		if values == nil {
			break
		}
	}
	if s.values == nil {
		s.values = map[string]map[string]bool{}
	}
	s.values[dir] = values
	return values, values != nil
}

// names reports whether a path of the share names file by itself: a file,
// not a directory or the start of a name.
func (share Share) names(file string) bool {
	for _, pattern := range share.Paths {
		if !strings.HasSuffix(pattern, "/") && !strings.HasSuffix(pattern, "*") && matches(pattern, file) {
			return true
		}
	}
	return false
}
