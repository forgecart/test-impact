// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/forgecart/test-impact/internal/protofile"
)

// What generated code that the repository does not hold imports (Generated.Dirs
// of the config). The order the packages of a test binary start in hangs on
// that (schedule.go), and no plan can read it in the tree. The recording can:
// the code is in place then. So the map holds, for each such package, all that
// it imports in each build of the tests (Package.Builds), and a plan takes it
// from there for the tree before the change and for the one after it.
//
// It takes it only where neither the change nor a landing since the map's
// commit changed what the package is generated from (remade):
//
//   - a proto file, for the package its go_package names, those below it, where
//     the code of its services goes, and those of proto.importsEvery. One that
//     keeps what its package imports (protofile.KeepsImports) is let pass, where
//     no recorded function shows that a generator nobody knows wrote code for
//     it. What a file hands on (import public), or a go_package that is another
//     now, may change what the code of the files that import it does, and then
//     no generated package is told;
//   - a file of the typed queries, for the packages sqlc generates from it;
//   - any other file the config names (from, fromContaining), a go.mod that
//     decides what the tests are built from, which pins the generators too, and
//     a file of these that cannot be read: for every generated package.

// BuildImports is what a package imports in some builds of the tests.
type BuildImports struct {
	// Builds are those builds, each by its system, whether it uses cgo, and its
	// tags (testBuild.name); nil where every build compiles each file of the
	// package.
	Builds []string `json:"builds,omitempty"`
	// Imports are the import paths of all that it imports, of the workspace and
	// outside it, sorted, but for unsafe, which holds no code.
	Imports []string `json:"imports,omitempty"`
	// Starts is set where a file has an init function that the compiler keeps.
	Starts bool `json:"starts,omitempty"`
}

// ImportsOfBuilds reads what the package in dir imports in each build of the
// tests, from its Go files by their names (Package.Builds); test files do not
// count. nil where one does not parse, or no build has a file of it.
func ImportsOfBuilds(cfg *Config, dir string, files map[string][]byte) []BuildImports {
	type goFile struct {
		path, name string
		imports    []string
		starts     bool
	}
	var held []goFile
	alike := true
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".") {
			continue
		}
		tree, err := parser.ParseFile(token.NewFileSet(), "", files[name], parser.SkipObjectResolution)
		if err != nil {
			return nil
		}
		specs, ok := importSpecs(files[name])
		if !ok {
			return nil
		}
		file := dir + "/" + name
		alike = alike && unconstrained(file, files[name]) && !importsPath(specs, "C")
		held = append(held, goFile{path: file, name: name, imports: importedBy(dir, specs), starts: slices.ContainsFunc(tree.Decls, func(decl ast.Decl) bool {
			fn, ok := decl.(*ast.FuncDecl)
			return ok && fn.Recv == nil && fn.Name.Name == "init" && keptInit(fn)
		})})
	}
	read := func(holds func(goFile) bool) (of BuildImports, some bool) {
		imports := map[string]bool{}
		for _, file := range held {
			if !holds(file) {
				continue
			}
			some, of.Starts = true, of.Starts || file.starts
			for _, importPath := range file.imports {
				imports[importPath] = true
			}
		}
		of.Imports = sortedKeys(imports)
		return of, some
	}
	if alike {
		if of, some := read(func(goFile) bool { return true }); some {
			return []BuildImports{of}
		}
		return nil
	}
	var out []BuildImports
	for _, b := range cfg.testBuilds() {
		of, some := read(func(file goFile) bool { return buildHolds(file.path, files[file.name], b.cgo, b.tags) })
		if !some {
			continue
		}
		like := slices.IndexFunc(out, func(other BuildImports) bool {
			return other.Starts == of.Starts && slices.Equal(other.Imports, of.Imports)
		})
		if like < 0 {
			like, out = len(out), append(out, of)
		}
		out[like].Builds = append(out[like].Builds, b.name())
	}
	return out
}

// name names a build in the map (BuildImports.Builds): the plan may run with
// another config than the recording, or on another system.
func (b testBuild) name() string {
	name := build.Default.GOOS + "/" + build.Default.GOARCH
	if b.cgo {
		name += " cgo"
	}
	if len(b.tags) > 0 {
		name += " " + strings.Join(sortedSet(slices.Clone(b.tags)), ",")
	}
	return name
}

// joinBuilds returns what two recordings of one commit say of the builds of a
// package: what the one says that says anything, and nothing where they do not
// agree.
func joinBuilds(a, b []BuildImports) []BuildImports {
	switch {
	case len(a) == 0:
		return b
	case len(b) == 0:
		return a
	case !slices.EqualFunc(a, b, func(x, y BuildImports) bool {
		return x.Starts == y.Starts && slices.Equal(x.Builds, y.Builds) && slices.Equal(x.Imports, y.Imports)
	}):
		return nil
	}
	return a
}

// ForgetBuilds takes from the map what it says of the imports of the generated
// packages (Package.Builds) of which a source is among changes. It is for the
// map that a landing carries of which nothing was recorded: nobody read the code
// generated since, and the map of the landing's commit no longer tells that the
// source changed. Where nothing says which packages are the workspace's (cfg is
// nil), it forgets those of every package.
func (m *Map) ForgetBuilds(cfg *Config, changes []Change, src Source) {
	remade := func(string) string { return "" }
	if cfg == nil {
		remade = func(dir string) string { return "nothing says what " + dir + " is generated from" }
	} else if slices.ContainsFunc(slices.Collect(maps.Values(m.Packages)), func(p Package) bool { return len(p.Builds) > 0 }) {
		in := Input{Module: m.Module, Config: cfg, Map: m, Source: src, Changes: changes}
		remade = newReading(in).selection(in).remade
	}
	packages := maps.Clone(m.Packages)
	for dir, p := range packages {
		if len(p.Builds) > 0 && remade(dir) != "" {
			p.Builds = nil
			packages[dir] = p
		}
	}
	m.Packages = packages
}

// generatedStarter reads a package of generated code into p from the map. It
// has a place in the order and acts at start, for generated code registers what
// it declares (startFacts): the place is certain where the recording saw an init
// function, or where a package it imports has one.
func (s *selection) generatedStarter(p *starter) {
	recorded := s.in.Map.Packages[p.dir].Builds
	if p.part != ownFiles || len(recorded) == 0 {
		p.why = p.dir + " is generated code, which the tree does not hold"
		return
	}
	if p.why = s.remade(p.dir); p.why != "" {
		return
	}
	builds := s.in.Config.testBuilds()
	if recorded[0].Builds == nil {
		builds = builds[:1]
	}
	p.builds = nil
	for _, b := range builds {
		at := slices.IndexFunc(recorded, func(of BuildImports) bool { return of.Builds == nil || slices.Contains(of.Builds, b.name()) })
		if at < 0 {
			p.why = "the map does not say what " + p.dir + " imports in the build " + b.name()
			return
		}
		// The place in the map stands for the files, which nobody reads again.
		held := &builtStarter{files: []string{p.dir + " " + strconv.Itoa(at)}, imports: recorded[at].Imports, own: mayPlace, read: true}
		if recorded[at].Starts {
			held.own = placed
		}
		p.builds = append(p.builds, held)
	}
}

// remadeCode says which generated packages may import something else than the
// map says, each with why: every one of them, those in a directory or below it,
// and those in one.
type remadeCode struct {
	every     string
	below, in map[string]string
}

// remade says why the package of generated code in dir may import something else
// than the map says, "" where it does not.
func (s *selection) remade(dir string) string {
	if s.start.remade == nil {
		s.start.remade = s.readRemade()
	}
	r := s.start.remade
	if r.every != "" {
		return r.every
	}
	if s.goChanged(dir) {
		return "a Go file of " + dir + ", which is generated code, changed"
	}
	if why := r.in[dir]; why != "" {
		return why
	}
	for at := dir; at != "." && at != "/"; at = path.Dir(at) {
		if why := r.below[at]; why != "" {
			return why
		}
	}
	return ""
}

// readRemade is remade's reading of the files that differ since the map's commit.
func (s *selection) readRemade() *remadeCode {
	cfg, r := s.in.Config, &remadeCode{below: map[string]string{}, in: map[string]string{}}
	for _, c := range slices.Concat(s.in.Changes, s.in.Since) {
		if r.every != "" {
			break
		}
		why := "code is generated from " + c.Path + ", which changed"
		switch sql := strings.HasSuffix(c.Path, ".sql"); {
		case cfg.ProtoSource(c.Path):
			s.remadeByProto(r, c.Path, why)
		case s.decidesLinks(c.Path), cfg.sqlcFile(c.Path) && s.typed().broken[c.Path] != "", sql && cfg.Generated.Sqlc != nil && s.typed().problem != "":
			r.every = why
		default:
			dirs := s.generatedInto(c.Path)
			if sqlc := cfg.Generated.Sqlc; sqlc != nil && sqlc.QueriesPackage.From != "" && sql {
				if at := strings.Index(c.Path, sqlc.QueriesPackage.From); at >= 0 {
					dirs = append(dirs, c.Path[:at]+sqlc.QueriesPackage.To)
				}
			}
			for _, dir := range dirs {
				r.in[dir] = why
			}
			if len(dirs) == 0 && cfg.GeneratedFrom(c.Path) {
				r.every = why
			}
		}
	}
	return r
}

// remadeByProto notes in r what a changed proto file has imported otherwise.
func (s *selection) remadeByProto(r *remadeCode, file, why string) {
	cfg := s.in.Config
	in := func(changes []Change) bool {
		return slices.ContainsFunc(changes, func(c Change) bool { return c.Path == file })
	}
	versions, both := [][]byte{s.in.Source.Old(file), s.in.Source.New(file)}, in(s.in.Since) && in(s.in.Changes)
	if both && s.twice[file] {
		versions = append(versions, s.in.Source.(BaseSource).Base(file))
	}
	// A version that is not there keeps nothing, and nor does one that cannot be
	// read: the tree before the change is then neither of the two.
	keeps, public := !both || s.twice[file], false
	var read []protofile.File
	var dirs []string
	for _, src := range versions {
		if src == nil {
			keeps = false
			continue
		}
		f, parses := protofile.Parse(src)
		dir, _, ok := goPackage(src, cfg)
		if !parses || !ok {
			r.every = why
			return
		}
		read, dirs, public = append(read, f), append(dirs, dir), public || f.Public()
		keeps = keeps && protofile.KeepsImports(read[0], f)
	}
	if dirs = sortedSet(dirs); keeps && !s.byAnother(dirs[0], file) {
		return
	}
	if public || len(dirs) > 1 {
		r.every = why
		return
	}
	for _, dir := range slices.Concat(dirs, cfg.Generated.Proto.ImportsEvery) {
		r.below[dir] = why
	}
}

// byAnother reports whether a recorded function shows that a generator nobody
// knows wrote code for a proto file, whose Go code goes to dir.
func (s *selection) byAnother(dir, file string) bool {
	for name := range s.ix.byFile {
		if by, ok := s.generatedFrom(name, dir, file); ok && by == anotherGenerator {
			return true
		}
	}
	return false
}
