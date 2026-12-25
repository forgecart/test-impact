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
// The records hold this to account: every test that opened the file and runs the
// code it was recorded with has to come to one of these. Where one does not,
// something opens the file that no text shows, and every test with an older
// record runs, as it does where the code cannot be read.
//
// A name that the code takes from the environment, or from a file that spells it
// in parts or is itself named by another, or makes letter by letter, is not seen,
// nor is a link in a folder that a test file writes out, nor a library from outside
// the workspace that lists or opens files by a function whose name does not say so
// (listsByName, anyFile, anyFolder), nor what start code calls by a value that lies in
// no variable of a package, as a function out of a list, or hands such a library by a
// local variable.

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
var listsByName = regexp.MustCompile(`(?i)walk|glob|dir|files|find|load|exec|command|run|start`)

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

// opening is what a declaration says of the files it opens: its texts, and the
// functions by which it may come to one that none of them names (lists), or read a
// folder (walks), each with the folders that it names, "" for one that it does not
// write out. reads is set where it calls a method that may read a folder that is
// open, folder where it may open one, opens where it may open a file by its name,
// sizes where it may ask how large one is, and moves where it may change the folder
// that the tests run in. starts is a function by which it starts code of another binary.
type opening struct {
	texts                              []string
	starts                             string
	lists, walks                       map[string][]string
	reads, folder, opens, sizes, moves bool
}

// openers is the code of the tests with an older record, by what it says of the
// files that it opens; problem says why it cannot be read.
type openers struct {
	ix     *codeIndex
	units  map[*codeUnit]*opening
	byName map[string][]string
	// embedded are the texts of the files that a variable embeds.
	embedded map[*codeUnit][]string
	problem  string
}

// openersOf reads the code that the tests of the packages can come to.
func (s *selection) openersOf(packages []string) *openers {
	o := &openers{units: map[*codeUnit]*opening{}, byName: map[string][]string{}, embedded: map[*codeUnit][]string{}}
	lister, ok := s.in.Source.(ListSource)
	var files []string
	if ok {
		files, ok = lister.List()
	}
	if !ok {
		o.problem = "the files of the tree under test are not listed"
		return o
	}
	for _, file := range files {
		if !strings.HasSuffix(file, ".go") {
			o.byName[path.Base(file)] = append(o.byName[path.Base(file)], file)
		}
	}
	o.ix = newCodeIndex(s.in.Config, s.in.Source, files, &sought{})
	o.ix.generated, o.ix.each = s.generated, o.read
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
	return o
}

// read notes what the declaration that node holds says of the files it opens.
func (o *openers) read(f *codeFile, u *codeUnit, node ast.Node) {
	at := &opening{lists: map[string][]string{}, walks: map[string][]string{}}
	parts := map[ast.Node]bool{}
	// folders are what each function that is called is handed as its first argument.
	folders := map[ast.Expr]string{}
	ast.Inspect(node, func(n ast.Node) bool {
		switch x := n.(type) {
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
			// A test file's code runs in the folder of its package.
			if len(x.Args) > 0 && u.test {
				folders[x.Fun], _ = constantText(x.Args[0])
			}
		case *ast.SelectorExpr:
			id, _ := x.X.(*ast.Ident)
			from := ""
			if id != nil {
				from = f.outside[id.Name]
			}
			at.calls(from, x.Sel.Name, folders[x])
		case *ast.Ident:
			at.moves = at.moves || strings.Contains(strings.ToLower(x.Name), "chdir")
			if from := f.outside["."]; from != "" {
				at.calls(from, x.Name, "")
			}
		}
		return true
	})
	o.units[u] = at
}

// calls notes a function that a declaration names of the package from, "" for a
// method, by what it may do with files. folder is what a call of it names as its
// first argument.
func (at *opening) calls(from, name, folder string) {
	key := from + "." + name
	if startsBinary(from, name) {
		at.starts = first(at.starts, key)
	}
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
	case has(lists):
		at.lists[key] = append(at.lists[key], folder)
	case has(walks):
		at.walks[key] = append(at.walks[key], folder)
	case domain(from):
		if listsByName.MatchString(name) {
			at.lists[key] = append(at.lists[key], "")
		}
		at.folder = at.folder || anyFolder.MatchString(name)
		at.opens = at.opens || anyFile.MatchString(name)
	case from == "io/fs":
		// The files of the file system that it is handed: lists has what makes one.
	default:
		at.folder = at.folder || (from == "os" || from == "syscall") && slices.Contains(folderOpeners, name)
		at.opens = at.opens || fileOpeners.MatchString(name)
	}
}

// holds reports whether the folder, or the pattern, that a declaration of a test
// file in dir names may hold the file, where the tests run in the folder of their
// package.
func holds(dir, folder, file string) bool {
	from := path.Join(dir, folder)
	return folder == "" || strings.ContainsAny(folder, "*?[\\") || path.IsAbs(folder) || from == "." || strings.HasPrefix(from, "..") || strings.HasPrefix(file, from+"/")
}

// begins reports whether the name of the file may be made of the text and more:
// what the text ends with, up to the first thing that is put in or left open there
// ("project%s.json"), is the beginning of the last element of the file's path.
func begins(text, file string) bool {
	last := formatVerb.ReplaceAllString(text[strings.LastIndexByte(text, '/')+1:], "*")
	if at := strings.IndexAny(last, "*?[{"+string(rune(hole))); at >= 0 {
		last = last[:at]
	}
	return len(last) > 1 && strings.HasPrefix(path.Base(file), last)
}

// ends reports whether the name of the file may be made of something and the text:
// what the text holds behind the last thing that is put in, left open or a folder
// ("%s.json", "*.json") is the end of the last element of the file's path.
func ends(text, file string) bool {
	last := formatVerb.ReplaceAllString(text[strings.LastIndexByte(text, '/')+1:], "*")
	last = last[strings.LastIndexAny(last, "*?]}"+string(rune(hole)))+1:]
	return len(last) > 1 && strings.HasSuffix(path.Base(file), last)
}

var formatVerb = regexp.MustCompile(`%[-+# 0-9.\[\]*]*[a-zA-Z]`)

// openUnits are the declarations that may open a file, each with why, by the ways of
// this file: by themselves (may); that read a folder by a function (walks) or by a
// method (reads), open one (folder), or open a file (opens); that hold what the file's
// name begins with (heads) or ends with (tails); and that name or embed a file that
// tells it (tells). Of the first two, those that do it only where the tests run in another folder
// than that of their package are apart.
type openUnits struct {
	may, mayMoved, walks, walksMoved          map[*codeUnit]string
	reads, folder, opens, heads, tails, tells map[*codeUnit]string
}

// opens returns the declarations that may open the file.
func (o *openers) opens(s *selection, file string) *openUnits {
	base := path.Base(file)
	// tells are the files of the tree whose text holds the file's name, and telling
	// returns one of a name.
	tells := map[string]string{}
	telling := func(name string) string {
		found, asked := tells[name]
		if !asked {
			for _, other := range o.byName[name] {
				if other != file && strings.Contains(string(s.in.Source.New(other)), base) {
					found = other
					break
				}
			}
			tells[name] = found
		}
		return found
	}
	f := &openUnits{}
	for _, units := range []*map[*codeUnit]string{&f.may, &f.mayMoved, &f.walks, &f.walksMoved, &f.reads, &f.folder, &f.opens, &f.heads, &f.tails, &f.tells} {
		*units = map[*codeUnit]string{}
	}
	for u, at := range o.units {
		why := ""
		if u.embeds(file) {
			why = "embeds " + base
		}
		if at.reads {
			f.reads[u] = "reads a folder that is open"
		}
		if at.folder {
			f.folder[u] = "may open a folder"
		}
		if at.sizes {
			f.opens[u] = "may ask how large a file is"
		}
		if at.opens {
			f.opens[u] = "may open a file"
		}
		for _, text := range o.embedded[u] {
			if f.tells[u] != "" {
				break
			}
			if strings.Contains(text, base) {
				f.tells[u] = "embeds a file whose text names " + base
				break
			}
			for _, word := range strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("\"'`,;:()[]{}<>=", r) }) {
				if other := telling(path.Base(word)); other != "" {
					f.tells[u] = "embeds a file that names " + other + ", whose text holds its name"
					break
				}
			}
		}
		for _, text := range at.texts {
			if strings.Contains(text, base) {
				why = "names " + base
				break
			}
			if begins(text, file) {
				f.heads[u] = strconv.Quote(showHoles(text))
			}
			if ends(text, file) {
				f.tails[u] = strconv.Quote(showHoles(text))
			}
			if other := telling(path.Base(text)); other != "" {
				f.tells[u] = "may name " + other + ", whose text holds its name"
			}
		}
		// put notes the functions of a declaration that come to files, for the folder of
		// its package where they may come to the file from there.
		put := func(of map[string][]string, says string, into, moved map[*codeUnit]string) {
			for _, name := range slices.Sorted(maps.Keys(of)) {
				if slices.ContainsFunc(of[name], func(folder string) bool { return holds(u.dir, folder, file) }) {
					into[u] = first(into[u], says+" ("+name+")")
				}
				moved[u] = says + " (" + name + ")"
			}
		}
		put(at.lists, "may come to files that it does not name", f.may, f.mayMoved)
		put(at.walks, "reads a folder", f.walks, f.walksMoved)
		if why != "" {
			f.may[u] = why
		}
	}
	return f
}

// opened reports whether the record of a test says that it opened the file: one
// that ran beside others may have opened nothing of it.
func (s *selection) opened(at int, file string) bool {
	return slices.Contains(s.ix.readers[file], at) && !slices.Contains(s.in.Map.Tests[at].ReadBeside, file)
}

// openReach is what each declaration can come to in one test binary, by its place:
// one of the units of each kind. start says how what the binary runs before its tests
// may open the file by itself; "" where it may not.
type openReach struct {
	may, walks, reads, folder, opens, heads, tails, tells []*codeUnit
	start                                                 string
}

func (o *openers) reach(dir string, units *openUnits) *openReach {
	may, walks := units.may, units.walks
	if o.moves(dir) {
		may, walks = maps.Clone(units.mayMoved), units.walksMoved
		maps.Copy(may, units.may)
	}
	to := func(units map[*codeUnit]string) []*codeUnit { return o.ix.reached(dir, units, false, false) }
	r := &openReach{
		may: to(may), walks: to(walks), reads: to(units.reads), folder: to(units.folder), opens: to(units.opens),
		heads: to(units.heads), tails: to(units.tails), tells: to(units.tells),
	}
	ran := o.atStart(dir)
	r.start = r.way("every run of its binary starts with ", units, func(by []*codeUnit) *codeUnit {
		for _, u := range ran {
			// One that only comes to such a declaration may have put it away.
			if by[u.id] == u {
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
	return ran
}

// moves reports whether the test binary of the package in dir holds code that may
// run a test in another folder, whichever test comes to it: that is one folder for
// all of them.
func (o *openers) moves(dir string) bool {
	linked := o.ix.link(dir)
	return slices.ContainsFunc(o.ix.units, func(u *codeUnit) bool {
		return o.units[u] != nil && o.units[u].moves && linked[u.dir] && (!u.test || u.dir == dir)
	})
}

// why says how code that starts at the roots, or what the binary runs before its
// tests, may open the file; "" for no way.
func (r *openReach) why(roots []*codeUnit, units *openUnits) string {
	return first(r.way("its code can come to ", units, func(by []*codeUnit) *codeUnit {
		for _, u := range roots {
			if by[u.id] != nil {
				return by[u.id]
			}
		}
		return nil
	}), r.start)
}

// way says by which of the ways of this file the code may open it of which to gives a
// declaration of each kind, nil for none; "" for no way. comes begins what it says.
func (r *openReach) way(comes string, units *openUnits, to func(by []*codeUnit) *codeUnit) string {
	is := func(u *codeUnit, by ...map[*codeUnit]string) string {
		why := ""
		for _, units := range by {
			why = first(why, units[u])
		}
		return u.file + " " + u.name + ", which " + why
	}
	if u := to(r.may); u != nil {
		return comes + is(u, units.may, units.mayMoved)
	}
	open := to(r.opens)
	if u := to(r.walks); u != nil && open != nil {
		return comes + is(u, units.walks, units.walksMoved) + ", and to " + is(open, units.opens)
	}
	if u, folder := to(r.reads), to(r.folder); u != nil && folder != nil && open != nil {
		return comes + is(u, units.reads) + ", and to " + is(folder, units.folder)
	}
	if u := to(r.tells); u != nil && open != nil {
		return comes + is(u, units.tells) + ", and to " + is(open, units.opens)
	}
	if head, tail := to(r.heads), to(r.tails); head != nil && tail != nil {
		return comes + head.file + " " + head.name + " and " + tail.file + " " + tail.name + ", which may make its name of " + units.heads[head] + " and " + units.tails[tail]
	}
	return ""
}

// opensNow returns, for the tests whose records are older than the code they run,
// and for those that a stand-in answered for among them, why each may open the
// changed file now, asked once for the plan: "" for a test whose code can come to
// nothing that may.
func (s *selection) opensNow(file string) map[int]string {
	return s.comesNow(file, func(o *openers) *openUnits { return o.opens(s, file) })
}

// startsNow says the same of the test at place at and of code of another binary, which
// it may start now and which its record does not show: "" at once, with nothing read of
// what landed, where no text of its own binary starts any. What a library from outside
// the workspace starts, code that the tree lacks, a program that the test started
// before, or start code by a function out of a list, is not seen.
func (s *selection) startsNow(at int) string {
	src, dir := s.in.Source, s.in.Map.Tests[at].Package
	holds := func(kind, dir string, files func(dir string) []string) bool {
		return once(s, kind+" that start code of another binary", Change{Path: dir}, func() bool {
			return slices.ContainsFunc(files(dir), func(file string) bool { return startText.Match(src.New(file)) })
		})
	}
	if !holds("test files", dir, src.TestFiles) && !slices.ContainsFunc(s.mayLink(dir), func(p string) bool { return holds("files", p, src.GoFiles) }) {
		return ""
	}
	return s.comesNow("", (*openers).starts)[at]
}

// startText is found in every file whose code starts code of another binary
// (startsBinary), in whichever quotes it imports the package. Most that import
// syscall name its errors and signals alone.
var startText = regexp.MustCompile("[\"`](os/exec|net/http/cgi|plugin)[\"`]|StartProcess|ForkExec|syscall\\.Exec\\b|[\\w.][ \\t]*[\"`]syscall[\"`]")

// starts returns the declarations that start code of another binary.
func (o *openers) starts() *openUnits {
	f := &openUnits{may: map[*codeUnit]string{}, mayMoved: map[*codeUnit]string{}}
	for u, at := range o.units {
		if at.starts != "" {
			f.may[u] = "starts code of another binary (" + at.starts + ")"
		}
	}
	return f
}

// comesNow returns, for each test that opensNow asks about, why its code may come to
// one of units now, which open the file, "" for none.
func (s *selection) comesNow(file string, units func(o *openers) *openUnits) map[int]string {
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
	ways, reaches := units(o), map[string]*openReach{}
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
			reaches[dir] = o.reach(dir, ways)
		}
		return reaches[dir].why(roots, ways)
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
