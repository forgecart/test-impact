// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"cmp"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"slices"
	"strconv"
	"strings"
)

// A first import of a package outside the workspace: one of the standard
// library, or of another module. What it links anew is read from the source
// the tests are built from (OutsideSource) and judged as a package of the
// workspace is: one with an init function, an initialiser that can do more
// than make its value, cgo, assembly or another linked file that is not Go may
// do anything when a process starts, and so may one whose source is not at
// hand. Every test then runs whose binary links the importer.
//
// The import also has the importer start after more packages than it did, and
// every package that waits for the importer. No other two packages change
// places: the linker always starts the first by name of those whose imports
// have started, so packages that wait for none of these are ordered among
// themselves as they were. Where the importer, and all that waits for it, only
// make values of their own when they start, and read none that another package
// may have changed by then, nothing can tell when they did (movers). Nor can
// anything where those that act start in the order they did (inOrder,
// schedule.go), which is asked first.

// OutsideSource is a Source that also reads packages outside the workspace.
// Without one, every first import of such a package counts as one that may do
// anything when a process starts.
type OutsideSource interface {
	DirSource
	// Outside returns the import paths of packages outside the workspace and
	// of every package they import, directly or through others, as the tests
	// of the tree under test are built. ok is false where that cannot be told,
	// or a package of the workspace is among them. The files each is built
	// from, in any pass of the tests, are then in GoFiles and Files of "/" and
	// its import path, and New reads them.
	Outside(importPaths ...string) (linked []string, ok bool)
}

// outsidePath reports whether a directory or a file is one of a package
// outside the workspace (OutsideSource). No path of the repository starts so.
func outsidePath(file string) bool { return strings.HasPrefix(file, "/") }

// packageAt returns the directory of the package at an import path: of the
// workspace (Config.PackageDir), or outside it (OutsideSource). The source is
// asked once for each: every test binary asks for much the same ones.
func (s *selection) packageAt(importPath string) (dir string, ok bool) {
	if dir, ok := s.in.Config.PackageDir(importPath); ok {
		return dir, true
	}
	src, ok := s.in.Source.(OutsideSource)
	if !ok {
		return "", false
	}
	known, asked := s.start.atHand[importPath]
	if !asked {
		_, known = src.Outside(importPath)
		s.start.atHand[importPath] = known
	}
	return "/" + importPath, known
}

// ownStart are variables of the standard library, by the import path of their
// package, whose values are made when a process starts by code that no rule for
// a pure initialiser covers. What makes them reads the environment, the
// arguments of the process and the system it runs on, and writes nothing but
// variables of the same package, so that code of no other can tell. go/build,
// whose Default is the build context of the running system, and all it imports
// need these.
var ownStart = map[string][]string{
	"go/build": {"Default", "ToolDir"},
	"go/doc":   {"noteCommentRx", "noteMarkerRx", "outputPrefix", "underscore"},
	"internal/buildcfg": {
		"Experiment", "FramePointerEnabled", "GO386", "GOAMD64", "GOARCH", "GOARM", "GOARM64", "GOFIPS140", "GOMIPS", "GOMIPS64",
		"GOOS", "GOPPC64", "GORISCV64", "GOROOT", "GOWASM", "ToolTags",
	},
	"internal/lazyregexp": {"inTest"},
	"internal/platform":   {"distInfo"},
}

// modulesTold says why a test of the binary of the package binary may see that
// a package was linked anew (members), whatever that does at start; "" where
// none may. A package of a module that the binary linked nothing of adds one to
// the list of the modules it is built from, which any code can ask for. So the
// Go files of the binary are searched for that, but those of the standard
// library, which brings no module and does not ask.
func (s *selection) modulesTold(binary string, members []string) string {
	if !slices.ContainsFunc(members, func(member string) bool { return outsidePath(member) && domain(member[1:]) }) {
		return ""
	}
	src := s.in.Source.(OutsideSource)
	asks := func(files []string) string {
		for _, file := range files {
			if text := src.New(file); bytes.Contains(text, []byte("ReadBuildInfo")) || bytes.Contains(text, []byte("debug/buildinfo")) {
				return file + " may read which modules the binary is built from"
			}
		}
		return ""
	}
	if why := asks(src.TestFiles(binary)); why != "" {
		return why
	}
	dirs, ok := s.otherModules(binary)
	if !ok {
		return "whether a package of another module reads which modules the binary is built from cannot be told"
	}
	for importPath := range s.ix.linked[binary] {
		if dir, ok := s.in.Config.PackageDir(importPath); ok {
			dirs = append(dirs, dir)
		}
	}
	slices.Sort(dirs)
	for _, dir := range dirs {
		why, known := s.start.modules[dir]
		if !known {
			why = asks(src.GoFiles(dir))
			s.start.modules[dir] = why
		}
		if why != "" {
			return why
		}
	}
	return ""
}

// otherModules returns the directories of the packages of other modules that
// the test binary of the package binary links (OutsideSource); ok is false
// where one of them cannot be told, or imports a package of the workspace.
func (s *selection) otherModules(binary string) (dirs []string, ok bool) {
	var paths []string
	for importPath := range s.ix.linked[binary] {
		if _, ok := s.in.Config.PackageDir(importPath); !ok && domain(importPath) {
			dirs, paths = append(dirs, "/"+importPath), append(paths, importPath)
		}
	}
	if len(paths) == 0 {
		return nil, true
	}
	src, ok := s.in.Source.(OutsideSource)
	if ok {
		_, ok = src.Outside(paths...)
	}
	return dirs, ok
}

// domain reports whether an import path starts with a domain, as those of
// modules do and those of the standard library do not.
func domain(importPath string) bool {
	first, _, _ := strings.Cut(importPath, "/")
	return strings.Contains(first, ".")
}

// quietLink reports whether a //go:linkname directive of a file only lets
// other packages name what the file declares, or gives a function that the
// file declares without a body the one of another package. Neither does
// anything before the function is called.
func quietLink(file *ast.File, directive string) bool {
	fields := strings.Fields(directive)
	return fields[0] == "//go:linkname" && (len(fields) == 2 || slices.ContainsFunc(file.Decls, func(decl ast.Decl) bool {
		fn, ok := decl.(*ast.FuncDecl)
		return ok && fn.Recv == nil && fn.Body == nil && fn.Name.Name == fields[1]
	}))
}

// firstOutside says why the test binary of the package binary may act
// otherwise once the package importer, which it links, waits for packages linked
// anew (members) that do nothing at start; "" where nothing can tell.
func (s *selection) firstOutside(importer, binary string, members []string) string {
	key := s.treeName(true) + " " + importer + " " + binary
	why, ok := s.start.moved[key]
	if !ok {
		if s.baseLinks(binary).told {
			// The tree shows what landed in the binary since the map's list.
			why = s.joinedLinks(binary)
		} else {
			_, why = s.testLinks(binary, false)
		}
		if why == "" {
			if why = s.lostEdge(importer); why == "" {
				why = s.inOrder(binary, later, func() string { return s.movers(binary, false, later, importer, binary) })
			}
		}
		s.start.moved[key] = why
	}
	if why == "" {
		why = s.modulesTold(binary, members)
	}
	return why
}

// movers says why it may matter that packages of the test binary of the
// package binary start later than they did, or earlier (when), "" where it does
// not. Those are
// the packages from, every other of the binary that waits for one of them, by
// the map or in the tree under test, or may by what generated code is made from
// now, and its test files; or, where external is
// set, the files of its external test package alone, which no package waits
// for. Where the map does not list what the binary links, all that waits for
// one of them counts.
func (s *selection) movers(binary string, external bool, when string, from ...string) string {
	cfg, src, linked := s.in.Config, s.in.Source, s.ix.linked[binary]
	var files, changed []string
	tests := func(of string) string {
		known := s.resolver(of, false)
		known.uncalled = true
		for _, file := range src.TestFiles(of) {
			data := src.New(file)
			if external && !s.externalTest(of, data) {
				continue
			}
			tree, err := parser.ParseFile(token.NewFileSet(), "", data, parser.SkipObjectResolution|parser.ParseComments)
			if err != nil {
				return moved + file + " does not parse"
			}
			if _, acts, _ := fileStartWork(file, tree, known); acts != "" {
				return moved + "the test files of " + of + " start " + when + ", and " + acts
			}
			files = append(files, file)
		}
		return ""
	}
	if why := tests(binary); why != "" {
		return why
	}
	for _, c := range slices.Concat(s.in.Changes, s.in.Since) {
		if strings.HasSuffix(c.Path, ".go") && !strings.HasSuffix(c.Path, "_test.go") {
			changed = append(changed, path.Dir(c.Path))
		}
	}
	// The external test package has no directory of its own.
	waits := map[string]bool{binary + "_test": true}
	for queue := from; len(queue) > 0; queue = queue[1:] {
		dir := queue[0]
		if waits[dir] {
			continue
		}
		waits[dir] = true
		// The package under test may be one of test files alone, and so may the
		// program that the tests of an imported map ran against.
		held, program := src.GoFiles(dir), dir
		if of, outer := strings.CutSuffix(dir, "_test"); outer && len(held) == 0 {
			program = of
		}
		served := s.in.Map.Imported && dir != binary && len(src.TestFiles(program)) > 0
		if acts := s.startFacts(dir).acts; acts != "" && (len(held) > 0 || dir != binary && !served) {
			return moved + dir + " starts " + when + ", and " + acts
		}
		files = append(files, held...)
		waiting, importers := len(queue), slices.Concat(s.ix.importers[dir], s.madeUsers(dir))
		for _, user := range slices.Concat(importers, changed) {
			if (linked == nil || linked[cfg.ImportPath(user)]) && (slices.Contains(importers, user) || slices.Contains(s.startFacts(user).imports, cfg.ImportPath(dir))) {
				queue = append(queue, user)
			}
		}
		if served && len(queue) == waiting {
			// Nothing of the program waits for it: it is the program.
			if why := tests(program); why != "" {
				return why
			}
		}
	}
	s.outsideAtHand(binary)
	if _, ok := s.otherModules(binary); !ok && !external {
		// The map does not say which packages of other modules import one of
		// the workspace.
		return moved + "what the packages of other modules wait for that the binary links cannot be told"
	}
	for _, file := range files {
		if read := s.readsOther(file); read != "" {
			return moved + file + " starts " + when + ", and an initialiser of it reads " + read + ", which another package may have changed by then"
		}
	}
	return ""
}

// readsOther returns a name of another package that an initialiser of a Go
// file reads when a process starts, "" where there is none but those of
// constants, functions and types: a variable may hold another value once
// more packages have started.
func (s *selection) readsOther(file string) string {
	tree, err := s.read.syntax.parse(s.in.Source.New(file))
	if err != nil {
		return "what cannot be told"
	}
	read := ""
	names := func(q string) pureDecls {
		for _, spec := range tree.Imports {
			importPath, _ := strconv.Unquote(spec.Path.Value)
			if dir, ok := s.packageAt(importPath); ok && (spec.Name == nil && s.clauseOf(dir, false) == q || spec.Name != nil && spec.Name.Name == q) {
				return s.pureIn(dir, false)
			}
		}
		return pureDecls{}
	}
	for _, value := range valued(tree) {
		if slices.ContainsFunc(tree.Imports, func(spec *ast.ImportSpec) bool { return spec.Name != nil && spec.Name.Name == "." }) {
			return "what a dot import may name"
		}
		for _, made := range value.Values {
			ast.Inspect(made, func(n ast.Node) bool {
				if _, later := n.(*ast.FuncLit); later {
					return false
				}
				if selector, ok := n.(*ast.SelectorExpr); ok {
					if q, ok := selector.X.(*ast.Ident); ok {
						of, name := names(q.Name), selector.Sel.Name
						if _, function := of.funcs[name]; !function && !of.constants[name] && !of.typeNames[name] {
							read = cmp.Or(read, q.Name+"."+name)
						}
					}
				}
				return true
			})
		}
	}
	return read
}
