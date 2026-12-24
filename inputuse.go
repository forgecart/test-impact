// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"go/ast"
	"go/token"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// A changed file of the task runner whose targets run as before (asBefore), and
// the tests whose record is older than the code they run.
//
// Such a file, a project file or nx.json that names one more input, reaches the
// tests that opened it. What a test opens now an older record does not say, so
// the test runs where its code may open the file: where the test, TestMain or
// the start code that its binary runs can come (codenames.go) to a declaration
// that may
//
//   - name the file: a text holds its name, or a //go:embed directive takes it;
//   - come to files that it does not name (lists): it takes a folder for a file
//     system, matches a pattern, or starts another program.
//
// Or where it can come to several that may do it together:
//
//   - one that reads a folder and one that opens a file by its name, or asks how
//     large one is; and where the folder is read by a method of a value
//     (listMethods), one that opens a folder too, for the methods of the workspace
//     are declarations themselves;
//   - one that holds a text that the name begins with and one that it ends with, as
//     "project" and "%s.json";
//   - one that names another file of the tree whose text holds the name, or embeds
//     one or a file that names one, and one that opens a file by its name.
//
// Start code puts most of what it names away, and a test comes to that by the
// variable that it lies in. But what it does itself every run of the binary does
// first: so all its tests run where one of these ways lies in that alone (atStart).
//
// A folder that a test file writes out and that does not hold the file is none,
// unless something in the binary may run the tests in another folder (moves). A test
// that starts its own binary again starts another program.
//
// That a test ran such a declaration before and did not open the file says nothing:
// what landed may hand it another folder, or lead to it by a flag, however far from
// it. So the records are not asked.
//
// The same ways are asked of the code of a test that a recording handed a file because
// another opened it (handed.go).
//
// The records hold this to account: every test that opened the file and runs the
// code it was recorded with has to come to one of these. Where one does not,
// something opens the file that no text shows, and every test with an older
// record runs, as it does where the code cannot be read.
//
// A name that the code takes from the environment, or from a file that spells it
// in parts or is itself named by another, or makes letter by letter, is not seen,
// nor is a link in a folder that a test file writes out, nor a library from outside
// the workspace that lists or opens files by a method, or by a function whose name does
// not say so (listsByName, anyFile, anyFolder), nor what start code calls by a value that
// lies in no variable of a package, as a function out of a list, or hands such a library
// by a local variable.

// lists are the functions of the standard library by which code comes to files
// that it does not name, by import path: nil for all that the package has. The
// files of an fs.FS are embedded ones, or those of a folder that one of these
// opened. What reads Go files alone (go/build, go/parser) comes to none of these.
var lists = map[string][]string{
	"os":            {"DirFS", "CopyFS", "OpenRoot", "OpenInRoot", "StartProcess"},
	"os/exec":       {"Command", "CommandContext", "Cmd"},
	"syscall":       {"Exec", "ForkExec", "StartProcess"},
	"net/http":      {"Dir"},
	"text/template": {"ParseGlob"},
	"html/template": {"ParseGlob"},
	"plugin":        nil,
}

// walks are those that say the names of the files of a folder and no more: another
// function opens one.
var walks = map[string][]string{
	"os":            {"ReadDir"},
	"path/filepath": {"Walk", "WalkDir", "Glob"},
	"io/ioutil":     {"ReadDir"},
	"syscall":       {"ReadDirent", "Getdents"},
}

// takesFolder are those of both that are handed the folder, or the pattern, as
// their first argument.
var takesFolder = map[string]bool{
	"os.ReadDir": true, "os.DirFS": true, "os.OpenRoot": true, "path/filepath.Walk": true, "path/filepath.WalkDir": true, "path/filepath.Glob": true,
	"io/ioutil.ReadDir": true, "net/http.Dir": true, "text/template.ParseGlob": true, "html/template.ParseGlob": true,
}

// listsByName are the names by which a function of a library from outside the
// workspace is taken to list files or to start a program.
var listsByName = regexp.MustCompile(`(?i)walk|glob($|[^a])|dir|files|find|load|exec|command|run|start`)

// listMethods are the methods of a folder that is open.
var listMethods = []string{"ReadDir", "Readdir", "Readdirnames"}

// folderOpeners are the functions that may open a folder, by the package os or
// syscall; a method by which one is opened is of a file system that lists has.
var folderOpeners = []string{"Open", "OpenFile", "NewFile"}

// fileOpeners are the names of the functions of the standard library that open a
// file by the name that they are handed.
var fileOpeners = regexp.MustCompile(`^(Open|ReadFile|ServeFile|ParseFiles)`)

// anyFile and anyFolder are the names by which a function of a library from outside the
// workspace is taken to open a file, and to hand out a folder that is open.
var (
	anyFile   = regexp.MustCompile(`(?i)open|file|read|load|copy|hash|walk|glob|dir|fs$`)
	anyFolder = regexp.MustCompile(`(?i)open|file|dir|fs$`)
)

// goReads are the functions that read the Go files of a folder, or of a package by its
// import path, and goBuilt the endings of the files that one may open: those that the go
// command builds a package from, and those that say which packages there are.
var (
	goReads = map[string][]string{"go/build": nil, "go/importer": nil, "go/parser": {"ParseDir"}}
	goBuilt = []string{
		".go", ".s", ".S", ".sx", ".c", ".cc", ".cpp", ".cxx", ".m", ".h", ".hh", ".hpp", ".hxx", ".f", ".F", ".for", ".f90", ".swig", ".swigcxx", ".syso",
		".mod", ".sum", ".work",
	}
)

// opening is what a declaration says of the files it opens: its texts, and the
// functions by which it may come to one that none of them names (lists), or read a
// folder (walks), each with the folders that it names, "" for one that it does not
// write out. reads is set where it calls a method that may read a folder that is
// open, folder where it may open one, opens where it may open a file by its name,
// sizes where it may ask how large one is, goes where it may read Go files (goReads),
// and moves where it may change the folder that the tests run in.
type opening struct {
	texts                                    []string
	lists, walks                             map[string][]string
	reads, folder, opens, sizes, goes, moves bool
	// parses is set where it may open a Go file by its name, modes where it may ask who may
	// run a file, and shares where it names a folder that tests share (sharedPlaces).
	parses, modes, shares bool
}

// openers is the code of the tests of some packages, by what it says of the files that
// it opens; problem says why it cannot be read. What does not hang on the file that is
// asked about is worked out once (gather).
type openers struct {
	ix    *codeIndex
	units map[*codeUnit]*opening
	// embedded are the texts of the files that a variable embeds.
	embedded map[*codeUnit][]string
	problem  string
	// same are the declarations that may do for any file what they do for one, texts
	// the texts of all, and named the files of the tree that one of these or an
	// embedded text may name.
	same openWays
	// opensGo are those that may open a Go file by its name.
	opensGo map[*codeUnit]string
	texts   []*heldText
	named   []*namedFiles
	// starts is what the test binary of each package runs before its tests (atStart),
	// moved whether it may run them in another folder (moves), and comes what a recorded
	// test comes to by its record (comesBy).
	starts map[string][]*codeUnit
	moved  map[string]bool
	comes  map[int][]bool
	// places are the places in the map of the functions that it knows, by the place of
	// their declaration, and -1 for any other.
	places []int
	// modes are the declarations that may ask who may run a file, shares those that name a
	// folder that tests share, and read the files of the tree under test that were asked
	// for what they name (textOf).
	modes, shares []*codeUnit
	source        Source
	came          map[*codeUnit]bool
	read          map[string]string
}

// heldText is a text and the declarations that hold it: head is what of it may begin the
// last element of a file's path, and tail what may end it, "" for less than two letters.
type heldText struct {
	text, head, tail string
	units            []*codeUnit
}

// namedFiles are the files of the tree of one name, with their texts, and the
// declarations that may name them, or that embed a file that does.
type namedFiles struct {
	files, texts      []string
	naming, embedding []*codeUnit
}

// openersOf reads the code that the tests of the packages can come to.
func (s *selection) openersOf(packages []string) *openers {
	o := &openers{units: map[*codeUnit]*opening{}, embedded: map[*codeUnit][]string{}, starts: map[string][]*codeUnit{}, moved: map[string]bool{}, comes: map[int][]bool{}, source: s.in.Source, came: map[*codeUnit]bool{}, read: map[string]string{}}
	lister, ok := s.in.Source.(ListSource)
	var files []string
	if ok {
		files, ok = lister.List()
	}
	if !ok {
		o.problem = "the files of the tree under test are not listed"
		return o
	}
	o.ix = newCodeIndex(s.in.Config, s.in.Source, files, &sought{})
	o.ix.generated, o.ix.each = s.generated, o.note
	for _, c := range slices.Concat(s.in.Since, s.in.Changes) {
		o.ix.landed[c.Path] = true
	}
	for _, dir := range packages {
		o.ix.link(dir)
	}
	for _, u := range o.ix.units {
		if len(u.embedded) == 0 {
			continue
		}
		for _, file := range files {
			if u.embeds(file) && !slices.Contains(notStatements, path.Ext(file)) {
				o.embedded[u] = append(o.embedded[u], string(s.in.Source.New(file)))
			}
		}
	}
	o.ix.resolve()
	o.gather(files)
	return o
}

// anew reports whether a declaration, or a constant or a variable that it names, is not as
// it was when the map was recorded.
func (o *openers) anew(u *codeUnit) bool {
	anew, ok := o.came[u]
	if !ok {
		anew = u.anew()
		o.came[u] = anew
	}
	return anew
}

// textOf returns the text of a file of the tree under test, "" for a folder.
func (o *openers) textOf(file string) string {
	text, ok := o.read[file]
	if !ok && !strings.HasSuffix(file, "/") {
		text = string(o.source.New(file))
		o.read[file] = text
	}
	return text
}

// gather works out what every file is asked alike.
func (o *openers) gather(files []string) {
	byName := map[string][]string{}
	for _, file := range files {
		if !strings.HasSuffix(file, ".go") {
			byName[path.Base(file)] = append(byName[path.Base(file)], file)
		}
	}
	named := map[string]*namedFiles{}
	namedBy := func(name string) *namedFiles {
		n := named[name]
		if n == nil && byName[name] != nil {
			n = &namedFiles{files: byName[name]}
			for _, file := range n.files {
				n.texts = append(n.texts, o.textOf(file))
			}
			named[name], o.named = n, append(o.named, n)
		}
		return n
	}
	for way := range o.same {
		o.same[way] = map[*codeUnit]string{}
	}
	o.opensGo = map[*codeUnit]string{}
	texts := map[string]*heldText{}
	for _, u := range o.ix.units {
		at := o.units[u]
		if at == nil {
			// A typed query opens nothing.
			continue
		}
		if at.reads {
			o.same[wayReads][u] = "reads a folder that is open"
		}
		if at.folder {
			o.same[wayFolder][u] = "may open a folder"
		}
		switch {
		case at.opens:
			o.same[wayOpens][u] = "may open a file"
		case at.sizes:
			o.same[wayOpens][u] = "may ask how large a file is"
		}
		if why := o.same[wayOpens][u]; why != "" || at.parses {
			o.opensGo[u] = first(why, "may parse a Go file")
		}
		for _, text := range at.texts {
			at.shares = at.shares || slices.ContainsFunc(sharedFolders, func(folder string) bool { return text == folder || strings.HasPrefix(text, folder+"/") })
			held := texts[text]
			if held == nil {
				held = &heldText{text: text, head: headOf(text), tail: tailOf(text)}
				texts[text], o.texts = held, append(o.texts, held)
			}
			held.units = append(held.units, u)
			if n := namedBy(path.Base(text)); n != nil {
				n.naming = append(n.naming, u)
			}
		}
		if at.modes {
			o.modes = append(o.modes, u)
		}
		if at.shares {
			o.shares = append(o.shares, u)
		}
		for _, text := range o.embedded[u] {
			for _, word := range strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("\"'`,;:()[]{}<>=", r) }) {
				if n := namedBy(path.Base(word)); n != nil && !slices.Contains(n.embedding, u) {
					n.embedding = append(n.embedding, u)
				}
			}
		}
	}
}

// note notes what the declaration that node holds says of the files it opens.
func (o *openers) note(f *codeFile, u *codeUnit, node ast.Node) {
	at := &opening{lists: map[string][]string{}, walks: map[string][]string{}}
	parts := map[ast.Node]bool{}
	// called are the functions that are called, or handed on as a value for others to
	// call, and folders what each is handed as its first argument.
	called, folders := map[ast.Expr]bool{}, map[ast.Expr]string{}
	handsOn := func(values ...ast.Expr) {
		for _, value := range values {
			called[plainly(value)] = true
		}
	}
	ast.Inspect(node, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			handsOn(x.Rhs...)
		case *ast.ValueSpec:
			handsOn(x.Values...)
		case *ast.CompositeLit:
			handsOn(x.Elts...)
		case *ast.KeyValueExpr:
			handsOn(x.Value)
		case *ast.ReturnStmt:
			handsOn(x.Results...)
		case *ast.SendStmt:
			handsOn(x.Value)
		case *ast.BasicLit:
			if x.Kind == token.STRING {
				if text, err := strconv.Unquote(x.Value); err == nil {
					at.texts = append(at.texts, text)
				}
			}
		case *ast.BinaryExpr:
			if x.Op == token.ADD && !parts[x] {
				at.texts = append(at.texts, joined(x, parts))
			}
		case *ast.CallExpr:
			fun := plainly(x.Fun)
			called[fun] = true
			handsOn(x.Args...)
			// A test file's code runs in the folder of its package.
			if len(x.Args) > 0 && u.test {
				folders[fun], _ = constantText(x.Args[0])
			}
		case *ast.SelectorExpr:
			id, _ := x.X.(*ast.Ident)
			from := ""
			if id != nil {
				from = f.outside[id.Name]
			}
			at.calls(from, x.Sel.Name, folders[x], called[x])
		case *ast.Ident:
			at.moves = at.moves || strings.Contains(strings.ToLower(x.Name), "chdir")
			if from := f.outside["."]; from != "" {
				at.calls(from, x.Name, "", true)
			}
		}
		return true
	})
	o.units[u] = at
}

// plainly returns the name of a function without the types that it is given.
func plainly(fun ast.Expr) ast.Expr {
	switch generic := ast.Unparen(fun).(type) {
	case *ast.IndexExpr:
		return generic.X
	case *ast.IndexListExpr:
		return generic.X
	default:
		return generic
	}
}

// calls notes a function that a declaration names of the package from, "" for a
// method, by what it may do with files. folder is what a call of it names as its
// first argument, and called is set where there is one, or where it is handed on. What of a
// library is neither, a type for the most part, lists no files.
func (at *opening) calls(from, name, folder string, called bool) {
	key := from + "." + name
	if !takesFolder[key] {
		folder = ""
	}
	has := func(of map[string][]string) bool {
		names, known := of[from]
		return known && (names == nil || slices.Contains(names, name))
	}
	switch {
	case from == "":
		at.reads = at.reads || slices.Contains(listMethods, name)
		at.sizes = at.sizes || name == "Size"
		at.modes = at.modes || name == "Mode"
	case has(lists):
		at.lists[key] = append(at.lists[key], folder)
	case has(walks):
		at.walks[key] = append(at.walks[key], folder)
	case has(goReads):
		at.goes = true
	case domain(from):
		if called && listsByName.MatchString(name) {
			at.lists[key] = append(at.lists[key], "")
		}
		at.folder = at.folder || anyFolder.MatchString(name)
		at.opens = at.opens || anyFile.MatchString(name)
	case from == "io/fs":
		// The files of the file system that it is handed: lists has what makes one.
	default:
		at.folder = at.folder || (from == "os" || from == "syscall") && slices.Contains(folderOpeners, name)
		at.opens = at.opens || fileOpeners.MatchString(name)
		at.parses = at.parses || key == "go/parser.ParseFile"
		at.shares = at.shares || from == "os" && slices.Contains(sharedPlaces, name)
	}
}

// holds reports whether the folder, or the pattern, that a declaration of a test
// file in dir names may hold the file, where the tests run in the folder of their
// package.
func holds(dir, folder, file string) bool {
	from := path.Join(dir, folder)
	return folder == "" || strings.ContainsAny(folder, "*?[\\") || path.IsAbs(folder) || from == "." || strings.HasPrefix(from, "..") || strings.HasPrefix(file, from+"/")
}

// headOf returns what of a text may begin the last element of a file's path: what the
// text ends with, up to the first thing that is put in or left open there
// ("project%s.json").
func headOf(text string) string {
	last := formatVerb.ReplaceAllString(text[strings.LastIndexByte(text, '/')+1:], "*")
	if at := strings.IndexAny(last, "*?[{"+string(rune(hole))); at >= 0 {
		last = last[:at]
	}
	return atLeastTwo(last)
}

// tailOf returns what of a text may end it: what the text holds behind the last thing
// that is put in, left open or a folder ("%s.json", "*.json").
func tailOf(text string) string {
	last := formatVerb.ReplaceAllString(text[strings.LastIndexByte(text, '/')+1:], "*")
	return atLeastTwo(last[strings.LastIndexAny(last, "*?]}"+string(rune(hole)))+1:])
}

func atLeastTwo(letters string) string {
	if len(letters) < 2 {
		return ""
	}
	return letters
}

var formatVerb = regexp.MustCompile(`%[-+# 0-9.\[\]*]*[a-zA-Z]`)

// The ways of this file by which a declaration may lead to one, by itself (wayMay) or with
// another: it reads a folder by a function (wayWalks) or by a method (wayReads), opens one
// (wayFolder), opens a file (wayOpens), holds what the file's name begins with (wayHeads) or
// ends with (wayTails), or names or embeds a file that tells it (wayTells).
const (
	wayMay = iota
	wayWalks
	wayReads
	wayFolder
	wayOpens
	wayHeads
	wayTails
	wayTells
	ways
)

// openWays are declarations by such a way, each with why.
type openWays [ways]map[*codeUnit]string

// openUnits are the declarations that may open a file: where the tests run in the folder of
// their package (here), and where they may run in another (moved). tellers are, of those of
// wayTells, the files by whose text each may learn the name, "" for one that it embeds.
type openUnits struct {
	here, moved openWays
	tellers     map[*codeUnit][]string
}

// opens returns the declarations that may open the file.
func (o *openers) opens(file string) *openUnits {
	base := path.Base(file)
	f := &openUnits{here: o.same, moved: o.same, tellers: map[*codeUnit][]string{}}
	for _, way := range []int{wayMay, wayWalks, wayHeads, wayTails, wayTells} {
		f.here[way] = map[*codeUnit]string{}
		f.moved[way] = f.here[way]
	}
	f.moved[wayMay], f.moved[wayWalks] = map[*codeUnit]string{}, map[*codeUnit]string{}
	goes := slices.Contains(goBuilt, path.Ext(file))
	if goes {
		f.here[wayOpens], f.moved[wayOpens] = o.opensGo, o.opensGo
	}
	for u, at := range o.units {
		// put notes the functions of a declaration that come to files, for the folder of
		// its package where they may come to the file from there.
		put := func(of map[string][]string, way int, says string) {
			for _, name := range slices.Sorted(maps.Keys(of)) {
				f.moved[way][u] = first(f.moved[way][u], says+" ("+name+")")
				if slices.ContainsFunc(of[name], func(folder string) bool { return holds(u.dir, folder, file) }) {
					f.here[way][u] = first(f.here[way][u], says+" ("+name+")")
				}
			}
		}
		put(at.lists, wayMay, "may come to files that it does not name")
		put(at.walks, wayWalks, "reads a folder")
		if u.embeds(file) {
			f.here[wayMay][u] = "embeds " + base
		} else if at.goes && goes {
			f.here[wayMay][u] = first(f.here[wayMay][u], "reads the Go files of a package")
		}
	}
	for _, t := range o.texts {
		for _, u := range t.units {
			switch {
			case strings.Contains(t.text, base):
				f.here[wayMay][u] = "names " + base
				continue
			case t.head != "" && strings.HasPrefix(base, t.head):
				f.here[wayHeads][u] = strconv.Quote(showHoles(t.text))
			}
			if t.tail != "" && strings.HasSuffix(base, t.tail) {
				f.here[wayTails][u] = strconv.Quote(showHoles(t.text))
			}
		}
	}
	maps.Copy(f.moved[wayMay], f.here[wayMay])
	maps.Copy(f.moved[wayWalks], f.here[wayWalks])
	// tells notes that a declaration may learn the name from the text of another file, ""
	// for one that it embeds.
	tells := func(units []*codeUnit, by, why string) {
		for _, u := range units {
			f.here[wayTells][u] = first(f.here[wayTells][u], why)
			f.tellers[u] = append(f.tellers[u], by)
		}
	}
	naming := func(each func(n *namedFiles, by string)) {
		for _, n := range o.named {
			for i, by := range n.files {
				if by != file && strings.Contains(n.texts[i], base) {
					each(n, by)
				}
			}
		}
	}
	naming(func(n *namedFiles, by string) { tells(n.naming, by, "may name "+by+", whose text holds its name") })
	for u, texts := range o.embedded {
		if slices.ContainsFunc(texts, func(text string) bool { return strings.Contains(text, base) }) {
			tells([]*codeUnit{u}, "", "embeds a file whose text names "+base)
		}
	}
	naming(func(n *namedFiles, by string) {
		tells(n.embedding, by, "embeds a file that names "+by+", whose text holds its name")
	})
	return f
}

// opened reports whether the record of a test says that it opened the file: one
// that ran beside others may have opened nothing of it.
func (s *selection) opened(at int, file string) bool {
	return slices.Contains(s.ix.readers[file], at) && !slices.Contains(s.in.Map.Tests[at].ReadBeside, file)
}

// openReach is what each declaration can come to in one test binary, by its place:
// one of the units of each way. start says how what the binary runs before its tests
// may open the file by itself; "" where it may not.
type openReach struct {
	by    openWays
	to    [ways][]*codeUnit
	start string
}

func (o *openers) reach(dir string, units *openUnits) *openReach {
	r := &openReach{by: units.here}
	if o.moves(dir) {
		r.by = units.moved
	}
	for way, of := range r.by {
		r.to[way] = o.ix.reached(dir, of, false, false)
	}
	r.start = r.by.why("every run of its binary starts with ", func(way int) *codeUnit {
		for _, u := range o.atStart(dir) {
			// One that only comes to such a declaration may have put it away.
			if r.by[way][u] != "" {
				return u
			}
		}
		return nil
	})
	return r
}

// atStart returns what the test binary of the package in dir runs before every test:
// the start code that it links and what this calls, by a variable that holds a
// function too, and the constants and the variables that these name.
func (o *openers) atStart(dir string) []*codeUnit {
	if ran, ok := o.starts[dir]; ok {
		return ran
	}
	var ran []*codeUnit
	seen := map[*codeUnit]bool{}
	add := func(units ...*codeUnit) {
		for _, u := range units {
			if !seen[u] {
				seen[u] = true
				ran = append(ran, u)
			}
		}
	}
	starts := slices.Clone(o.ix.testPkg(dir).starts)
	for _, d := range sortedKeys(o.ix.link(dir)) {
		starts = append(starts, o.ix.pkg(d).starts...)
	}
	for _, u := range starts {
		add(o.ix.startOf(u).ran...)
	}
	for i := 0; i < len(ran); i++ {
		for _, v := range ran[i].next {
			if v.kind == unitConst || v.kind == unitVar {
				add(v)
			}
		}
		for _, v := range ran[i].runs {
			if v.kind != unitVar {
				continue
			}
			for _, called := range v.next {
				if called.kind == unitFunc && called.name != "init" {
					add(o.ix.startOf(called).ran...)
				}
			}
		}
	}
	o.starts[dir] = ran
	return ran
}

// moves reports whether the test binary of the package in dir holds code that may
// run a test in another folder, whichever test comes to it: that is one folder for
// all of them.
func (o *openers) moves(dir string) bool {
	moves, ok := o.moved[dir]
	if !ok {
		linked := o.ix.link(dir)
		moves = slices.ContainsFunc(o.ix.units, func(u *codeUnit) bool {
			return o.units[u] != nil && o.units[u].moves && linked[u.dir] && (!u.test || u.dir == dir)
		})
		o.moved[dir] = moves
	}
	return moves
}

// why says how code that starts at the roots, or what the binary runs before its
// tests, may open the file; "" for no way.
func (r *openReach) why(roots []*codeUnit) string {
	return first(r.by.why("its code can come to ", func(way int) *codeUnit {
		for _, u := range roots {
			if r.to[way][u.id] != nil {
				return r.to[way][u.id]
			}
		}
		return nil
	}), r.start)
}

// why says by which of the ways of this file the code may open it of which to gives a
// declaration of each way, nil for none; "" for no way. comes begins what it says.
func (w *openWays) why(comes string, to func(way int) *codeUnit) string {
	is := func(u *codeUnit, way int) string { return u.file + " " + u.name + ", which " + w[way][u] }
	if u := to(wayMay); u != nil {
		return comes + is(u, wayMay)
	}
	open := to(wayOpens)
	if u := to(wayWalks); u != nil && open != nil {
		return comes + is(u, wayWalks) + ", and to " + is(open, wayOpens)
	}
	if u, folder := to(wayReads), to(wayFolder); u != nil && folder != nil && open != nil {
		return comes + is(u, wayReads) + ", and to " + is(folder, wayFolder)
	}
	if u := to(wayTells); u != nil && open != nil {
		return comes + is(u, wayTells) + ", and to " + is(open, wayOpens)
	}
	if head, tail := to(wayHeads), to(wayTails); head != nil && tail != nil {
		return comes + head.file + " " + head.name + " and " + tail.file + " " + tail.name + ", which may make its name of " + w[wayHeads][head] + " and " + w[wayTails][tail]
	}
	return ""
}

// opensNow returns, for the tests whose records are older than the code they run,
// and for those that a stand-in answered for among them, why each may open the
// changed file now, asked once for the plan: "" for a test whose code can come to
// nothing that may.
func (s *selection) opensNow(file string) map[int]string {
	if out, ok := s.read.oldOpens[file]; ok {
		return out
	}
	old := s.older()
	tests := slices.Concat(slices.Sorted(maps.Keys(old.picks)), slices.Sorted(maps.Keys(old.dropped)))
	out := map[int]string{}
	s.read.oldOpens[file] = out
	if len(tests) == 0 {
		return out
	}
	all := func(why string) map[int]string {
		for _, at := range tests {
			out[at] = why
		}
		return out
	}
	var opened []int
	for _, at := range s.ix.readers[file] {
		if s.held[at] && s.opened(at, file) && !slices.Contains(tests, at) {
			opened = append(opened, at)
		}
	}
	of := map[string]bool{}
	for _, at := range slices.Concat(tests, opened) {
		of[s.in.Map.Tests[at].Package] = true
	}
	// Which tests these are depends on the file alone by those that opened it.
	key := strings.Join(sortedKeys(of), "\n")
	o := s.read.openers[key]
	if o == nil {
		o = s.openersOf(sortedKeys(of))
		s.read.openers[key] = o
	}
	if o.problem != "" {
		return all(notKnown + o.problem)
	}
	units, reaches := o.opens(file), map[string]*openReach{}
	may := func(at int) string {
		dir, name := s.in.Map.Tests[at].Package, s.in.Map.Tests[at].Name
		if why := o.ix.unreadIn(dir); why != "" {
			return notKnown + why
		}
		roots, ok := o.ix.roots(dir, name)
		if !ok {
			return notKnown + "no test file of " + dir + " declares " + name
		}
		if reaches[dir] == nil {
			reaches[dir] = o.reach(dir, units)
		}
		return reaches[dir].why(roots)
	}
	for _, at := range opened {
		if may(at) == "" {
			return all(notKnown + "the record of " + s.in.Map.Tests[at].ID() + " says that it opened the file, and no text of its code does")
		}
	}
	for _, at := range tests {
		out[at] = may(at)
	}
	return out
}
