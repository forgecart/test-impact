// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"fmt"
	"go/ast"
	"maps"
	"path"
	"slices"
	"strings"
)

// The tests that never meet what a variant changes.
//
// A variant's pass (Config.Variants) runs every test that its plan picks once
// more. A test that comes to nothing the variant changes does in it what it did
// in the plain pass: the same code, the same values. Which test does, no record
// says by itself, so the config names the functions by which one meets the
// variant (Variant.MetBy), and a plan of the variant made from the change's base
// (Input.MetBy) leaves a picked test out where all of this holds:
//
//   - its record says what it does: the map holds it, it passed and did not skip
//     itself, and the record is whole. It may be older than the code it runs: each
//     file that landed since the map's commit and makes it so (selection.wholly) is
//     asked as a file of the change is (below), one that decides how every test
//     runs too, as the kit itself often does;
//   - nothing that it or its package's holder ever executed is one of the
//     functions or names one, in any version the plan knows: by a call, as a value,
//     by a variable, a constant or a type whose declaration names one, and, of a
//     method, by its name after a dot. The code of test files is in no record: what
//     a test comes to of it by name is read (testRefs), and TestMain, an init
//     function or an initialiser that acts counts for every test of the package;
//   - each file that any of its reasons comes from (selection.origins), changed or
//     landed, is no test file and of no package that declares one of the functions,
//     or imports one that does, directly or through others, in any version: that of
//     the map's commit, of the change's base or of the tree under test. A reason
//     that comes from no one file counts as one that is. And its binary links no
//     function that changed and names one: the change, or a landing, may have led it
//     there;
//   - both passes build it the same code (Config.everyPass): its test file, each
//     file it executed a function of, and what these name of the constants,
//     variables and types that a file of one pass alone declares.
//
// A test that a rule picked to stand for others (Seed's stand-in, the cheapest test
// of a binary) stays, for those others may meet the variant. So does one where any
// of this cannot be told. What this misses: a test that a change elsewhere has come
// to one of the functions for the first time, over a function that it did not
// execute before and that did not change itself. No record and no name tells of it,
// and the recording after the merge, which runs both passes whole, finds it.
//
// The answer is that of the plan at the widest levels: a narrower level gives a
// test fewer reasons, and would else leave out here what the widest plan runs
// (judgeLevels). So a test left out by this is none that a level left out
// (PlanLevels.Dropped).

// MetByLeft is what the functions of a variant's metBy left out of a plan of its
// pass (Plan.MetBy).
type MetByLeft struct {
	// Functions and Why are the variant's (Variant.MetBy, Variant.Why).
	Functions []string `json:"functions"`
	Why       string   `json:"why"`
	// LeftOut is how many tests the change reaches and the plan leaves out for
	// they meet none of the functions, Millis their time as recorded, and Tests
	// their names, each "<package> <name>". Sorted.
	LeftOut int      `json:"leftOut"`
	Millis  int64    `json:"millis"`
	Tests   []string `json:"tests,omitempty"`
}

// Holds reports whether the test, "<package> <name>", is one of those left out;
// false for a nil left.
func (l *MetByLeft) Holds(id string) bool { return l != nil && slices.Contains(l.Tests, id) }

// moduleOrigin is the origin of a pick for a module whose version moved
// (selection.origins): a file of no package.
const moduleOrigin = "go.mod"

// metByNames is the origin (batch.origin) of the names that lead to a function of
// metBy, and not only to what one pass alone declares (ofOnePass).
const metByNames = "metBy"

// noteOrigin notes the file a pick of the test at place at comes from.
func (s *selection) noteOrigin(at int) {
	if s.origins == nil {
		return
	}
	if s.origins[at] == nil {
		s.origins[at] = map[string]bool{}
	}
	s.origins[at][s.origin] = true
}

// standsForOthers notes that a rule may pick the test at place at for others too.
func (s *selection) standsForOthers(at int) {
	if s.origins != nil && at >= 0 {
		s.standsFor[at] = true
	}
}

// leaveUnmet returns the picked tests, by their places, that the plan leaves out
// for they meet nothing the variant changes, and says so in the plan (Plan.MetBy);
// nil where the plan asks for none. Where the functions cannot be asked of the map,
// a note says why.
func (s *selection) leaveUnmet(plan *Plan) map[int]bool {
	if s.origins == nil {
		return nil
	}
	v, _ := s.in.Config.Variant(s.in.Config.variant)
	if why := s.unasked(v); why != "" {
		plan.Notes = append(plan.Notes, "metBy of the variant "+v.Name+" is not used in this plan, which leaves no test out by it: "+why)
		return nil
	}
	left, out := &MetByLeft{Functions: v.MetBy, Why: v.Why}, map[int]bool{}
	leaves := newMeeting(s, v).leaves
	if s.in.unmet != nil {
		// The plan at the widest levels has the answer.
		leaves = func(at int) bool { return s.in.unmet[s.in.Map.Tests[at].ID()] && !s.standsFor[at] }
	}
	for _, at := range slices.Sorted(maps.Keys(s.picks)) {
		if !leaves(at) {
			continue
		}
		t := s.in.Map.Tests[at]
		out[at] = true
		left.LeftOut++
		left.Millis += t.Millis
		left.Tests = append(left.Tests, t.ID())
	}
	slices.Sort(left.Tests)
	plan.MetBy = left
	return out
}

// unasked says why no test can be left out by the functions of metBy: the tree
// under test does not declare one under that name, or the map does not list one
// though a test binary links its package. A function that was renamed would else
// leave out every test. The map lists every function of a package that a test
// binary links, executed or not (Map.Funcs): one that it lists for no test is one
// that none came to. So is one of a package that no test binary links: a change
// that brings the package there is found by its import (leadsThere).
func (s *selection) unasked(v Variant) string {
	for _, key := range v.MetBy {
		file, fn := splitKey(key)
		if !slices.Contains(ParseFuncs(s.in.Source.New(file)).Names(), fn) {
			return "the tree under test declares no " + key
		}
		if _, listed := s.ix.place[key]; !listed && len(s.ix.linkers[path.Dir(file)]) > 0 {
			return "the map does not list " + key + ", though a test binary links its package: it was renamed or came after the map's commit"
		}
	}
	return ""
}

// meeting answers for one plan which tests meet what a variant changes.
type meeting struct {
	s *selection
	// dirs are the packages that declare the functions of metBy.
	dirs map[string]bool
	// near are the packages that import one of dirs or one with a Go file that
	// differs, directly or through others, by the map's list, which holds the
	// imports of test files too: of any other that the map knows, nothing has to be
	// read to say that it leads to none of dirs.
	near map[string]bool
	// changed are the Go files that differ between the map's commit and the tree
	// under test.
	changed map[string]bool
	// names are the declarations whose name leads to the variant, by the package
	// that declares them: the functions of metBy, what one pass alone declares, and
	// each declaration that names one of these.
	names []batch
	// meets are the functions, by key, that are one of these or name one, and led
	// the packages of those that name one and changed.
	meets, led map[string]bool
	// Answers already given: of a changed file and of a package, whether it is of
	// or leads to a package of dirs, of a file whether both passes build it alike,
	// and of a package's test files which tests meet the variant.
	origins, alike map[string]bool
	imports        map[string]packageImports
	tests          map[string]*meetingTests
}

// packageImports are the directories of the packages of the workspace that the
// files of a package import, test files left out, in any version; unknown is set
// where one does not say.
type packageImports struct {
	dirs    map[string]bool
	unknown bool
}

// meetingTests says which tests of a package come by the code of its test files to
// what the variant changes: every one (all), or those named. known are the
// functions that may be tests.
type meetingTests struct {
	all          bool
	named, known map[string]bool
}

func newMeeting(s *selection, v Variant) *meeting {
	m := &meeting{
		s: s, dirs: map[string]bool{}, changed: map[string]bool{}, meets: nameSet(v.MetBy...), led: map[string]bool{},
		origins: map[string]bool{}, alike: map[string]bool{}, imports: map[string]packageImports{}, tests: map[string]*meetingTests{},
	}
	if s.in.unmet != nil {
		return m
	}
	for _, c := range slices.Concat(s.in.Changes, s.in.Since) {
		if strings.HasSuffix(c.Path, ".go") {
			m.changed[c.Path] = true
		}
	}
	roots := map[string]bool{}
	for file := range m.changed {
		roots[path.Dir(file)] = true
	}
	var first []batch
	for _, key := range v.MetBy {
		file, fn := splitKey(key)
		dir := path.Dir(file)
		m.dirs[dir], roots[dir] = true, true
		b := batch{dir: dir, pkg: m.clause(dir), names: map[string]bool{}, members: map[string]bool{}, origin: metByNames}
		if _, method, ok := strings.Cut(fn, "."); ok {
			b.members[method] = true
		} else {
			b.names[fn] = true
		}
		first = append(first, b)
	}
	m.near = map[string]bool{}
	for dir := range roots {
		for _, in := range s.ix.closure(dir, func(d string) []string { return s.ix.importers[d] }) {
			m.near[in] = true
		}
	}
	m.follow(append(first, m.ofOnePass()...))
	return m
}

// clause is the name in the package clause of the package in dir.
func (m *meeting) clause(dir string) string {
	for _, old := range []bool{false, true} {
		if name := m.s.clauseOf(dir, old); name != "" {
			return name
		}
	}
	return path.Base(dir)
}

// versions returns the texts of a file that a plan knows, each once: the tree
// under test's and, of a file that differs, those of the change's base and of the
// map's commit.
func (m *meeting) versions(file string) [][]byte {
	var out [][]byte
	add := func(src []byte) {
		if src != nil && !slices.ContainsFunc(out, func(had []byte) bool { return bytes.Equal(had, src) }) {
			out = append(out, src)
		}
	}
	add(m.s.in.Source.New(file))
	if m.changed[file] {
		add(m.s.atBase(file))
		add(m.s.in.Source.Old(file))
	}
	return out
}

// files returns the Go files of the package in dir, test files left out, of which
// a plan knows a version (versions): those of the tree under test, those that went,
// and one that a landing brought and the change took away.
func (m *meeting) files(dir string) []string {
	files := m.s.filesAtMap(dir, false)
	for file := range m.changed {
		if path.Dir(file) == dir && !strings.HasSuffix(file, "_test.go") {
			files = append(files, file)
		}
	}
	slices.Sort(files)
	return slices.Compact(files)
}

// packages are the packages that the module's tests build with, by the map, and
// those with a Go file that differs.
func (m *meeting) packages() []string {
	dirs := mapKeys(m.s.in.Map.Packages)
	for file := range m.changed {
		dirs[path.Dir(file)] = true
	}
	return sortedKeys(dirs)
}

// ofOnePass returns the constants, variables and types that a file declares which
// not every pass builds: what names one is another code in the other pass. A
// function of such a file is in the record of who executed it.
func (m *meeting) ofOnePass() []batch {
	if !m.tagged() {
		return nil
	}
	var out []batch
	for _, dir := range m.packages() {
		b := batch{dir: dir, names: map[string]bool{}}
		for _, file := range m.files(dir) {
			if m.builtAlike(file) {
				continue
			}
			for _, src := range m.versions(file) {
				parsed, err := m.s.read.syntax.parse(src)
				if err != nil {
					// What it declares is not known: who executed code of the
					// package's other files may name it.
					for _, at := range m.s.ix.byDir[dir] {
						m.meets[m.s.in.Map.Funcs[at]] = true
					}
					continue
				}
				for _, decl := range parsed.Decls {
					if d, ok := decl.(*ast.GenDecl); ok {
						maps.Copy(b.names, packageNames(&ast.File{Decls: []ast.Decl{d}}))
					}
				}
			}
		}
		if len(b.names) > 0 {
			b.pkg = m.clause(dir)
			out = append(out, b)
		}
	}
	return out
}

// tagged reports whether the build of a variant differs from the plain one.
func (m *meeting) tagged() bool {
	return slices.ContainsFunc(m.s.in.Config.Variants, func(v Variant) bool { return len(v.Tags) > 0 })
}

// builtAlike reports whether every pass builds a file alike, in every version of
// it. The build line alone tells passes apart, for all of them are for one system.
func (m *meeting) builtAlike(file string) bool {
	if alike, ok := m.alike[file]; ok {
		return alike
	}
	alike := !m.tagged() || !slices.ContainsFunc(m.versions(file), func(src []byte) bool {
		return bytes.Contains(src, []byte("build")) && !m.s.in.Config.everyPass(file, src)
	})
	m.alike[file] = alike
	return alike
}

// follow finds the functions that name what first holds, and the declarations
// whose use leads there, until none is new.
func (m *meeting) follow(first []batch) {
	seen := map[string]bool{}
	for queue := first; len(queue) > 0; queue = queue[1:] {
		b := queue[0]
		maps.DeleteFunc(b.names, func(name string, _ bool) bool {
			had := seen[b.origin+" "+b.dir+" "+name]
			seen[b.origin+" "+b.dir+" "+name] = true
			return had
		})
		if len(b.names)+len(b.members) == 0 {
			continue
		}
		m.names = append(m.names, b)
		// A method is called on a value that any package may be handed, which need
		// not import the one that declares it.
		users := m.packages()
		if len(b.members) == 0 {
			users = slices.DeleteFunc(users, func(dir string) bool {
				return dir != b.dir && !slices.Contains(m.s.ix.importers[b.dir], dir) && !(m.near[dir] && m.importsOf(dir).dirs[b.dir])
			})
		}
		for _, user := range users {
			next := batch{dir: user, names: map[string]bool{}, origin: b.origin}
			for _, file := range m.files(user) {
				for i, src := range m.versions(file) {
					uses, ok := m.uses(b, user, src)
					if !ok {
						for _, at := range m.s.ix.byFile[file] {
							m.meets[m.s.in.Map.Funcs[at]] = true
						}
						continue
					}
					next.pkg = uses.Package
					for _, name := range uses.Decls {
						if name != "_" {
							next.names[name] = true
						}
					}
					if uses.Vars {
						uses.Funcs = append(uses.Funcs, VarsFunc)
					}
					for _, fn := range uses.Funcs {
						m.meets[FuncKey(file, fn)] = true
					}
					if i == 0 && b.origin == metByNames && len(uses.Funcs) > 0 && m.changed[file] && m.anew(file, uses.Funcs) {
						m.led[user] = true
					}
				}
			}
			if len(next.names) > 0 {
				queue = append(queue, next)
			}
		}
	}
}

// uses returns where a Go file of the package in dir names what b holds.
func (m *meeting) uses(b batch, dir string, src []byte) (Uses, bool) {
	members := b.members
	if dir != b.dir {
		members = maps.Clone(members)
		maps.DeleteFunc(members, func(name string, _ bool) bool { return !ast.IsExported(name) })
	}
	if !mentions(src, b.names, members) {
		return Uses{}, true
	}
	return findUses(src, m.s.in.Config.ImportPath(b.dir), b.pkg, dir == b.dir, b.names, members, nil, m.s.resolver(dir, false))
}

// anew reports whether one of the functions of a file of the tree under test came
// or changed since the map's commit.
func (m *meeting) anew(file string, funcs []string) bool {
	change := DiffGo(m.s.in.Source.Old(file), m.s.in.Source.New(file))
	if change.Unreadable || change.File {
		return true
	}
	if len(change.Vars) > 0 && slices.Contains(funcs, VarsFunc) {
		return true
	}
	return slices.ContainsFunc(slices.Concat(change.Funcs, change.Added), func(fn string) bool { return slices.Contains(funcs, fn) })
}

// leaves reports whether the plan leaves out the picked test at place at.
func (m *meeting) leaves(at int) bool {
	s, t := m.s, m.s.in.Map.Tests[at]
	if !t.Passed || t.Skipped || t.Plain || t.ReadsLost || t.ChildLost || len(t.Lost) > 0 || s.standsFor[at] {
		return false
	}
	if len(s.origins[at]) == 0 || m.anyLeads(s.origins[at]) || m.ran(t.Executed) || m.linksLed(at) || m.holderMet(at) || m.testCodeMeets(t) {
		return false
	}
	// Asked last, for it reads every file that landed since the map's commit:
	// those by which the record is older than the code the test runs.
	return !m.anyLeads(s.wholly().origins[at])
}

// anyLeads reports whether one of the files that reasons come from may bring a
// test to the variant.
func (m *meeting) anyLeads(origins map[string]bool) bool {
	for origin := range origins {
		if m.leadsThere(origin) {
			return true
		}
	}
	return false
}

// ran reports whether one of the functions executed, by their places, meets the
// variant, or is of a file that one pass alone builds.
func (m *meeting) ran(executed []int) bool {
	return slices.ContainsFunc(executed, func(f int) bool {
		key := m.s.in.Map.Funcs[f]
		file, _ := splitKey(key)
		return m.meets[key] || !m.builtAlike(file)
	})
}

// linksLed reports whether the binary of the test at place at links, or may link
// by now, a package of a function that changed and names one of the variant's.
func (m *meeting) linksLed(at int) bool {
	for dir := range m.led {
		if tests := m.s.ix.linkers[dir]; len(tests) == 0 || slices.Contains(tests, at) {
			return true
		}
	}
	return false
}

// holderMet reports whether the holder of the package of the test at place at met
// the variant, or may have: a test that stands on a held fixture, or used a
// database, may have a holder whose record the map does not hold.
func (m *meeting) holderMet(at int) bool {
	s, t := m.s, m.s.in.Map.Tests[at]
	for _, h := range s.in.Map.Holders {
		if h.Package == t.Package {
			return h.Version != HolderVersion || len(h.Lost) > 0 || m.ran(h.Executed)
		}
	}
	if kit := s.in.Config.Kit; kit == nil || kit.Hold == nil {
		return false
	}
	if t.DB != nil || len(t.DBs) > 0 {
		return true
	}
	return slices.ContainsFunc(s.in.Config.Shared, func(share Share) bool {
		return share.Held && slices.Contains(s.ix.testsOf(share.Package), at)
	})
}

// leadsThere reports whether what the change or a landing did to the file, the
// origin of a reason, may bring a test to the variant: one that is not known, a
// test file, and one of a package that declares a function of metBy or imports one
// that does, in any version. So one that both changed is asked once for the two.
func (m *meeting) leadsThere(file string) bool {
	if leads, ok := m.origins[file]; ok {
		return leads
	}
	leads := file == "" || strings.HasSuffix(file, "_test.go") || slices.ContainsFunc(m.packagesOf(file), m.reaches)
	m.origins[file] = leads
	return leads
}

// packagesOf returns the packages that a changed file is a part of: its own, each
// that embeds it, and those whose code is generated from it. A data file that lies below
// a package that declares a function of metBy counts as that package's.
func (m *meeting) packagesOf(file string) []string {
	if moduleFile(file) {
		return nil
	}
	s := m.s
	var dirs []string
	if own := path.Dir(file); strings.HasSuffix(file, ".go") || len(m.files(own)) > 0 {
		dirs = append(dirs, own)
	}
	for dir := range m.dirs {
		if !strings.HasSuffix(file, ".go") && strings.HasPrefix(file, dir+"/") {
			dirs = append(dirs, dir)
		}
	}
	dirs = append(dirs, s.ix.embeds(file)...)
	for in := path.Dir(file); in != "." && in != "/"; in = path.Dir(in) {
		dirs = append(dirs, s.ix.embedders[in]...)
	}
	return append(dirs, s.generatedInto(file)...)
}

// reaches reports whether the package in dir declares a function of metBy, or
// imports one that does, directly or through others, in any version of its files.
func (m *meeting) reaches(dir string) bool {
	seen := map[string]bool{dir: true}
	for queue := []string{dir}; len(queue) > 0; queue = queue[1:] {
		if m.dirs[queue[0]] {
			return true
		}
		if _, known := m.s.in.Map.Packages[queue[0]]; known && !m.near[queue[0]] {
			continue
		}
		imports := m.importsOf(queue[0])
		if imports.unknown {
			return true
		}
		for inner := range imports.dirs {
			if !seen[inner] {
				seen[inner] = true
				queue = append(queue, inner)
			}
		}
	}
	return false
}

// importsOf reads what the files of the package in dir import. The map's list
// (Package.Imports) holds the imports of its test files too, which are in no other
// binary: it answers for a package that the tree does not hold alone.
func (m *meeting) importsOf(dir string) packageImports {
	if read, ok := m.imports[dir]; ok {
		return read
	}
	read := packageImports{dirs: map[string]bool{}}
	files := m.files(dir)
	if len(files) == 0 {
		pkg, ok := m.s.in.Map.Packages[dir]
		read.unknown = !ok
		maps.Copy(read.dirs, nameSet(pkg.Imports...))
	}
	for _, file := range files {
		for _, src := range m.versions(file) {
			specs, ok := importSpecs(src)
			read.unknown = read.unknown || !ok
			for _, spec := range specs {
				if inner, ok := m.s.in.Config.PackageDir(spec.path); ok {
					read.dirs[inner] = true
				}
			}
		}
	}
	m.imports[dir] = read
	return read
}

// testCodeMeets reports whether a test comes by the code of its package's test
// files to what the variant changes, or stands in a file of one pass alone.
func (m *meeting) testCodeMeets(t Test) bool {
	read, ok := m.tests[t.Package]
	if !ok {
		read = m.readTests(t.Package)
		m.tests[t.Package] = read
	}
	return read.all || read.named[t.Name] || !read.known[t.Name]
}

// readTests reads the test files of the package in dir (meetingTests).
func (m *meeting) readTests(dir string) *meetingTests {
	refs, every := m.s.testRefsOf(dir), &meetingTests{all: true}
	if refs.why != "" {
		return every
	}
	reach := testReach{next: map[int]int{}, changed: map[int]changedDecl{}}
	var queue []int
	mark := func(file string, of func(key string) bool) {
		for at, d := range refs.decls {
			if _, had := reach.next[at]; !had && d.file == file && of(d.key) {
				reach.next[at], reach.changed[at] = -1, changedDecl{key: d.key, pkg: d.pkg}
				queue = append(queue, at)
			}
		}
	}
	for _, file := range m.s.in.Source.TestFiles(dir) {
		src := m.s.in.Source.New(file)
		if !m.s.in.Config.everyPass(file, src) {
			// Another file of the package may declare the same in the other pass.
			mark(file, func(string) bool { return true })
			continue
		}
		for _, b := range m.names {
			uses, ok := m.uses(b, dir, src)
			if !ok {
				return every
			}
			names := slices.Concat(uses.Funcs, uses.Decls)
			mark(file, func(key string) bool { return slices.Contains(names, key) })
		}
	}
	reach = refs.follow(reach, queue)
	if refs.lent(reach) != "" {
		return every
	}
	out := &meetingTests{named: map[string]bool{}, known: map[string]bool{}}
	for at, d := range refs.decls {
		_, meets := reach.next[at]
		if acts, _ := d.atStart(); acts && meets {
			return every
		}
		if d.test {
			out.known[d.key] = true
			out.named[d.key] = out.named[d.key] || meets
		}
	}
	return out
}

// generatedInto returns the packages of the code that is generated from a file,
// a proto file or one of the typed queries.
func (s *selection) generatedInto(file string) (dirs []string) {
	if s.in.Config.ProtoSource(file) {
		for _, src := range append(s.former(file), s.in.Source.New(file)) {
			if dir, _, ok := goPackage(src, s.in.Config); ok {
				dirs = append(dirs, dir)
			}
		}
		return dirs
	}
	sqlc := s.in.Config.Generated.Sqlc
	if sqlc == nil {
		return nil
	}
	if gen, ok := s.in.Config.sqlcConfig(file); ok {
		dirs = append(dirs, gen)
	}
	if s.in.Config.queryFile(file) {
		dirs = append(dirs, path.Dir(path.Dir(file))+"/"+sqlc.Gen)
	}
	if len(sqlc.ConfigFiles) > 0 {
		for config, entries := range s.typed().entries {
			for _, e := range entries {
				if config == file || sqlcReads(e.queries, file) || sqlcReads(e.schema, file) {
					dirs = append(dirs, e.outs...)
				}
			}
		}
	}
	return dirs
}

// printMetBy says how many tests metBy left out of the plan.
func (p Plan) printMetBy(line func(format string, args ...any)) {
	if p.MetBy == nil {
		return
	}
	line("testimpact: %s: metBy of the variant %s: %d tests that the change reaches are left out of this pass (%.0f s as recorded), for they come to none of %s: %s",
		p.Module, p.Variant, p.MetBy.LeftOut, float64(p.MetBy.Millis)/1000, strings.Join(p.MetBy.Functions, ", "), p.MetBy.Why)
}

// Said words for a failed test that metBy left it out of the pass of the variant.
func (l *MetByLeft) Said(variant string) string {
	return fmt.Sprintf("metBy of the variant %s left it out of that pass, as a test that comes to none of %s", variant, strings.Join(l.Functions, ", "))
}

// leftOf reports whether a failure is of a test left out, or of a package that
// failed as a whole and has one.
func (l *MetByLeft) leftOf(f Failure) bool {
	if l == nil || f.Name != "" {
		return l.Holds(f.String())
	}
	return slices.ContainsFunc(l.Tests, func(id string) bool { return strings.HasPrefix(id, f.Package+" ") })
}
