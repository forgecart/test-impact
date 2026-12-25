// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"cmp"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
)

// What generated code that the repository does not hold imports (Generated.Dirs
// of the config). The order the packages of a test binary start in hangs on
// that (schedule.go), and no plan can read it in the tree. The recording can:
// the code is in place then. So the map holds, for each such package, all that
// it imports in each build of the tests (Package.Builds), and a plan takes it
// from there for the tree before the change and for the one after it.
//
// It takes that as it is for a tree in which nothing that the package is
// generated from (changedSources) is another than at the map's commit. Where a
// source is, what the generator made of it is bounded all the same. For each
// tree two sets of packages are worked out (madeCode): what the package surely
// imports, and what it may import beside. The order is that of the first set
// alone where each of the second that has a place in it starts before the
// package there (maySettle, schedule.go):
//
//   - a proto file, for the package its go_package names and those below it,
//     where the code of its services goes: its import lines say what their code
//     imports (generatedproto.go);
//   - a file of the typed queries, for the packages sqlc generates from it, and
//     a .sql file that no rule places, such as a migration, for each package
//     that sqlc makes: what sqlc writes for every query, for a type and for an
//     override of its config is known (generatedsql.go);
//   - any other file the config names (from, fromContaining), a go.mod that
//     decides what the tests are built from, which pins the generators too, and
//     a file of these that cannot be read, for every generated package, and a
//     config of sqlc for those it names: nothing bounds what these change, and
//     the order is not told for a binary that links such a package.
//
// Whether the package has an init function does not hang on its sources.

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
// packages (Package.Builds) that may be others with a source among changes. It is
// for the map that a landing carries of which nothing was recorded: nobody read
// the code generated since, and the map of the landing's commit no longer tells
// that the source changed. Where nothing says which packages are the workspace's
// (cfg is nil), it forgets those of every package.
func (m *Map) ForgetBuilds(cfg *Config, changes []Change, src Source) {
	stands := func(string, []BuildImports) bool { return false }
	if cfg != nil && slices.ContainsFunc(slices.Collect(maps.Values(m.Packages)), func(p Package) bool { return len(p.Builds) > 0 }) {
		in := Input{Module: m.Module, Config: cfg, Map: m, Source: src, Changes: changes}
		s := newReading(in).selection(in)
		stands = func(dir string, recorded []BuildImports) bool {
			made := s.madeCode(dir, false)
			return made.why == "" && slices.EqualFunc(made.builds, recorded, func(is madeBuild, was BuildImports) bool {
				return len(is.maybe) == 0 && slices.Equal(is.surely, was.Imports)
			})
		}
	}
	packages := maps.Clone(m.Packages)
	for dir, p := range packages {
		if len(p.Builds) > 0 && !stands(dir, p.Builds) {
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
	made := s.madeCode(p.dir, p.old)
	if p.why = made.why; p.why != "" {
		return
	}
	p.sources = made.sources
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
		held := &builtStarter{files: []string{p.dir + " " + strconv.Itoa(at)}, imports: made.builds[at].surely, maybe: made.builds[at].maybe, own: mayPlace, read: true}
		if recorded[at].Starts {
			held.own = placed
		}
		p.builds = append(p.builds, held)
	}
}

// madeCode is what a package of generated code imports in one tree: that of each
// build the map tells apart (Package.Builds), or why it cannot be told. sources
// are the files it is generated from that are others there than at the map's
// commit, nil where none is and the map says what it imports.
type madeCode struct {
	why     string
	sources []string
	builds  []madeBuild
}

// madeBuild are the import paths of the packages that a generated package surely
// imports in a build, whatever its generator made of a changed source, and of
// those that it may import beside, each sorted.
type madeBuild struct {
	surely, maybe []string
}

// madeCode returns the madeCode of the generated package in dir, which the map
// knows, in the tree before the change where old is set, and in the one under
// test where it is not. It is worked out once for each, however many binaries
// link the package.
func (s *selection) madeCode(dir string, old bool) *madeCode {
	key := s.treeName(old) + " " + dir
	made, ok := s.start.made[key]
	if !ok {
		made = s.readMadeCode(dir, old)
		s.start.made[key] = made
	}
	return made
}

// readMadeCode is madeCode's reading.
func (s *selection) readMadeCode(dir string, old bool) *madeCode {
	r := s.changedSources(old)
	made := &madeCode{why: r.doubt(dir)}
	if made.why == "" && s.goChanged(dir) {
		made.why = "a Go file of " + dir + ", which is generated code, changed"
	}
	if made.why != "" {
		return made
	}
	for _, b := range s.in.Map.Packages[dir].Builds {
		made.builds = append(made.builds, madeBuild{surely: b.Imports})
	}
	queries := r.queries[dir]
	if len(r.schemas) > 0 && s.sqlcPackages(old).holds(s.in.Config, dir) {
		queries = slices.Concat(queries, r.schemas)
	}
	s.madeOfProtos(made, dir, old, r)
	switch {
	case made.why != "" || len(queries) == 0:
	case len(made.sources) > 0:
		made.why = dir + " is generated from proto files and from typed queries"
	default:
		s.madeOfQueries(made, dir, old, queries)
	}
	if made.why != "" {
		made.builds = nil
	}
	return made
}

// changedSources are the files that code is generated from and that are others in
// one tree than at the map's commit.
type changedSources struct {
	// every says why no generated package can be told what it imports by now, ""
	// where that is not so. below says it of those in a directory or below it, and
	// in of those in one.
	every     string
	below, in map[string]string
	// protos are the proto files that have the code generated from them import
	// other packages (protofile.ImportsMoved), by the directory it goes to.
	protos map[string][]movedProto
	// queries are the changed files of the typed queries, by the directory of each
	// package that is generated from them, and schemas the .sql files of which
	// nothing says which packages they reach: each that sqlc makes.
	queries map[string][]string
	schemas []string
}

// doubt says why it cannot be told what the package in dir imports, "" where the
// sources do not say so.
func (r *changedSources) doubt(dir string) string {
	if why := cmp.Or(r.every, r.in[dir]); why != "" {
		return why
	}
	for at := dir; at != "." && at != "/"; at = path.Dir(at) {
		if why := r.below[at]; why != "" {
			return why
		}
	}
	return ""
}

// changedSources returns the changedSources of the tree before the change where
// old is set, and of the one under test where it is not.
func (s *selection) changedSources(old bool) *changedSources {
	key := s.treeName(old)
	r, ok := s.start.sources[key]
	if !ok {
		r = s.readChangedSources(old)
		s.start.sources[key] = r
	}
	return r
}

// readChangedSources is changedSources' reading.
func (s *selection) readChangedSources(old bool) *changedSources {
	cfg := s.in.Config
	r := &changedSources{below: map[string]string{}, in: map[string]string{}, protos: map[string][]movedProto{}, queries: map[string][]string{}}
	for _, file := range s.differsIn(old) {
		if r.every != "" {
			break
		}
		why := "code is generated from " + file + ", which changed"
		sqlc, sql := cfg.Generated.Sqlc, strings.HasSuffix(file, ".sql")
		switch {
		case old && s.unreadBase(file) && (cfg.GeneratedFrom(file) || len(s.generatedInto(file)) > 0):
			r.every = why + ", and the change's base cannot be read"
		case cfg.ProtoSource(file):
			s.changedProto(r, file, why, old)
		case s.decidesLinks(file), cfg.sqlcFile(file) && s.typed().broken[file] != "", sql && sqlc != nil && s.typed().problem != "":
			r.every = why
		default:
			dirs, models := s.generatedInto(file), s.modelsOf(file)
			if sql && sqlc != nil && sqlc.QueriesPackage.From != "" {
				if at := strings.Index(file, sqlc.QueriesPackage.From); at >= 0 {
					dirs = append(dirs, file[:at]+sqlc.QueriesPackage.To)
				}
			}
			for _, dir := range models {
				r.in[dir] = why
			}
			for _, dir := range sortedSet(dirs) {
				if sql {
					r.queries[dir] = append(r.queries[dir], file)
				} else {
					r.in[dir] = why
				}
			}
			switch {
			case len(dirs) > 0 || !cfg.GeneratedFrom(file):
			case sql && sqlc != nil:
				r.schemas = append(r.schemas, file)
			default:
				r.every = why
			}
		}
	}
	return r
}

// madeUsers returns the directories of the packages of generated code that may
// import the one in dir, before the change or after it, by what was made of a
// changed source: the map does not list them among its importers.
func (s *selection) madeUsers(dir string) []string {
	key := s.treeName(true)
	users, ok := s.start.madeUsers[key]
	if !ok {
		users = map[string][]string{}
		s.start.madeUsers[key] = users
		for user, p := range s.in.Map.Packages {
			if len(p.Builds) == 0 || !s.in.Config.GeneratedDir(user) {
				continue
			}
			for _, old := range []bool{true, false} {
				// One of which it cannot be told has no builds here.
				made := s.madeCode(user, old)
				for i, b := range made.builds {
					for _, importPath := range without(slices.Concat(b.surely, b.maybe), p.Builds[i].Imports) {
						users[importPath] = append(users[importPath], user)
					}
				}
			}
		}
	}
	return users[s.in.Config.ImportPath(dir)]
}

// differsIn returns the files that are others in a tree than at the map's
// commit, sorted: for the one before the change those that a landing changed,
// and for the one under test those of the change too, but for what it took back.
func (s *selection) differsIn(old bool) []string {
	changes := s.in.Since
	switch {
	case !old:
		changes = slices.Concat(changes, s.in.Changes)
	case s.sinceBase:
		return nil
	}
	var files []string
	for _, c := range changes {
		if old || !s.wholeBack(c.Path) {
			files = append(files, c.Path)
		}
	}
	return sortedSet(files)
}

// unreadBase reports whether both a landing and the change changed a file, and
// the source does not read the change's base, so that nothing shows the file as
// the change comes to it.
func (s *selection) unreadBase(file string) bool {
	in := func(changes []Change) bool {
		return slices.ContainsFunc(changes, func(c Change) bool { return c.Path == file })
	}
	return !s.twice[file] && in(s.in.Since) && in(s.in.Changes)
}

// changedByIt reports whether the change is among what made one of some files
// another: while the landings are judged themselves (sinceBase), all of it is.
func (s *selection) changedByIt(files []string) bool {
	return len(files) > 0 && (s.sinceBase || slices.ContainsFunc(s.in.Changes, func(c Change) bool { return slices.Contains(files, c.Path) }))
}
