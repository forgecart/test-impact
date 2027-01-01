// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// The readers of an embedded file. A changed file that a package embeds
// reaches every test that executed the package (the //go:embed rule), and
// that is often far too many: the package that embeds a directory of data
// holds other code too, which most tests execute, while one function reads
// the files. Where the package's own source shows every function that can
// read the variable the files are embedded into, a changed file reaches only
// the tests that executed one of them.
//
// What can read it: the functions whose bodies name the variable, or a
// package-level variable that holds it (its initialiser names the
// variable, or another such, and calls nothing: a slice or a map of it,
// its address, a function literal that reads it). A function that the
// variable is handed to, or that a reader calls, needs no name of its own:
// it can only be handed the files by a reader, in the process of the test
// that executed the reader, which the recording saw execute it. A function
// literal of a package-level variable is the file's VarsFunc.
//
// A file that only //go:embed directives of the package's test files take
// reaches the package's own tests alone (testEmbedsOf): the go command builds
// a test file into the test binary of its own directory and into no other,
// the package's test files (package p) and those of its external test package
// (package p_test) into the same one, which no other package imports. A test
// of another package never links the variable, whichever functions of the
// package it executed. Of the package's own tests it reaches those that name
// the variable, directly or through other declarations of the test files
// (testEmbedReaders): only code that names it hands on what it holds. Where a
// directive of the package's other Go files takes the file as well, it
// reaches these tests, and beside them those that its own rule says.
//
// A test may open the file by its name as well: its record says so, as for any
// file. It does not say that the test looked in vain for a file that was not
// there, so a new file reaches every test of the package. Nor does a record that
// is older than the code its test runs say what the test opens now, so every
// other file reaches the tests of the package that have one (stale). Neither
// holds for a Go file outside testdata: that is code, and judged as such.
//
// Names and recordings do not show every way to a file that a test file embeds,
// and a test that breaks in one of these is left out:
//
//   - it starts its own binary without the flag that picks tests (startFlag),
//     so that the child process runs every test;
//   - it starts another test through a function of another package, which holds
//     the flag, or by a flag that the package's code puts together or reads from
//     a file, and does not name that test in full;
//   - it runs code of another package that uses an exported declaration of the
//     test files, and so builds within this test binary alone;
//   - it runs code of another package whose //go:linkname directive names the
//     variable, or a declaration that reads it;
//   - it only asks after the file with os.Stat, which opens nothing, and the
//     file went or has another size;
//   - it opens a Go file outside testdata by its name, and did not when it was
//     recorded, for the file was not there or a landing changed the test since.
//
// Every test that executed the package is picked, as before, where that
// cannot be shown (embedReaders): for a file added or removed (a pattern
// that names a file it no longer finds fails the build of every binary that
// links the package), but for one added that the config lists as keyed
// (keyed.go): of that too a test sees no more than a reader does; where no
// //go:embed variable of the package's source takes the file, or a test file's
// does as well as one of the package's own (test code is no function of the
// map); where a Go file of the package
// does not parse, or a landing changed one in more than its comments since
// the map's commit, whose functions the map holds (sameFunctions), or the
// change edited one in more than its functions, declarations and imports, or
// one that is generated code or imports "C" (codeEdit); where the map
// holds no function of the package, is an imported one (its tests ran
// against one program, which may have read the files for another test), or
// the config lists a Go file of the package as Shared (one test process
// builds from it for the others); and where the variable, or a variable
// that holds it, is exported or blank, is read by an init function or by an
// initialiser that calls (each runs when every process that links the
// package starts), is handed to reflect or unsafe, is named by a
// //go:linkname directive, or is named by a test file of the package.
//
// Where the change alone edits Go files of the package, brings some or takes
// some away, the readers are looked for in the package as the map's commit has
// it too (embedVar.past). A test runs as it did when it was recorded until it
// comes to code that changed, whose own rule picks it, or until it reads the
// file: by a function of that version, which its record holds. A reader that
// the change brought it comes to only through code that changed.
//
// A changed function among the readers that a test executes only sometimes
// (Map.Sometimes) reaches every test that executed the package, as the
// rule sometimes does at its widest; a test that lost a function of the
// package (Test.Lost) is picked, since which function it executes there now
// is not known. Where that was one a test executes only sometimes
// (Test.LostSometimes), it is so at the widest of that rule alone (pickLost).

// embedSource is what the source of one package says of its //go:embed
// variables (embedReaders reads it once per package).
type embedSource struct {
	// problem says why no variable of the package can be followed; ""
	// where they can.
	problem string
	// vars are the package's //go:embed variables; testEmbeds the
	// //go:embed directives of its test files.
	vars       []embedVar
	testEmbeds []*testEmbed
	// past are the variables as the map's commit had them, with those of
	// their readers that vars does not name, where the change alone edited Go
	// files of the package; pastProblem is their problem.
	past        []embedVar
	pastProblem string
	// goPatterns are the patterns of every //go:embed directive of the
	// package's Go files that are no test files, a variable before it or
	// not.
	goPatterns []string
	// before are the patterns that the changed ones of these files held at
	// the map's commit, and unread is set where one of them did not parse
	// there. Both are read for the first changed file that asks (tookBefore),
	// which sets asked.
	before        []string
	asked, unread bool
	// files are the package's Go files that are no test files, and tests
	// those that are. Where one of them does not parse, no directive is
	// known.
	files, tests []parsedFile
	// testProblem says why the tests that can read a variable of the test
	// files cannot be told, whichever it is, "" where they can, and outside
	// are the names of declarations of those files that the other Go files
	// use (namedOutside). Both are read with the first changed file that a
	// directive of a test file takes; outside is nil until then.
	testProblem string
	outside     map[string]string
}

// testEmbed is a //go:embed directive of a test file of a package; pkg is the
// name in the file's package clause, and name is "" where no single variable
// follows the directive.
type testEmbed struct {
	file, pkg, name string
	patterns        []string
	// readers are the tests that can read the variable, and problem says why
	// they cannot be told (testEmbedReaders). Both are read with the first
	// changed file that the directive takes, which sets followed.
	followed bool
	readers  []testReader
	problem  string
}

// testReader is a test that can read the variable of a //go:embed directive of
// a test file, and the way it comes to it: "references h, which references the
// //go:embed variable v of <file>".
type testReader struct{ test, way string }

// embedVar is one //go:embed variable of a package.
type embedVar struct {
	name     string
	patterns []string
	// readers are the keys of the functions that can read it, sorted;
	// problem says why they cannot be told.
	readers []string
	problem string
	// past is set for a variable as the map's commit had it.
	past bool
}

// parsedFile is a Go file of a package, parsed with its comments, and the
// names it gives the packages reflect and unsafe. src is nil where the file
// cannot be read, and file where it does not parse.
type parsedFile struct {
	path string
	src  []byte
	file *ast.File
	// unsafeNames are the names of reflect and unsafe in the file; dot is
	// set where the file imports either with a dot.
	unsafeNames map[string]bool
	dot         bool
}

// pickEmbedded picks, for a changed file the package in dir embeds, the
// tests that may have read it: those that executed a function that can
// read the //go:embed variable that takes the file, or, where that cannot
// be shown (embedSource), those that executed the package (wide, the
// rule's reason as it always was).
func (s *selection) pickEmbedded(dir string, c Change, wide string) bool {
	embeds, alone := s.testEmbedsOf(dir, c)
	reached := len(embeds) > 0 && s.pickTestEmbedded(dir, c, embeds)
	if alone {
		return reached
	}
	vars, why := s.embedReaders(dir, c)
	if why != "" || len(vars) == 0 {
		if why != "" {
			wide += " (every function of the package stands for it: " + why + ")"
		}
		return s.pickFuncs(s.ix.packageFuncs(dir), func(string) string { return wide }) || reached
	}
	listed := s.keyedOf(dir, c)
	for _, v := range vars {
		takes := "which can read " + v.name + " of " + dir + ", whose //go:embed patterns take " + c.Path + ", which changed"
		if v.past {
			takes = "which could read " + v.name + " of " + dir + " at the map's commit, where its //go:embed patterns took " + c.Path + ", which changed"
		}
		for _, key := range v.readers {
			at, ok := s.ix.place[key]
			if !ok {
				continue
			}
			keyed, reads := listed, takes
			if why := s.unfollowed(dir, key, keyed); why != "" {
				keyed, reads = nil, takes+" (its keys cannot be followed: "+why+")"
			}
			reached = s.pickReaders(keyed, []int{at}, "executed "+show(key)+", "+reads) || reached
			if !s.ix.sometimes[at] {
				continue
			}
			spread := func() bool {
				return s.pickReaders(keyed, s.ix.byDir[dir], "executed the package "+dir+", and "+show(key)+", "+reads+", is one a test executes in one run and not in another")
			}
			if s.narrowed(RuleSometimes, levelFunction) {
				s.withhold(spread)
			} else {
				reached = spread() || reached
			}
		}
		for _, at := range s.ix.lost[dir] {
			picked := s.pickLost(dir, at, "executed a function of "+dir+" the tree no longer has under that name, which may read "+v.name+", whose //go:embed patterns take "+c.Path+", which changed")
			if !picked && listed != nil && (listed.moved || listed.landed) {
				// As for a reader that a test executes only sometimes (pickReaders).
				listed.left[at] = true
			}
			reached = picked || reached
		}
	}
	return reached
}

// pickReaders picks the tests that executed one of the functions, with
// the reason why; of a keyed file whose keys can be followed (keyedOf),
// only those its changed keys reach, the reason followed by theirs. At the
// level sometimes=function it leaves out those that a function reaches for
// being one a test executes only sometimes (keyReach.spread). Such a level trusts
// the record for what the test executes, and one older than its code does not say
// that: where a key came or went, or a landing changed the file too, each test
// that is not picked is noted (keyReach.left), whichever way a changed key may
// reach it.
func (s *selection) pickReaders(keyed *keyReach, funcs []int, why string) bool {
	if keyed == nil {
		return s.pickFuncs(funcs, func(string) string { return why })
	}
	picked := false
	leave := func(at int) {
		if keyed.moved || keyed.landed {
			keyed.left[at] = true
		}
	}
	for _, f := range funcs {
		for _, at := range s.ix.byFunc[f] {
			if more, ok := keyed.tests[at]; ok {
				if s.withholding {
					leave(at)
				}
				picked = s.pick(at, why+", and "+more) || picked
				continue
			}
			more, ok := keyed.spread[at]
			if !ok {
				leave(at)
				continue
			}
			spread := func() bool { return s.pick(at, why+", and "+more) }
			if s.withholding || s.narrowed(RuleSometimes, levelFunction) {
				leave(at)
				s.withhold(spread)
			} else {
				picked = spread() || picked
			}
		}
	}
	return picked
}

// testEmbedsOf returns the //go:embed directives of the test files of the
// package in dir that take the changed file. alone says that they alone do:
// no directive of the package's other Go files takes it, as the tree under
// test has them and as the map's commit had the ones that changed (a variable
// of the package that took the file before the change may hold it in the
// binaries the map recorded). None for an imported map, whose tests ran
// against a program whose making Go's rules do not tell, nor where a Go file
// of the package does not parse: the rule then stands as it always was.
func (s *selection) testEmbedsOf(dir string, c Change) (embeds []*testEmbed, alone bool) {
	if s.in.Map.Imported {
		return nil, false
	}
	src := s.embedSourceOf(dir)
	rel := strings.TrimPrefix(c.Path, dir+"/")
	takes := func(p string) bool { return patternTakes(p, rel) }
	for _, e := range src.testEmbeds {
		if slices.ContainsFunc(e.patterns, takes) {
			embeds = append(embeds, e)
		}
	}
	return embeds, len(embeds) > 0 && !slices.ContainsFunc(src.goPatterns, takes) && !s.tookBefore(dir, src, takes)
}

// tookBefore reports whether a changed Go file of the package in dir, no test
// file, had a //go:embed directive at the map's commit that takes a file, as
// takes says of its patterns, or may have had one, for it did not parse there.
// These files are read once for all changed files and all selections of a plan.
func (s *selection) tookBefore(dir string, src *embedSource, takes func(pattern string) bool) bool {
	if !src.asked {
		src.asked = true
		for _, c := range s.in.Changes {
			if path.Dir(c.Path) != dir || !strings.HasSuffix(c.Path, ".go") || strings.HasSuffix(c.Path, "_test.go") || c.Status == 'A' {
				continue
			}
			f, ok := parseForEmbeds(c.Path, s.in.Source.Old(c.Path))
			if !ok {
				src.unread = true
				break
			}
			for _, d := range embedDirectives(f.file) {
				src.before = append(src.before, d.patterns...)
			}
		}
	}
	return src.unread || slices.ContainsFunc(src.before, takes)
}

// pickTestEmbedded picks, for a changed file that the directives embeds of
// the package's test files take, the tests that read one of their variables,
// or every test of the package where those cannot be told or the file is new.
// What a file that no test reads can break is the build of the test binary,
// where it came, went or is no regular file any more: any test shows that, so
// the cheapest runs.
func (s *selection) pickTestEmbedded(dir string, c Change, embeds []*testEmbed) bool {
	links := func(e *testEmbed) string {
		of := "the //go:embed directive of " + e.file
		if e.name != "" {
			of = e.name + " of " + e.file
		}
		return "a test of " + dir + ", whose test binary alone links " + of + ", whose patterns take " + c.Path + ", which changed"
	}
	// A Go file outside testdata is code, and judged as such.
	data := !strings.HasSuffix(c.Path, ".go") || inTestdata(c.Path)
	if data && c.Status == 'A' {
		// A test may have looked for the file in vain, as a fuzz target does for
		// its first corpus file, or a test for a file it can do without. No
		// recording shows that, and the next map would not know the file either:
		// it takes the record of a test that a plan leaves out from the map before.
		return s.pickPackage(dir, links(embeds[0])+" (every test of the package stands for it: the file is new, and a test may have looked for it when it was recorded)")
	}
	for _, e := range embeds {
		if !e.followed {
			e.followed = true
			e.readers, e.problem = s.testEmbedReaders(dir, e)
		}
		if e.problem != "" {
			return s.pickPackage(dir, links(e)+" (every test of the package stands for it: "+e.problem+")")
		}
	}
	if data && s.testData[dir] == "" {
		s.testData[dir] = c.Path
	}
	reached := false
	for _, e := range embeds {
		for _, r := range e.readers {
			reached = s.pickTest(dir, r.test, r.way+", whose patterns take "+c.Path+", which changed") || reached
		}
	}
	if reached {
		return true
	}
	var tests []int
	for at, t := range s.in.Map.Tests {
		if t.Package == dir {
			tests = append(tests, at)
		}
	}
	if at := s.cheapest(tests); at >= 0 {
		return s.pick(at, links(embeds[0])+": no test reads it, but it may break the build of the binary, in every test of it alike: the cheapest test of its binary")
	}
	// Tests the map does not hold are picked already (extra).
	return len(s.in.Tests[dir]) > 0
}

// testEmbedReaders returns the tests that can read the variable of the
// directive e of a test file of the package in dir, by a search by name that
// errs wide (testRefs.reach). A test sees what the variable holds only where
// it names the variable, or a declaration of the test files that does or leads
// to one: a recording runs each test in a process of its own, where no other
// test can have handed it on.
//
// why says that the tests that can read the variable cannot be told so, and
// every test of the package stands for them:
//
//   - the package's files cannot be read by name (testRefs.why), or a test
//     file is generated code, or its package is (Config.Generated): the
//     generator may write it anew before the tests are built;
//   - the directive stands before no variable of its own, or before a blank
//     one;
//   - the variable is exported, and another package that the test binary
//     links may read it;
//   - a Go file of the package, a test file or not, holds the flag by which a
//     test may start another one in a child process (startFlag): the pattern
//     that picks the other need not name it in full;
//   - a Go file of the package that is no test file names the variable or a
//     declaration that reads it (namedOutside), so that any test may run it;
//   - what reads the variable runs as every test's process starts (TestMain,
//     an init function, an initialiser that calls, receives or may fail), or
//     is a method of a type that the test files do not define alone
//     (testRefs.own): the package's other code may call it through an
//     interface.
func (s *selection) testEmbedReaders(dir string, e *testEmbed) (readers []testReader, why string) {
	src, refs := s.testSourceOf(dir)
	switch file := src.outside[e.pkg+"."+e.name]; {
	case src.testProblem != "":
		return nil, src.testProblem
	case e.name == "" || e.name == "_":
		return nil, "no variable of its own follows the directive"
	case ast.IsExported(e.name):
		return nil, e.name + " is exported, and another package of the test binary may read it"
	case file != "":
		return nil, file + ", which is no test file, names " + e.name
	}
	reach := refs.reach([]changedDecl{{key: "the //go:embed variable " + e.name, triggers: []string{e.name}}})
	return s.testReaders(dir, reach, "reads the variable", " of "+e.file)
}

// testSourceOf reads the package in dir, and what keeps its test files from
// saying by name which of its tests come to something (testProblem, outside).
func (s *selection) testSourceOf(dir string) (*embedSource, *testRefs) {
	src, refs := s.embedSourceOf(dir), s.testRefsOf(dir)
	if src.outside == nil {
		src.testProblem = s.testEmbedProblem(dir, src, refs)
		src.outside = s.namedOutside(dir, src.files, refs)
	}
	return src, refs
}

// testReaders returns the tests of the package in dir among the declarations
// that reach holds, each with its way, which end ends. why says why every test
// of the package stands for them (testEmbedReaders), for a declaration that
// does what does says.
func (s *selection) testReaders(dir string, reach testReach, does, end string) (readers []testReader, why string) {
	src, refs := s.testSourceOf(dir)
	for _, at := range slices.Sorted(maps.Keys(reach.next)) {
		d := refs.decls[at]
		// Code reaches a method by the name of its type.
		name, _, method := strings.Cut(d.key, ".")
		reads := d.key + " of " + d.file + " " + does
		switch file := src.outside[d.pkg+"."+name]; {
		case d.start || d.fails:
			return nil, reads + ", and runs as every test's process starts"
		case method && !refs.own[d.pkg+"."+name]:
			return nil, reads + ", and" + refs.lentMethod(d.pkg, name)
		case file != "":
			return nil, file + ", which is no test file, names " + name + ", and " + reads
		}
		if s.head[dir+" "+d.key] {
			readers = append(readers, testReader{d.key, refs.way(reach, at) + end})
		}
	}
	return readers, ""
}

// testEmbedProblem is what testEmbedReaders asks of the package in dir as a
// whole.
func (s *selection) testEmbedProblem(dir string, src *embedSource, refs *testRefs) string {
	if refs.why != "" {
		return refs.why
	}
	if s.in.Config.GeneratedDir(dir) {
		return "the config lists " + dir + " as generated code"
	}
	for _, f := range src.tests {
		if ast.IsGenerated(f.file) {
			return f.path + " is generated code"
		}
	}
	for _, f := range slices.Concat(src.files, src.tests) {
		if f.holdsStartFlag() {
			return f.path + " holds the flag " + startFlag + ", by which a test may start another"
		}
	}
	return ""
}

// holdsStartFlag reports whether the code of a file holds the flag by which a
// test may start another one, in a child process: in a string, for a comment
// starts no test, and test.run may be a field.
func (f parsedFile) holdsStartFlag() bool {
	holds := false
	ast.Inspect(f.file, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		holds = holds || ok && strings.Contains(lit.Value, startFlag)
		return !holds
	})
	return holds
}

// namedOutside returns the names that files, the Go files of the package in dir
// that are no test files, use of those that its test files declare, by
// "<package name>.<name>", each with a file that uses it. A package
// with such a file does not build without its tests, unless a test file gives
// a function of its own a predeclared name. The parser finds the names that a
// file uses and does not declare (ast.File.Unresolved), but leaves out the keys
// of composite literals, which may be fields: one is a name here, unless its
// literal is of a struct type for certain (literalKeys).
func (s *selection) namedOutside(dir string, files []parsedFile, refs *testRefs) map[string]string {
	named := map[string]string{}
	for _, f := range files {
		add := func(name string) { named[f.file.Name.Name+"."+name] = f.path }
		for _, id := range f.file.Unresolved {
			if len(refs.byName[id.Name]) > 0 {
				add(id.Name)
			}
		}
		scope := newInitScope(f.file.Imports, s.resolver(dir, false), nilConversions{})
		// elided are the types that literals without one take from the
		// literal around them, which is met before them.
		elided := map[*ast.CompositeLit]ast.Expr{}
		ast.Inspect(f.file, func(n ast.Node) bool {
			lit, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			typ := lit.Type
			if typ == nil {
				typ = elided[lit]
			}
			_, elem := initScope{}.literalKeys(typ)
			for _, element := range lit.Elts {
				if pair, ok := element.(*ast.KeyValueExpr); ok {
					// The package's types are read only where a key has the
					// name of a declaration.
					if key, ok := pair.Key.(*ast.Ident); ok && key.Obj == nil && len(refs.byName[key.Name]) > 0 {
						if keys, _ := scope.literalKeys(typ); keys != keysFields {
							add(key.Name)
						}
					}
					element = pair.Value
				}
				if inner, ok := element.(*ast.CompositeLit); ok {
					elided[inner] = elem
				}
			}
			return true
		})
	}
	return named
}

// embedReaders returns the //go:embed variables of the package in dir that
// take the changed file, each with the functions that can read it; why
// says why every test that executed the package must run instead, "" for
// no reason. No variable and no reason: the file came and is no keyed one, or
// it went, or the package's source has no variable that takes it, and the rule
// stands as it always was.
func (s *selection) embedReaders(dir string, c Change) ([]embedVar, string) {
	if c.Status != 'M' && (c.Status != 'A' || s.keyedEntry(c.Path) == nil) {
		return nil, ""
	}
	src := s.embedSourceOf(dir)
	rel := strings.TrimPrefix(c.Path, dir+"/")
	takes := func(patterns []string) bool {
		return slices.ContainsFunc(patterns, func(p string) bool { return patternTakes(p, rel) })
	}
	for _, e := range src.testEmbeds {
		if takes(e.patterns) {
			return nil, ""
		}
	}
	others := func(v embedVar) bool { return !takes(v.patterns) }
	vars := slices.DeleteFunc(slices.Clone(src.vars), others)
	if len(vars) == 0 {
		return nil, ""
	}
	if src.problem != "" {
		return nil, src.problem
	}
	if src.pastProblem != "" {
		return nil, src.pastProblem
	}
	vars = append(vars, slices.DeleteFunc(slices.Clone(src.past), others)...)
	for _, v := range vars {
		if v.problem != "" {
			return nil, v.problem
		}
	}
	return vars, ""
}

// embedSourceOf reads the package in dir once (embedSource).
func (s *selection) embedSourceOf(dir string) *embedSource {
	if src, ok := s.embedded[dir]; ok {
		return src
	}
	if s.embedded == nil {
		s.embedded = map[string]*embedSource{}
	}
	src := s.readEmbedSource(dir)
	s.embedded[dir] = src
	return src
}

func (s *selection) readEmbedSource(dir string) *embedSource {
	files, tests := s.parsedFiles(dir)
	src := &embedSource{files: files, tests: tests}
	for _, f := range slices.Concat(files, tests) {
		if f.file == nil {
			src.problem = f.path + " does not parse"
			return src
		}
	}
	for _, f := range files {
		for _, d := range embedDirectives(f.file) {
			src.goPatterns = append(src.goPatterns, d.patterns...)
		}
	}
	for _, f := range tests {
		for _, d := range embedDirectives(f.file) {
			src.testEmbeds = append(src.testEmbeds, &testEmbed{file: f.path, pkg: f.file.Name.Name, name: d.name, patterns: d.patterns})
		}
	}
	if src.vars, src.problem = embedVars(files, tests); src.problem != "" || len(src.vars) == 0 {
		return src
	}
	edited := false
	if src.problem, edited = s.embedPackageProblem(dir, files); src.problem == "" && edited {
		src.past, src.pastProblem = s.pastEmbedVars(dir, src.vars)
	}
	return src
}

// embedVars returns the //go:embed variables of files, the Go files of a
// package that are no test files, each with the functions that can read it;
// tests are its test files. problem says why none can be followed, "" where
// they can.
func embedVars(files, tests []parsedFile) (vars []embedVar, problem string) {
	for _, f := range files {
		for _, d := range embedDirectives(f.file) {
			if d.name == "" {
				return vars, "a //go:embed directive of " + f.path + " stands before no variable of its own"
			}
			vars = append(vars, embedVar{name: d.name, patterns: d.patterns})
		}
	}
	for i := range vars {
		vars[i].readers, vars[i].problem = readersOf(vars[i].name, files, tests)
	}
	return vars, ""
}

// pastEmbedVars returns the //go:embed variables of the package in dir as the
// map's commit had them (embedVars), without the readers that now, those of the
// tree under test, name too.
func (s *selection) pastEmbedVars(dir string, now []embedVar) (vars []embedVar, problem string) {
	const past = "at the map's commit "
	read := func(test bool) (files []parsedFile) {
		for _, name := range s.filesAtMap(dir, test) {
			body := s.in.Source.Old(name)
			if body == nil {
				// It came since.
				continue
			}
			f, ok := parseForEmbeds(name, body)
			if !ok && problem == "" {
				problem = past + name + " does not parse"
			}
			files = append(files, f)
		}
		return files
	}
	files, tests := read(false), read(true)
	if problem != "" {
		return nil, problem
	}
	if vars, problem = embedVars(files, tests); problem != "" {
		return nil, past + problem
	}
	for i := range vars {
		v := &vars[i]
		if v.past = true; v.problem != "" {
			v.problem = past + v.problem
		}
		v.readers = slices.DeleteFunc(v.readers, func(key string) bool {
			return slices.ContainsFunc(now, func(is embedVar) bool {
				return is.name == v.name && slices.Contains(is.readers, key)
			})
		})
	}
	return vars, ""
}

// parsedFiles returns the Go files of the package in dir as the tree under test
// has them, those that are no test files and those that are, parsed: once where
// its //go:embed directives are read too (embedSource).
func (s *selection) parsedFiles(dir string) (files, tests []parsedFile) {
	if src, ok := s.embedded[dir]; ok {
		return src.files, src.tests
	}
	for _, name := range s.in.Source.GoFiles(dir) {
		f, _ := parseForEmbeds(name, s.in.Source.New(name))
		files = append(files, f)
	}
	for _, name := range s.in.Source.TestFiles(dir) {
		f, _ := parseForEmbeds(name, s.in.Source.New(name))
		tests = append(tests, f)
	}
	return files, tests
}

// embedPackageProblem says why no variable of the package in dir can be
// followed, whatever its source says; "" for no reason. edited says that the
// change, and no landing, edited the code of the package (codeEdit): the map
// knows its functions as the map's commit has them then (pastEmbedVars).
func (s *selection) embedPackageProblem(dir string, files []parsedFile) (why string, edited bool) {
	if s.in.Map.Imported {
		return "the map is an imported one, whose tests ran against one program that may have read the files for another test", false
	}
	if len(s.ix.byDir[dir]) == 0 {
		return "the map holds no function of the package", false
	}
	for at, c := range slices.Concat(s.in.Changes, s.in.Since) {
		if path.Dir(c.Path) != dir || !strings.HasSuffix(c.Path, ".go") || strings.HasSuffix(c.Path, "_test.go") || s.sameFunctions(c) {
			continue
		}
		// A test whose record is older than a function that a landing changed
		// may come to another reader now, which its record does not hold.
		if edited = at < len(s.in.Changes) && s.codeEdit(c); !edited {
			return c.Path + " changed since the map's commit, whose functions the map holds", false
		}
	}
	if s.in.Config != nil {
		for _, f := range files {
			if _, shared := s.in.Config.sharedBy(f.path); shared {
				return f.path + " is part of what one test process builds for the others (shared)", false
			}
		}
	}
	return "", edited
}

// sameFunctions reports whether a changed Go file of a package holds, for
// certain, the functions the map knows, each under the name the map knows
// it by, and the change left them alone: whether the file differs in its
// comments alone from the map's commit to the tree under test and, where a
// landing changed it too, from the change's base (commentsOnly).
//
// Why no reader can be missed: the readers are read from the tree under
// test, and the tests that executed them from the map. The two meet by name,
// so all that could part them is a function that has another name in the map,
// or a reader that came. Two versions with the same tokens in the same
// order declare the same functions with the same bodies, and embed by the
// same directives into the same variables. It does not matter which commit
// changed the comments, the change's or one that landed before it.
//
// Why the base is asked too: code that a landing changed and the change
// takes back stands as the map knows it, so no rule of functions picks a
// test for it, while a test the landing edited with it may fail now. Every
// test of the package runs for it, as for any code changed beside the file.
//
// A comment that is more than a comment is compared as code, or refuses the
// proof: a //go:embed pattern, a //go:build line, a //go:linkname, a
// //go:generate and every other //go: directive, a //line directive, and
// each comment of a file that imports "C", whose preamble is C code, or that
// go vet refuses for one. So is a file that carries the mark of
// generated code in either version ("// Code generated ... DO NOT EDIT."):
// its generator may write it anew before the tests are built, and then the
// text the repository holds says nothing of the functions the map was
// recorded with.
func (s *selection) sameFunctions(c Change) bool {
	return s.commentsOnly(c) && !generatedMark(s.in.Source.Old(c.Path)) && !generatedMark(s.in.Source.New(c.Path))
}

// codeEdit reports whether the rules of a changed Go file say for certain what
// the change did to its code: it edited functions, declarations or imports, and
// no directive, build constraint or what a name stands for (GoChange.File).
// Of generated code, for which see sameFunctions, and of a file that imports
// "C" they do not say it, nor where they see no difference in versions that
// are not the same (GoChange.Empty).
func (s *selection) codeEdit(c Change) bool {
	for _, src := range [][]byte{s.in.Source.Old(c.Path), s.in.Source.New(c.Path)} {
		if specs, _ := importSpecs(src); src != nil && (generatedMark(src) || importsPath(specs, "C")) {
			return false
		}
	}
	change, _ := s.changeOf(c, false)
	return !change.File && !change.Empty()
}

// generatedMark reports whether a Go file carries the mark of generated
// code, or cannot be asked.
func generatedMark(body []byte) bool {
	file, err := parser.ParseFile(token.NewFileSet(), "", body, parser.PackageClauseOnly|parser.ParseComments)
	return err != nil || ast.IsGenerated(file)
}

// parseForEmbeds parses a Go file with its comments, and resolves the names of
// one that is no test file (namedOutside).
func parseForEmbeds(name string, body []byte) (parsedFile, bool) {
	f := parsedFile{path: name, src: body, unsafeNames: map[string]bool{}}
	if body == nil {
		return f, false
	}
	mode := parser.ParseComments
	if strings.HasSuffix(name, "_test.go") {
		mode |= parser.SkipObjectResolution
	}
	file, err := parser.ParseFile(token.NewFileSet(), "", body, mode)
	if err != nil {
		return f, false
	}
	f.file = file
	for _, spec := range file.Imports {
		imported, err := strconv.Unquote(spec.Path.Value)
		if err != nil || (imported != "reflect" && imported != "unsafe") {
			continue
		}
		switch {
		case spec.Name == nil:
			f.unsafeNames[imported] = true
		case spec.Name.Name == ".":
			f.dot = true
		case spec.Name.Name != "_":
			f.unsafeNames[spec.Name.Name] = true
		}
	}
	return f, true
}

// embedDirective is a //go:embed directive and the variable it stands
// before; name is "" where no single variable follows it.
type embedDirective struct {
	name     string
	patterns []string
}

// embedDirectives returns the //go:embed directives of a file, each with
// the package-level variable declared next after it: only blank lines and
// line comments may stand between the two.
func embedDirectives(file *ast.File) []embedDirective {
	var specs []*ast.ValueSpec
	for _, decl := range file.Decls {
		if gen, ok := decl.(*ast.GenDecl); ok && gen.Tok == token.VAR {
			for _, spec := range gen.Specs {
				specs = append(specs, spec.(*ast.ValueSpec))
			}
		}
	}
	sort.Slice(specs, func(i, j int) bool { return specs[i].Pos() < specs[j].Pos() })
	var out []embedDirective
	for _, group := range file.Comments {
		for _, comment := range group.List {
			args, ok := strings.CutPrefix(comment.Text, "//go:embed")
			if !ok || (args != "" && args[0] != ' ' && args[0] != '\t') {
				continue
			}
			d := embedDirective{patterns: splitEmbedArgs(args)}
			at := sort.Search(len(specs), func(i int) bool { return specs[i].Pos() > comment.End() })
			if at < len(specs) && len(specs[at].Names) == 1 && len(specs[at].Values) == 0 {
				d.name = specs[at].Names[0].Name
			}
			out = append(out, d)
		}
	}
	return out
}

// splitEmbedArgs splits the patterns of a //go:embed directive: separated
// by spaces, each bare or a Go string literal.
func splitEmbedArgs(args string) []string {
	var out []string
	for args = strings.TrimSpace(args); args != ""; args = strings.TrimSpace(args) {
		end := strings.IndexAny(args, " \t")
		if args[0] == '"' || args[0] == '`' {
			// The shortest prefix that unquotes is the literal.
			end = -1
			for i := 2; i <= len(args); i++ {
				if args[i-1] == args[0] {
					if _, err := strconv.Unquote(args[:i]); err == nil {
						end = i
						break
					}
				}
			}
			if end < 0 {
				return append(out, args)
			}
			unquoted, _ := strconv.Unquote(args[:end])
			out = append(out, unquoted)
			args = args[end:]
			continue
		}
		if end < 0 {
			end = len(args)
		}
		out = append(out, args[:end])
		args = args[end:]
	}
	return out
}

// patternTakes reports whether a //go:embed pattern, relative to its
// package's directory, takes the file rel: it matches the file or a
// directory above it, which it takes whole.
func patternTakes(pattern, rel string) bool {
	pattern = strings.TrimPrefix(pattern, "all:")
	parts := strings.Split(rel, "/")
	for depth := 1; depth <= len(parts); depth++ {
		if taken, _ := path.Match(pattern, strings.Join(parts[:depth], "/")); taken {
			return true
		}
	}
	return false
}

// EmbedPatterns returns the patterns of a Go file's //go:embed directives,
// whatever its build constraint says; ok is false for a file that does not
// parse.
func EmbedPatterns(src []byte) (patterns []string, ok bool) {
	parsed, ok := parseForEmbeds("", src)
	if !ok {
		return nil, false
	}
	for _, d := range embedDirectives(parsed.file) {
		patterns = append(patterns, d.patterns...)
	}
	return patterns, true
}

// EmbedTakes reports whether a //go:embed pattern takes the file rel, named
// from the directory of the package the pattern stands in: the file itself,
// or a directory above it.
func EmbedTakes(pattern, rel string) bool { return patternTakes(pattern, rel) }

// readersOf returns the keys of the functions of files that can read the
// //go:embed variable name, sorted, or why they cannot be told (the
// comment at the top of this file).
func readersOf(name string, files, tests []parsedFile) ([]string, string) {
	if ast.IsExported(name) {
		return nil, name + " is exported, and any package may read it"
	}
	// holders are the variable and the package-level variables that hold
	// it, each by an initialiser that names one of them.
	holders := map[string]bool{name: true}
	keys := map[string]bool{}
	for grew := true; grew; {
		grew = false
		for _, f := range files {
			for _, decl := range f.file.Decls {
				gen, ok := decl.(*ast.GenDecl)
				if !ok || gen.Tok != token.VAR {
					continue
				}
				for _, spec := range gen.Specs {
					vs := spec.(*ast.ValueSpec)
					if !slices.ContainsFunc(vs.Values, func(e ast.Expr) bool { return names(e, holders) }) {
						continue
					}
					for _, n := range vs.Names {
						switch {
						case n.Name == "_":
							return nil, "a blank variable of " + f.path + " is initialised from " + name + ", which hands it on when the process starts"
						case ast.IsExported(n.Name):
							return nil, n.Name + " of " + f.path + " holds " + name + ", and any package may read it"
						case !holders[n.Name]:
							holders[n.Name] = true
							grew = true
						}
					}
					for _, value := range vs.Values {
						if callsAtStart(value) {
							return nil, "the initialiser of " + vs.Names[0].Name + " in " + f.path + " reads " + name + " when every process that links the package starts"
						}
						if hasFuncLit(value) {
							keys[FuncKey(f.path, VarsFunc)] = true
						}
					}
				}
			}
		}
	}
	held := slices.Sorted(maps.Keys(holders))
	for _, f := range append(slices.Clone(files), tests...) {
		for _, group := range f.file.Comments {
			for _, comment := range group.List {
				if rest, ok := strings.CutPrefix(comment.Text, "//go:linkname"); ok {
					for _, field := range strings.Fields(rest) {
						for _, h := range held {
							if field == h || strings.HasSuffix(field, "."+h) {
								return nil, f.path + " names " + h + " in a //go:linkname directive"
							}
						}
					}
				}
			}
		}
	}
	for _, f := range files {
		if why := unsafeUse(f, holders); why != "" {
			return nil, why
		}
		for _, decl := range f.file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || !names(fn.Body, holders) {
				continue
			}
			if fn.Recv == nil && fn.Name.Name == "init" {
				return nil, "an init function of " + f.path + " reads " + name + " when every process that links the package starts"
			}
			keys[FuncKey(f.path, funcName(fn))] = true
		}
	}
	for _, f := range tests {
		if names(f.file, holders) {
			return nil, "the test file " + f.path + " names " + strings.Join(held, " or ") + ", and test code is no function of the map"
		}
	}
	return slices.Sorted(maps.Keys(keys)), ""
}

// names reports whether node names one of the names.
func names(node ast.Node, of map[string]bool) bool {
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && of[id.Name] {
			found = true
		}
		return !found
	})
	return found
}

// callsAtStart reports whether an initialiser calls anything when it runs:
// a call outside the function literals it makes (a conversion is told from
// a call by the types, which are not read: it counts as one).
func callsAtStart(value ast.Expr) bool {
	calls := false
	ast.Inspect(value, func(n ast.Node) bool {
		switch n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CallExpr:
			calls = true
		}
		return !calls
	})
	return calls
}

// hasFuncLit reports whether an initialiser makes a function literal.
func hasFuncLit(value ast.Expr) bool {
	found := false
	ast.Inspect(value, func(n ast.Node) bool {
		if _, ok := n.(*ast.FuncLit); ok {
			found = true
		}
		return !found
	})
	return found
}

// unsafeUse says where a file hands one of holders to reflect or unsafe;
// "" where it does not. A file that imports either with a dot and names
// one of them hands it on, for all the selection can tell.
func unsafeUse(f parsedFile, holders map[string]bool) string {
	if f.dot && names(f.file, holders) {
		return f.path + " imports reflect or unsafe with a dot and names a variable the files are read from"
	}
	why := ""
	ast.Inspect(f.file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return why == ""
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok || !f.unsafeNames[pkg.Name] {
			return true
		}
		for _, arg := range call.Args {
			if names(arg, holders) {
				why = f.path + " hands a variable the files are read from to " + pkg.Name + "." + sel.Sel.Name
				return false
			}
		}
		return true
	})
	return why
}
