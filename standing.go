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
	"strings"
	"unicode/utf8"
)

// The code that was there before a change, as the rule of the exported
// methods that types gain asks it (methods.go). A generated file written
// anew gives a type hundreds of them, a landing gives them to hundreds of
// types, and each asks who of all the workspace writes its name. So nothing
// here is read twice: the files are read once, one scan of them finds the
// writers of every method that the changed files seem to have gained
// (gains), and one more those of the types. A name that they do not show is
// found by a scan of its own.

// standing is that code, and what was read from it so far.
type standing struct {
	// changed are the files of the change, and landed those that landed since
	// the map's commit.
	changed, landed map[string]bool
	// whys say of each exported method that a type gained why it is a change
	// of the type (methodGain).
	whys map[string]string
	// gains are the methods that these files seem to give to types.
	gains []gain
	// files are the Go files (readStanding), once read, and why says why they
	// cannot be told.
	files []*standingFile
	read  bool
	why   string
	// writers are the files that write a name, by the names looked for.
	writers map[string][]writer
	// naming are the tests that may render a template which names a method
	// after a dot, by the methods looked for, which are wanted (renderers);
	// openers those of which that hangs on a file that they opened, as long as
	// none was read for it (reads); and named the methods that such a file
	// names (mayRender).
	naming  map[string][]int
	wanted  wantedNames
	openers map[int]bool
	named   map[string][]string
	// The rest is what the functions say that fill it: askedOutside,
	// gainerOf, kinOf, lookedUp, listers (with mayList) and testedThere.
	outside  *outsideAsks
	gainers  map[string]*gainer
	kin      map[string]*kin
	lookedUp map[string]string
	listers  map[int]bool
	mayList  map[int]bool
	tested   map[string]bool
}

// gain is a method that a file seems to have gained, of a type of the
// package in dir.
type gain struct{ dir, receiver, method string }

// writer is a standing file that writes a name, and how.
type writer struct {
	*standingFile
	how manner
}

// standing returns what the selections of the plan know of the code that was
// there. No file is read for it.
func (s *selection) standing() *standing {
	st := s.read.stood[s.sinceBase]
	if st == nil {
		st = &standing{
			changed: map[string]bool{}, landed: map[string]bool{}, whys: map[string]string{},
			writers: map[string][]writer{}, naming: map[string][]int{}, gainers: map[string]*gainer{}, kin: map[string]*kin{}, tested: map[string]bool{},
		}
		for _, c := range s.in.Changes {
			st.changed[c.Path] = true
		}
		for _, c := range s.in.Since {
			st.landed[c.Path] = true
		}
		if s.read.stood == nil {
			s.read.stood = map[bool]*standing{}
		}
		s.read.stood[s.sinceBase] = st
	}
	return st
}

// standingFile is a Go file of the workspace as code that was there before
// the change has it.
type standingFile struct {
	dir, path string
	src       []byte
	// known says that the change is known to have found the file so (found).
	known bool
	// clause returns the name of a package of the workspace (typeResolver).
	clause func(importPath string) string
	// read is what asks returns, once it has read it; broken says that the
	// file does not parse.
	read   *methodAsks
	broken bool
	// paths are the import paths it imports, once read (names).
	paths []importSpec
	// unread says that its imports do not parse.
	unread bool
}

// asks returns what the file asks of the methods of a type; ok is false
// where it does not parse.
func (f *standingFile) asks() (asks *methodAsks, ok bool) {
	if f.read == nil {
		f.read = &methodAsks{}
		file, err := parser.ParseFile(token.NewFileSet(), "", f.src, 0)
		if f.broken = err != nil; !f.broken {
			*f.read = readMethodAsks(file, f.clause)
		}
	}
	return f.read, !f.broken
}

// mayName reports whether the file can name a type of the package in dir,
// which has that import path: it is of the package, or imports it.
func (f *standingFile) mayName(dir, importPath string) bool {
	if f.dir == dir {
		return true
	}
	if f.paths == nil && !f.unread {
		specs, ok := importSpecs(f.src)
		f.paths, f.unread = append([]importSpec{}, specs...), !ok
	}
	return f.unread || importsPath(f.paths, importPath)
}

// standingFiles returns the Go files that a test binary of the module may
// hold, as they were before the change (found): those of the packages the
// map knows, and of the packages that a file which landed since the map's
// commit brought to them by an import; test files where the package holds
// tests of the module. A file that a landing took away counts as well, as it
// was at the map's commit: a generator may write it from then on. why says
// why they cannot be told.
func (s *selection) standingFiles() (files []*standingFile, why string) {
	st := s.standing()
	if !st.read {
		st.read = true
		st.files, st.why = s.readStanding()
		st.gains = s.seemGained()
	}
	return st.files, st.why
}

// readStanding is standingFiles, read anew.
func (s *selection) readStanding() (files []*standingFile, why string) {
	linked := map[string]bool{}
	for dir := range s.in.Map.Packages {
		linked[dir] = true
	}
	built := func(file string) bool {
		return strings.HasSuffix(file, ".go") && linked[path.Dir(file)] && (!strings.HasSuffix(file, "_test.go") || len(s.in.Tests[path.Dir(file)]) > 0)
	}
	var queue []string
	for _, c := range s.in.Since {
		queue = append(queue, c.Path)
	}
	for ; len(queue) > 0; queue = queue[1:] {
		if !built(queue[0]) {
			continue
		}
		texts, _ := s.found(queue[0])
		for _, src := range texts {
			unknown, ok := s.in.Map.unknownImports(s.in.Config, src)
			if !ok {
				return nil, queue[0] + " does not parse"
			}
			for _, importPath := range unknown {
				// One of the workspace is read in the tree, unless it holds
				// no file of it, as of generated code.
				var brought []string
				dir, inside := s.in.Config.PackageDir(importPath)
				if inside {
					brought = s.in.Source.GoFiles(dir)
				}
				if len(brought) == 0 {
					return nil, "the map does not know the package " + importPath + ", which " + queue[0] + " imports"
				}
				if !linked[dir] {
					linked[dir] = true
					queue = append(queue, brought...)
				}
			}
		}
	}
	paths, clause := map[string]bool{}, s.resolver("", false).clause
	for dir := range linked {
		for _, file := range append(s.in.Source.GoFiles(dir), s.in.Source.TestFiles(dir)...) {
			paths[file] = true
		}
	}
	for _, c := range slices.Concat(s.in.Since, s.in.Changes) {
		paths[c.Path] = true
	}
	for _, file := range slices.Sorted(maps.Keys(paths)) {
		if !built(file) {
			continue
		}
		texts, known := s.found(file)
		if len(texts) == 0 && s.standing().landed[file] {
			if was := s.in.Source.Old(file); was != nil {
				texts, known = [][]byte{was}, false
			}
		}
		for _, src := range texts {
			files = append(files, &standingFile{dir: path.Dir(file), path: file, src: src, known: known, clause: clause})
		}
	}
	return files, ""
}

// found returns a file as the change found it (before), none where it was
// not there. Where a landing since the map's commit touched it too and the
// source does not read the base, the text may be the one under test or the
// one at the map's commit, and known is false.
func (s *selection) found(file string) (texts [][]byte, known bool) {
	st := s.standing()
	changed, landed := st.changed[file], st.landed[file]
	known = !changed || !landed || s.twice[file]
	switch {
	case !changed && !landed:
		texts = [][]byte{s.in.Source.New(file)}
	case known:
		texts = [][]byte{s.before(file)}
	default:
		texts = [][]byte{s.in.Source.New(file), s.in.Source.Old(file)}
	}
	return slices.DeleteFunc(texts, func(src []byte) bool { return src == nil }), known
}

// seemGained returns the methods that the change, or the landings where they
// are judged themselves (before), seem to give to types, by the lines that
// start to declare one. They only say which names to look for in one scan.
func (s *selection) seemGained() []gain {
	methods := func(src []byte) map[[2]string]bool {
		out := map[[2]string]bool{}
		for line := range bytes.Lines(src) {
			rest, ok := bytes.CutPrefix(line, []byte("func ("))
			if !ok {
				continue
			}
			receiver, rest, _ := bytes.Cut(rest, []byte(")"))
			receiver, _, _ = bytes.Cut(receiver, []byte("["))
			name := bytes.TrimLeft(rest, " ")
			out[[2]string{string(receiver[bytes.LastIndexAny(receiver, " *")+1:]), string(name[:wordEnd(name)])}] = true
		}
		return out
	}
	var gains []gain
	for _, c := range slices.Concat(s.in.Since, s.in.Changes) {
		if !strings.HasSuffix(c.Path, ".go") {
			continue
		}
		had := methods(s.before(c.Path))
		for method := range methods(s.in.Source.New(c.Path)) {
			if !had[method] && ast.IsExported(method[1]) {
				gains = append(gains, gain{path.Dir(c.Path), method[0], method[1]})
			}
		}
	}
	return gains
}

// writersOf returns the standing files that write a name. The first question
// for a method has the writers of every method found that the changed files
// seem to have gained, and the first for another name those of the types that
// gained them and of the names by which code lists methods: where code asks
// for the methods by their names, no other question comes.
func (s *selection) writersOf(name string) []writer {
	st := s.standing()
	if !st.lookedFor(name) {
		s.standingFiles()
		methods, others := []string{name}, append([]string{name}, listingNames...)
		for _, g := range st.gains {
			methods, others = append(methods, g.method), append(others, g.receiver)
		}
		if slices.Contains(methods[1:], name) {
			others = methods
		}
		st.look(others)
	}
	return st.writers[name]
}

// lookedFor reports whether the writers of a name were looked for.
func (st *standing) lookedFor(name string) bool {
	_, looked := st.writers[name]
	return looked
}

// look finds the files that write the names which were not looked for yet,
// in one scan of every file.
func (st *standing) look(names []string) {
	var wanted wantedNames
	for _, name := range names {
		if name != "" && !st.lookedFor(name) {
			wanted.add(name)
			st.writers[name] = nil
		}
	}
	if len(wanted.names) == 0 {
		return
	}
	for _, f := range st.files {
		if !wanted.mayStandIn(f.src) {
			continue
		}
		goWords(f.src, &wanted, func(name string, how manner) {
			of := st.writers[name]
			if last := len(of) - 1; last >= 0 && of[last].standingFile == f {
				of[last].how |= how
				return
			}
			st.writers[name] = append(of, writer{f, how})
		})
	}
}

// naming returns the standing files that may name a type of the package in
// dir: those whose code writes its name, of the files that can.
func (s *selection) naming(dir, name string) []*standingFile {
	importPath := s.in.Config.ImportPath(dir)
	var files []*standingFile
	for _, w := range s.writersOf(name) {
		if w.how&inCode != 0 && w.mayName(dir, importPath) {
			files = append(files, w.standingFile)
		}
	}
	return files
}

// renderers returns the tests that may render a template which names a method
// after a dot: those whose binary links the templates, and a package whose
// code or embedded files hold such a text; and every one that links the
// templates where a file that landed since the map's commit holds one, since
// no record says which test opens that now. A test that opened one is among
// them once it is read (reads).
func (s *selection) renderers(method string) []int {
	st := s.standing()
	if tests, looked := st.naming[method]; looked {
		return tests
	}
	// One pass over the files looks for every method that came, and for a
	// further one another does.
	st.openers, st.named = map[int]bool{}, map[string][]string{}
	st.naming[method] = nil
	for _, g := range st.gains {
		st.naming[g.method] = nil
	}
	for name := range st.naming {
		st.wanted.add(name)
		var tests []int
		for _, w := range s.writersOf(name) {
			switch {
			case w.how&inText == 0:
			case strings.HasSuffix(w.path, "_test.go"):
				tests = append(tests, s.testsIn(w.dir)...)
			default:
				tests = append(tests, s.linking(w.dir)...)
			}
		}
		st.naming[name] = s.rendering(tests)
	}
	for dir, pkg := range s.in.Map.Packages {
		if len(pkg.Embeds) > 0 {
			s.mayRender(s.rendering(s.linking(dir)), pkg.Embeds...)
		}
	}
	all := make([]int, len(s.in.Map.Tests))
	for at := range all {
		all[at] = at
	}
	all = s.rendering(all)
	for _, c := range s.in.Since {
		s.mayRender(all, c.Path)
	}
	for _, at := range all {
		if len(s.in.Map.Tests[at].Read) > 0 {
			st.openers[at] = true
		}
	}
	return st.naming[method]
}

// KeepingSource is a Source that keeps the files of the tree under test that
// it read, as several rules ask for the same Go files. One that a test opened
// may be large, and is asked for once: the selection has the source forget it.
type KeepingSource interface {
	Source
	// Drop forgets what New read of a file.
	Drop(file string)
}

// mayRender notes the tests as ones that may render a template of each of the
// files, for the methods that its text names after a dot, as the change found
// it. The Go files of the packages that the map knows are left out: what
// templates those hold stands in their strings (renderers).
func (s *selection) mayRender(tests []int, files ...string) {
	st := s.standing()
	for _, file := range files {
		if len(tests) == 0 || strings.HasSuffix(file, "/") {
			continue
		}
		names, read := st.named[file]
		if !read {
			if _, known := s.in.Map.Packages[path.Dir(file)]; !known || !strings.HasSuffix(file, ".go") {
				names = s.namedAfterDots(file)
			}
			st.named[file] = names
		}
		for _, name := range names {
			st.naming[name] = append(st.naming[name], tests...)
		}
	}
}

// namedAfterDots returns those of the methods looked for (wanted) that a file
// names after a dot, as the change found it. It is asked once, and the source
// need not keep the file.
func (s *selection) namedAfterDots(file string) (names []string) {
	wanted := &s.standing().wanted
	texts, _ := s.found(file)
	for _, text := range texts {
		if !wanted.mayStandIn(text) {
			continue
		}
		wordsAfterDots(text, func(word []byte) {
			if name, ok := wanted.find(word); ok && !slices.Contains(names, name) {
				names = append(names, name)
			}
		})
	}
	if source, keeps := s.in.Source.(KeepingSource); keeps {
		source.Drop(file)
	}
	return names
}

// reads reports whether a test is one of those that the picks are held to
// (within). For that it reads the files that the test opened, the first time
// that a change reaches it: a test may open every file of a repository.
func (s *selection) reads(at int) bool {
	st := s.standing()
	if st.openers[at] {
		delete(st.openers, at)
		s.mayRender([]int{at}, s.in.Map.Tests[at].Read...)
		for _, method := range s.within.methods {
			// Of the tests that may render one, this was noted last.
			if tests := st.naming[method]; len(tests) > 0 && tests[len(tests)-1] == at {
				s.within.tests[at] = true
			}
		}
	}
	return s.within.tests[at]
}

// rendering returns those of the tests whose binary links the templates.
func (s *selection) rendering(tests []int) []int {
	return slices.DeleteFunc(slices.Clone(tests), func(at int) bool {
		return !s.ix.linked[s.in.Map.Tests[at].Package][templatePackage]
	})
}

// ---- the words of a file

// manner is how a Go file writes a name.
type manner uint8

const (
	// inCode is anywhere in its code.
	inCode manner = 1 << iota
	// asHead is where a line or a statement starts, before a "(": so an
	// interface type writes a method, and so may a call be written.
	asHead
	// asMember is after the dot of a selector, and asCall there where the
	// member is called, but not as nobody calls reflect's Method or Methods
	// (called).
	asMember
	asCall
	// inText is right after a dot in a string literal.
	inText
)

// wantedNames is a set of names to find among the words of a text. By the first
// byte of a name, lengths holds a bit for each length of the names that start
// with it, the last one for all that are longer: nearly every word of a text
// is known by it to be none of them.
type wantedNames struct {
	names   map[string]string
	lengths [256]uint64
	// parts are what mayStandIn looks for, once it was asked.
	parts [][]byte
}

func (w *wantedNames) add(name string) {
	if w.names == nil {
		w.names = map[string]string{}
	}
	w.names[name], w.parts = name, nil
	w.lengths[name[0]] |= 1 << min(len(name), 63)
}

// mayStandIn reports whether a text may write one of the names. It looks for
// each of a few, but for those that hold another of them; of many it knows
// nothing, since the words of the text are read quicker than that.
func (w *wantedNames) mayStandIn(text []byte) bool {
	if len(w.names) > 16 {
		return true
	}
	if w.parts == nil {
		for name := range w.names {
			held := false
			for other := range w.names {
				held = held || other != name && strings.Contains(name, other)
			}
			if !held {
				w.parts = append(w.parts, []byte(name))
			}
		}
	}
	return slices.ContainsFunc(w.parts, func(part []byte) bool { return bytes.Contains(text, part) })
}

// find returns the name that a word is.
func (w *wantedNames) find(word []byte) (name string, ok bool) {
	if w.lengths[word[0]]>>min(len(word), 63)&1 == 0 {
		return "", false
	}
	name, ok = w.names[string(word)]
	return name, ok
}

// The kinds of the bytes of a Go file, as goWords reads them.
const (
	otherByte = iota
	wordByteKind
	blankByte
	lineByte
	quoteByte
	slashByte
	dotByte
)

// byteKinds says the kind of each byte. One that is no ASCII is part of a
// word: outside its strings and comments a Go file holds none but in names.
var byteKinds = func() (kinds [256]uint8) {
	for c := range kinds {
		if c >= utf8.RuneSelf || c == '_' || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' {
			kinds[c] = wordByteKind
		}
	}
	kinds[' '], kinds['\t'], kinds['\r'] = blankByte, blankByte, blankByte
	kinds['\n'] = lineByte
	kinds['"'], kinds['\''], kinds['`'] = quoteByte, quoteByte, quoteByte
	kinds['/'], kinds['.'] = slashByte, dotByte
	return kinds
}()

// goWords calls see for each place where a Go file writes one of the names
// in its code, or right after a dot in a string, and says how. It passes by
// the comments. It is what a parse of the file would say (methodAsks), at a
// fraction of the time, but for asHead, which a parse has to confirm.
func goWords(src []byte, names *wantedNames, see func(name string, how manner)) {
	inString := func(word []byte) {
		if name, ok := names.find(word); ok {
			see(name, inText)
		}
	}
	// last is the byte of code before, spaces, ends of lines and comments
	// left out, and fresh says that a line started since.
	last, fresh := byte(0), true
	for i := 0; i < len(src); {
		c := src[i]
		switch byteKinds[c] {
		case blankByte:
			i++
			continue
		case lineByte:
			i++
			fresh = true
			continue
		case wordByteKind:
			start := i
			for i++; i < len(src) && byteKinds[src[i]] == wordByteKind; i++ {
			}
			if name, ok := names.find(src[start:i]); ok {
				how := inCode
				switch {
				case last == '.' && called(src[i:]):
					how |= asMember | asCall
				case last == '.':
					how |= asMember
				case (fresh || last == '{' || last == ';') && startsCall(src[i:]):
					how |= asHead
				}
				see(name, how)
			}
		case quoteByte:
			end := i + 1
			if c == '`' {
				if n := bytes.IndexByte(src[end:], c); n >= 0 {
					end += n
				} else {
					end = len(src)
				}
			} else {
				for ; end < len(src) && src[end] != c && src[end] != '\n'; end++ {
					if src[end] == '\\' {
						end++
					}
				}
				end = min(end, len(src))
			}
			if c != '\'' {
				wordsAfterDots(src[i+1:end], inString)
			}
			i = end
			if end < len(src) && src[end] == c {
				i++
			}
		case slashByte:
			rest := src[i:]
			if bytes.HasPrefix(rest, []byte("//")) {
				if n := bytes.IndexByte(rest, '\n'); n >= 0 {
					i += n
				} else {
					i = len(src)
				}
				continue
			}
			if bytes.HasPrefix(rest, []byte("/*")) {
				end := len(rest)
				if n := bytes.Index(rest[2:], []byte("*/")); n >= 0 {
					end = n + 4
				}
				fresh = fresh || bytes.IndexByte(rest[:end], '\n') >= 0
				i += end
				continue
			}
			i++
		case dotByte:
			i++
			if bytes.HasPrefix(src[i:], []byte("..")) {
				// The dots before the type of a parameter that takes many.
				i += 2
				c = 0
			}
		default:
			i++
		}
		last, fresh = c, false
	}
}

// startsCall reports whether a text starts with what a function takes, behind
// spaces or, it may be, a comment.
func startsCall(src []byte) bool {
	src = bytes.TrimLeft(src, " \t\r")
	return bytes.HasPrefix(src, []byte("(")) || bytes.HasPrefix(src, []byte("/*"))
}

// called reports whether a text starts with the rest of a call, but for one
// that takes nothing and has a dot behind it: reflect's Method takes a number,
// and its Methods returns a function, which has no member and is of one type.
func called(src []byte) bool {
	rest, empty := bytes.CutPrefix(bytes.TrimLeft(src, " \t\r"), []byte("()"))
	return !(empty && bytes.HasPrefix(rest, []byte("."))) && startsCall(src)
}

// wordsAfterDots calls see for each word that stands right after a dot in a
// text, as the name of a method does in the text of a template.
func wordsAfterDots(text []byte, see func(word []byte)) {
	for {
		dot := bytes.IndexByte(text, '.')
		if dot < 0 {
			return
		}
		text = text[dot+1:]
		if end := wordEnd(text); end > 0 {
			see(text[:end])
		}
	}
}

// wordEnd returns the length of the word that a text starts with.
func wordEnd(text []byte) int {
	for i := 0; i < len(text); {
		if c := text[i]; c < utf8.RuneSelf {
			if byteKinds[c] != wordByteKind {
				return i
			}
			i++
			continue
		}
		r, size := utf8.DecodeRune(text[i:])
		if !nameRune(r) {
			return i
		}
		i += size
	}
	return len(text)
}
