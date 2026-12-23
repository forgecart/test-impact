// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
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
// (testEmbedReach): only code that names it hands on what it holds.
//
// Every test that executed the package is picked, as before, where that
// cannot be shown (embedReaders): for a file added or removed (a pattern
// that names a file it no longer finds fails the build of every binary that
// links the package); where no //go:embed variable of the package's source
// takes the file, or a test file's does as well as one of the package's
// own (test code is no function of the map); where a Go file of the package
// does not parse, or changed in more than its comments since the map's
// commit (the map's functions are those of its commit) or, where a landing
// changed it too, since the change's base (sameFunctions); where the map
// holds no function of the package, is an imported one (its tests ran
// against one program, which may have read the files for another test), or
// the config lists a Go file of the package as Shared (one test process
// builds from it for the others); and where the variable, or a variable
// that holds it, is exported or blank, is read by an init function or by an
// initialiser that calls (each runs when every process that links the
// package starts), is handed to reflect or unsafe, is named by a
// //go:linkname directive, or is named by a test file of the package.
//
// A changed function among the readers that a test executes only sometimes
// (Map.Sometimes) reaches every test that executed the package, as the
// rule sometimes does at its widest; a test that lost a function of the
// package (Test.Lost) is picked, since which function it executes there now
// is not known.

// embedSource is what the source of one package says of its //go:embed
// variables (embedReaders reads it once per package).
type embedSource struct {
	// problem says why no variable of the package can be followed; ""
	// where they can.
	problem string
	// vars are the package's //go:embed variables; testEmbeds the
	// //go:embed directives of its test files.
	vars       []embedVar
	testEmbeds []testEmbed
	// goPatterns are the patterns of every //go:embed directive of the
	// package's Go files that are no test files, a variable before it or
	// not; unread is set where one of those files does not parse, and
	// goPatterns are then not all known.
	goPatterns []string
	unread     bool
}

// testEmbed is a //go:embed directive of a test file of a package; pkg is the
// name in the file's package clause, and name is "" where no single variable
// follows the directive.
type testEmbed struct {
	file, pkg, name string
	patterns        []string
	// reach are the declarations of the package's test files that come to
	// the variable by the names they hold; problem says why the tests that
	// can read it cannot be told (testEmbedReach).
	reach   testReach
	problem string
}

// embedVar is one //go:embed variable of a package.
type embedVar struct {
	name     string
	patterns []string
	// readers are the keys of the functions that can read it, sorted;
	// problem says why they cannot be told.
	readers []string
	problem string
}

// parsedFile is a Go file of the package, with the names its file gives
// the packages reflect and unsafe.
type parsedFile struct {
	path string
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
	if embeds := s.testEmbedsOf(dir, c); len(embeds) > 0 {
		return s.pickTestEmbedded(dir, c, embeds)
	}
	vars, why := s.embedReaders(dir, c)
	if why != "" || len(vars) == 0 {
		if why != "" {
			wide += " (every function of the package stands for it: " + why + ")"
		}
		return s.pickFuncs(s.ix.packageFuncs(dir), func(string) string { return wide })
	}
	reached := false
	listed := s.keyedOf(dir, c)
	for _, v := range vars {
		takes := "which can read " + v.name + " of " + dir + ", whose //go:embed patterns take " + c.Path + ", which changed"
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
			reached = s.pick(at, "executed a function of "+dir+" the tree no longer has under that name, which may read "+v.name+", whose //go:embed patterns take "+c.Path+", which changed") || reached
		}
	}
	return reached
}

// pickReaders picks the tests that executed one of the functions, with
// the reason why; of a keyed file whose keys can be followed (keyedOf),
// only those its changed keys reach, the reason followed by theirs. At the
// level sometimes=function it leaves out those that a function reaches for
// being one a test executes only sometimes (keyReach.spread).
func (s *selection) pickReaders(keyed *keyReach, funcs []int, why string) bool {
	if keyed == nil {
		return s.pickFuncs(funcs, func(string) string { return why })
	}
	picked := false
	for _, f := range funcs {
		for _, at := range s.ix.byFunc[f] {
			if more, ok := keyed.tests[at]; ok {
				picked = s.pick(at, why+", and "+more) || picked
				continue
			}
			more, ok := keyed.spread[at]
			if !ok {
				if keyed.moved {
					keyed.left[at] = true
				}
				continue
			}
			spread := func() bool { return s.pick(at, why+", and "+more) }
			if s.narrowed(RuleSometimes, levelFunction) {
				s.withhold(spread)
			} else {
				picked = spread() || picked
			}
		}
	}
	return picked
}

// testEmbedsOf returns the //go:embed directives of the test files of the
// package in dir that take the changed file, none where a directive of the
// package's other Go files takes it too, as the tree under test has them and
// as the map's commit had the ones that changed (a variable of the package
// that took the file before the change may hold it in the binaries the map
// recorded). None either for an imported map, whose tests ran against a
// program whose making Go's rules do not tell, nor where a Go file of the
// package does not parse: the rule then stands as it always was.
func (s *selection) testEmbedsOf(dir string, c Change) []testEmbed {
	if s.in.Map.Imported {
		return nil
	}
	src := s.embedSourceOf(dir)
	if src.unread {
		return nil
	}
	rel := strings.TrimPrefix(c.Path, dir+"/")
	takes := func(p string) bool { return patternTakes(p, rel) }
	if slices.ContainsFunc(src.goPatterns, takes) {
		return nil
	}
	for _, changed := range s.in.Changes {
		if path.Dir(changed.Path) != dir || !strings.HasSuffix(changed.Path, ".go") || strings.HasSuffix(changed.Path, "_test.go") || changed.Status == 'A' {
			continue
		}
		f, ok := parseForEmbeds(changed.Path, s.in.Source.Old(changed.Path))
		if !ok {
			return nil
		}
		for _, d := range embedDirectives(f.file) {
			if slices.ContainsFunc(d.patterns, takes) {
				return nil
			}
		}
	}
	var embeds []testEmbed
	for _, e := range src.testEmbeds {
		if slices.ContainsFunc(e.patterns, takes) {
			embeds = append(embeds, e)
		}
	}
	return embeds
}

// pickTestEmbedded picks, for a changed file that only the directives embeds
// of the package's test files take, the tests that can read one of their
// variables, or every test of the package where those cannot be told.
func (s *selection) pickTestEmbedded(dir string, c Change, embeds []testEmbed) bool {
	takes := ", whose patterns take " + c.Path
	for _, e := range embeds {
		if e.problem == "" {
			continue
		}
		of := "the //go:embed directive of " + e.file
		if e.name != "" {
			of = e.name + " of " + e.file
		}
		return s.pickPackage(dir, "a test of "+dir+", whose test binary alone links "+of+takes+", which changed (every test of the package stands for it: "+e.problem+")")
	}
	reached := false
	refs := s.testRefsOf(dir)
	for _, e := range embeds {
		for at, d := range refs.decls {
			if _, ok := e.reach.next[at]; ok {
				reached = s.pickTest(dir, d.key, refs.how(e.reach, at, e.file+takes)) || reached
			}
		}
	}
	return reached
}

// testEmbedReach returns the declarations of the test files of the package in
// dir that come to the variable of the directive e of one of them, by a search
// by name that errs wide (testRefs.reach). A test sees what the variable holds
// only where it names the variable, or a declaration that does or leads to
// one: a recording runs each test in a process of its own, where no other test
// can have handed it on. files are the package's Go files that are no test
// files, and tests those that are.
//
// why says that the tests that can read the variable cannot be told so, and
// every test of the package stands for them:
//
//   - the package's files cannot be read by name (testRefs.why), or a test
//     file is generated code, or its package is (Config.Generated): the
//     generator may write it anew before the tests are built;
//   - the directive stands before no variable of its own, or before a blank
//     one;
//   - the variable is exported, or a Go file of the package that is no test
//     file names it: what only the test binary holds may name it too, and
//     compiles there;
//   - what comes to it runs as every test's process starts (TestMain, an init
//     function, an initialiser that calls, receives or may fail), or is a
//     method of a type of the package's other code, which may call it through
//     an interface;
//   - a test file holds the flag test.run: a test may start another one in a
//     child process, and name it in a pattern;
//   - no test comes to it. A file that came or went may break the pattern, and
//     with it the build of the test binary: any test of the package shows
//     that, but one has to run.
func (s *selection) testEmbedReach(dir string, files, tests []parsedFile, e testEmbed) (reach testReach, why string) {
	refs := s.testRefsOf(dir)
	switch {
	case refs.why != "":
		return reach, refs.why
	case e.name == "" || e.name == "_":
		return reach, "no variable of its own follows the directive"
	case ast.IsExported(e.name):
		return reach, e.name + " is exported, and another package of the test binary may read it"
	case s.in.Config.GeneratedDir(dir):
		return reach, "the config lists " + dir + " as generated code"
	}
	for _, f := range files {
		// Unresolved are the names that the file declares nowhere.
		if f.file.Name.Name == e.pkg && slices.ContainsFunc(f.file.Unresolved, func(id *ast.Ident) bool { return id.Name == e.name }) {
			return reach, f.path + ", which is no test file, names " + e.name
		}
	}
	clause := map[string]string{}
	for _, f := range tests {
		clause[f.path] = f.file.Name.Name
		if ast.IsGenerated(f.file) {
			return reach, f.path + " is generated code"
		}
		if bytes.Contains(s.in.Source.New(f.path), []byte("test.run")) {
			return reach, f.path + " holds the flag test.run, by which a test may start another"
		}
	}
	reach = refs.reach([]changedDecl{{key: "the //go:embed variable " + e.name, triggers: []string{e.name}}})
	tested, all := false, slices.Concat(files, tests)
	for at, d := range refs.decls {
		if _, ok := reach.next[at]; !ok {
			continue
		}
		receiver, _, method := strings.Cut(d.key, ".")
		switch {
		case d.start || d.fails:
			return reach, d.key + " of " + d.file + " comes to it, which runs as every test's process starts"
		case method && !testsDefine(all, clause[d.file], receiver):
			return reach, d.key + " of " + d.file + " comes to it, a method of a type of the package's other code, which may call it through an interface"
		}
		tested = tested || slices.Contains(s.in.Tests[dir], d.key)
	}
	if !tested {
		return reach, "no test of the package names it"
	}
	return reach, ""
}

// testsDefine reports whether test files alone, and no other of the files of a
// package directory, define the type name in the package whose clause says
// pkg: the package itself, or its external test package. An alias may stand
// for a type of other code.
func testsDefine(files []parsedFile, pkg, name string) bool {
	defined := false
	for _, f := range files {
		object := f.file.Scope.Lookup(name)
		if object == nil || f.file.Name.Name != pkg {
			continue
		}
		spec, ok := object.Decl.(*ast.TypeSpec)
		if !ok || spec.Assign.IsValid() || !strings.HasSuffix(f.path, "_test.go") {
			return false
		}
		defined = true
	}
	return defined
}

// embedReaders returns the //go:embed variables of the package in dir that
// take the changed file, each with the functions that can read it; why
// says why every test that executed the package must run instead, "" for
// no reason. No variable and no reason: the package's source has no
// variable that takes the file, and the rule stands as it always was.
func (s *selection) embedReaders(dir string, c Change) ([]embedVar, string) {
	if c.Status != 'M' {
		return nil, ""
	}
	src := s.embedSourceOf(dir)
	rel := strings.TrimPrefix(c.Path, dir+"/")
	for _, e := range src.testEmbeds {
		if slices.ContainsFunc(e.patterns, func(p string) bool { return patternTakes(p, rel) }) {
			return nil, ""
		}
	}
	var vars []embedVar
	for _, v := range src.vars {
		if slices.ContainsFunc(v.patterns, func(p string) bool { return patternTakes(p, rel) }) {
			vars = append(vars, v)
		}
	}
	if len(vars) == 0 {
		return nil, ""
	}
	if src.problem != "" {
		return nil, src.problem
	}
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
	src := &embedSource{}
	var files, tests []parsedFile
	for _, name := range s.in.Source.GoFiles(dir) {
		f, ok := parseForEmbeds(name, s.in.Source.New(name))
		if !ok {
			src.problem = name + " does not parse"
			src.unread = true
			return src
		}
		files = append(files, f)
	}
	for _, f := range files {
		for _, d := range embedDirectives(f.file) {
			src.goPatterns = append(src.goPatterns, d.patterns...)
		}
	}
	for _, name := range s.in.Source.TestFiles(dir) {
		f, ok := parseForEmbeds(name, s.in.Source.New(name))
		if !ok {
			src.problem = name + " does not parse"
			src.unread = true
			return src
		}
		tests = append(tests, f)
	}
	for _, f := range tests {
		for _, d := range embedDirectives(f.file) {
			e := testEmbed{file: f.path, pkg: f.file.Name.Name, name: d.name, patterns: d.patterns}
			e.reach, e.problem = s.testEmbedReach(dir, files, tests, e)
			src.testEmbeds = append(src.testEmbeds, e)
		}
	}
	for _, f := range files {
		for _, d := range embedDirectives(f.file) {
			if d.name == "" {
				src.problem = "a //go:embed directive of " + f.path + " stands before no variable of its own"
				return src
			}
			src.vars = append(src.vars, embedVar{name: d.name, patterns: d.patterns})
		}
	}
	if len(src.vars) == 0 {
		return src
	}
	src.problem = s.embedPackageProblem(dir, files)
	for i := range src.vars {
		src.vars[i].readers, src.vars[i].problem = readersOf(src.vars[i].name, files, tests)
	}
	return src
}

// embedPackageProblem says why no variable of the package in dir can be
// followed, whatever its source says; "" for no reason.
func (s *selection) embedPackageProblem(dir string, files []parsedFile) string {
	if s.in.Map.Imported {
		return "the map is an imported one, whose tests ran against one program that may have read the files for another test"
	}
	if len(s.ix.byDir[dir]) == 0 {
		return "the map holds no function of the package"
	}
	for _, list := range [][]Change{s.in.Changes, s.in.Since} {
		for _, c := range list {
			if path.Dir(c.Path) == dir && strings.HasSuffix(c.Path, ".go") && !strings.HasSuffix(c.Path, "_test.go") && !s.sameFunctions(c) {
				return c.Path + " changed since the map's commit, whose functions the map holds"
			}
		}
	}
	if s.in.Config != nil {
		for _, f := range files {
			if _, shared := s.in.Config.sharedBy(f.path); shared {
				return f.path + " is part of what one test process builds for the others (shared)"
			}
		}
	}
	return ""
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

// generatedMark reports whether a Go file carries the mark of generated
// code, or cannot be asked.
func generatedMark(body []byte) bool {
	file, err := parser.ParseFile(token.NewFileSet(), "", body, parser.PackageClauseOnly|parser.ParseComments)
	return err != nil || ast.IsGenerated(file)
}

// parseForEmbeds parses a Go file with its comments, and resolves its names.
func parseForEmbeds(name string, body []byte) (parsedFile, bool) {
	if body == nil {
		return parsedFile{}, false
	}
	file, err := parser.ParseFile(token.NewFileSet(), "", body, parser.ParseComments)
	if err != nil {
		return parsedFile{}, false
	}
	f := parsedFile{path: name, file: file, unsafeNames: map[string]bool{}}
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
