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
//   - name the file: a text holds its name;
//   - name another file of the tree whose text holds the name, for code that
//     goes by it;
//   - come to files that it does not name (lists): it reads a folder, matches a
//     pattern, or starts another program.
//
// The records answer for the last two where a test ran the declaration as it is
// and did not open the file (answered). What it is handed may be another thing
// since, so it counts again where the test can come to it by a declaration that
// changed, or by one that names such a one (openReach.changed).
//
// It runs too where its code can come to a text that the name begins with and to
// one that it ends with, as "project" and "%s.json", which make it together.
//
// The records hold this to account: every test that opened the file and runs the
// code it was recorded with has to come to one of these. Where one does not,
// something opens the file that no text shows, and every test with an older
// record runs, as it does where the code cannot be read.
//
// A name that the code takes from the environment, or from a file that spells it
// in parts, or makes letter by letter, is not seen, nor is a folder that such a
// function is handed by way of code that did not change itself, nor a library
// from outside the workspace that lists files by a function whose name does not
// say so (listsByName).

// lists are the functions of the standard library by which code comes to files
// that it does not name, by import path: nil for all that the package has. The
// files of an fs.FS are embedded ones, or those of a folder that one of these
// opened.
var lists = map[string][]string{
	"os":            {"ReadDir", "DirFS", "CopyFS", "OpenRoot", "StartProcess"},
	"path/filepath": {"Walk", "WalkDir", "Glob"},
	"io/ioutil":     {"ReadDir"},
	"os/exec":       {"Command", "CommandContext", "Cmd"},
	"syscall":       {"Exec", "ForkExec", "StartProcess", "ReadDirent", "Getdents"},
	"net/http":      {"Dir"},
	"text/template": {"ParseGlob"},
	"html/template": {"ParseGlob"},
	"go/parser":     {"ParseDir"},
	"go/build":      nil,
	"plugin":        nil,
}

// listsByName are the names by which a function of a library from outside the
// workspace is taken to list files or to start a program.
var listsByName = regexp.MustCompile(`(?i)walk|glob|dir|files|find|load|exec|command|run|start`)

// listMethods are the methods of a folder that is open.
var listMethods = []string{"ReadDir", "Readdir", "Readdirnames"}

// opening is what a declaration says of the files it opens: its texts, and the
// functions by which it may come to one that none of them names, each with the
// folder that it names, "" where it names none.
type opening struct {
	texts []string
	lists map[string]string
}

// openers is the code of the tests with an older record, by what it says of the
// files that it opens; problem says why it cannot be read.
type openers struct {
	ix      *codeIndex
	units   map[*codeUnit]*opening
	byName  map[string][]string
	problem string
}

// openersOf reads the code that the tests of the packages can come to.
func (s *selection) openersOf(packages []string) *openers {
	o := &openers{units: map[*codeUnit]*opening{}, byName: map[string][]string{}}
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
	for _, c := range slices.Concat(s.in.Since, s.in.Changes) {
		o.ix.landed[c.Path] = true
	}
	for _, dir := range packages {
		o.ix.link(dir)
	}
	o.ix.resolve()
	return o
}

// read notes what the declaration that node holds says of the files it opens.
func (o *openers) read(f *codeFile, u *codeUnit, node ast.Node) {
	at := &opening{lists: map[string]string{}}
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
			if from := f.outside["."]; from != "" {
				at.calls(from, x.Name, "")
			}
		}
		return true
	})
	o.units[u] = at
}

// calls notes a function that a declaration names of the package from, "" for a
// method, where it may come by it to files that it does not name. folder is what a
// call of it names as its first argument.
func (at *opening) calls(from, name, folder string) {
	listed, known := lists[from]
	what := "may come to files that it does not name (" + from + "." + name + ")"
	switch {
	case from == "" && slices.Contains(listMethods, name):
		at.lists["reads a folder ("+name+")"] = ""
	case known && (listed == nil || slices.Contains(listed, name)):
		was, twice := at.lists[what]
		if twice && was != folder || from == "os/exec" || strings.HasPrefix(name, "Start") || strings.HasSuffix(name, "Exec") {
			folder = ""
		}
		at.lists[what] = folder
	case domain(from) && listsByName.MatchString(name):
		at.lists[what] = ""
	}
}

// begins reports whether the name of the file may be made of the text and more:
// what the text ends with is the beginning of the last element of the file's path.
func begins(text, file string) bool {
	last := text[strings.LastIndexByte(text, '/')+1:]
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

// openUnits are the declarations that may open a file, each with why: by
// themselves (may), or where code that is not as it was when the map was recorded
// leads to them (led: answered); and those that hold a text that the file's name
// begins with (heads), and one that it ends with (tails).
type openUnits struct{ may, led, heads, tails map[*codeUnit]string }

// opens returns the declarations that may open the file.
func (o *openers) opens(s *selection, file string) *openUnits {
	// tells are the files of the tree whose text holds the file's name.
	tells := map[string]string{}
	telling := func(name string) string {
		found, asked := tells[name]
		if !asked {
			for _, other := range o.byName[name] {
				if other != file && strings.Contains(string(s.in.Source.New(other)), path.Base(file)) {
					found = other
					break
				}
			}
			tells[name] = found
		}
		return found
	}
	f := &openUnits{may: map[*codeUnit]string{}, led: map[*codeUnit]string{}, heads: map[*codeUnit]string{}, tails: map[*codeUnit]string{}}
	for u, at := range o.units {
		why := ""
		for _, text := range at.texts {
			if strings.Contains(text, path.Base(file)) {
				why = "names " + path.Base(file)
				break
			}
			if begins(text, file) {
				f.heads[u] = strconv.Quote(showHoles(text))
			}
			if ends(text, file) {
				f.tails[u] = strconv.Quote(showHoles(text))
			}
			if other := telling(path.Base(text)); other != "" {
				why = "may name " + other + ", whose text holds its name"
			}
		}
		for _, what := range slices.Sorted(maps.Keys(at.lists)) {
			if folder := at.lists[what]; why == "" && (folder == "" || strings.HasPrefix(file, path.Join(u.dir, folder)+"/") || strings.ContainsAny(folder, "*?[") || path.IsAbs(folder) || path.Join(u.dir, folder) == ".") {
				why = what
			}
		}
		switch {
		case why == "":
		case !strings.HasPrefix(why, "names ") && o.answered(s, u, file):
			f.led[u] = why
		default:
			f.may[u] = why
		}
	}
	return f
}

// answered reports whether the records answer for a declaration that may come to a
// file that it does not name: it is as it was when the map was recorded, a test
// ran it, and none that did opened the file. What a declaration does that is no
// function every test of its binary shows, and what one of a test file does the
// tests that it is in.
func (o *openers) answered(s *selection, u *codeUnit, file string) bool {
	name := u.name
	switch {
	case u.anew():
		return false
	case u.test, u.kind == unitType, u.kind == unitConst:
		return true
	case u.kind == unitVar:
		name = VarsFunc
	}
	place, ok := s.ix.place[FuncKey(u.file, name)]
	if !ok {
		return u.kind == unitVar
	}
	ran := s.ix.byFunc[place]
	return len(ran) > 0 && !slices.ContainsFunc(ran, func(at int) bool { return s.opened(at, file) })
}

// opened reports whether the record of a test says that it opened the file: one
// that ran beside others may have opened nothing of it.
func (s *selection) opened(at int, file string) bool {
	return slices.Contains(s.ix.readers[file], at) && !slices.Contains(s.in.Map.Tests[at].ReadBeside, file)
}

// openReach is what each declaration can come to in one test binary, by its place:
// one of the units of each kind, and one that changed, or names one that did, and
// leads to one of led.
type openReach struct{ may, led, changed, heads, tails []*codeUnit }

func (o *openers) reach(dir string, units *openUnits) *openReach {
	r := &openReach{may: o.ix.reached(dir, units.may, false), led: o.ix.reached(dir, units.led, false), heads: o.ix.reached(dir, units.heads, false), tails: o.ix.reached(dir, units.tails, false)}
	changed := map[*codeUnit]string{}
	for _, u := range o.ix.units {
		if r.led[u.id] != nil && (u.anew() || slices.ContainsFunc(u.next, (*codeUnit).anew)) {
			changed[u] = "may lead there anew"
		}
	}
	r.changed = o.ix.reached(dir, changed, false)
	return r
}

// why says how code that starts at the roots may open the file; "" for no way.
func (r *openReach) why(roots []*codeUnit, units *openUnits) string {
	to := func(by []*codeUnit) *codeUnit {
		for _, u := range roots {
			if by[u.id] != nil {
				return by[u.id]
			}
		}
		return nil
	}
	is := func(u *codeUnit) string { return u.file + " " + u.name }
	const comes = "its code can come to "
	if u := to(r.may); u != nil {
		return comes + is(u) + ", which " + units.may[u]
	}
	if u := to(r.changed); u != nil {
		led := r.led[u.id]
		return comes + is(u) + ", which is not as it was when the map was recorded, or names what is not, and can come to " + is(led) + ", which " + units.led[led]
	}
	if head, tail := to(r.heads), to(r.tails); head != nil && tail != nil {
		return comes + is(head) + " and " + is(tail) + ", which may make its name of " + units.heads[head] + " and " + units.tails[tail]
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
	units, reaches := o.opens(s, file), map[string]*openReach{}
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
		return reaches[dir].why(roots, units)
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
