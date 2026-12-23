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
	// gains are the methods that these files seem to give to types.
	gains []gain
	// files are the Go files (readStanding), once read, and why says why they
	// cannot be told.
	files []*standingFile
	read  bool
	why   string
	// writers are the files that write a name, by the names looked for.
	writers map[string][]writer
	// texts are the files beside the Go ones that a template may be read
	// from, once collected; naming are the tests that may render one which
	// names a method after a dot, by the methods looked for.
	texts  []templateText
	naming map[string][]int
	// The rest is what the functions say that fill it: askedOutside,
	// gainerOf, kinOf, lookedUp and methodReaders.
	outside  *outsideAsks
	gainers  map[string]*gainer
	kin      map[string]*kin
	lookedUp map[string]string
	listers  *readerSet
}

// gain is a method that a file seems to have gained, of a type of the
// package in dir.
type gain struct{ dir, receiver, method string }

// writer is a standing file that writes a name, and how.
type writer struct {
	*standingFile
	how manner
}

// standing returns what the selection knows of the code that was there. No
// file is read for it.
func (s *selection) standing() *standing {
	if s.stood == nil {
		s.stood = &standing{
			changed: map[string]bool{}, landed: map[string]bool{},
			writers: map[string][]writer{}, naming: map[string][]int{}, gainers: map[string]*gainer{}, kin: map[string]*kin{},
		}
		for _, c := range s.in.Changes {
			s.stood.changed[c.Path] = true
		}
		for _, c := range s.in.Since {
			s.stood.landed[c.Path] = true
		}
	}
	return s.stood
}

// standingFile is a Go file of the workspace as code that was there before
// the change has it.
type standingFile struct {
	dir, path string
	src       []byte
	// known says that the change is known to have found the file so (found).
	known bool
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
			*f.read = readMethodAsks(file)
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
	paths := map[string]bool{}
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
			files = append(files, &standingFile{dir: path.Dir(file), path: file, src: src, known: known})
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

// seemGained returns the methods that the files of the change, and of the
// landings since the map's commit, seem to have gained since that commit, by
// the lines that start to declare one. They only say which names to look for
// in one scan.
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
		had := methods(s.in.Source.Old(c.Path))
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
	parts := wanted.parts()
	for _, f := range st.files {
		if parts != nil && !slices.ContainsFunc(parts, func(part []byte) bool { return bytes.Contains(f.src, part) }) {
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

// templateText is a file beside the Go ones that a template may be read from,
// as the change found it, and the tests that may render it.
type templateText struct {
	texts [][]byte
	tests []int
}

// renderers returns the tests whose binary links the templates and may hold a
// text that names a method after a dot, or that opened one.
func (s *selection) renderers(method string) []int {
	st := s.standing()
	if tests, read := st.naming[method]; read {
		return tests
	}
	if st.texts == nil {
		st.texts = s.templateTexts()
	}
	var wanted wantedNames
	names := []string{method}
	for _, g := range st.gains {
		names = append(names, g.method)
	}
	for _, name := range names {
		if _, read := st.naming[name]; !read {
			wanted.add(name)
			st.naming[name] = nil
			for _, w := range s.writersOf(name) {
				switch {
				case w.how&inText == 0:
				case strings.HasSuffix(w.path, "_test.go"):
					st.naming[name] = append(st.naming[name], s.rendering(s.testsIn(w.dir))...)
				default:
					st.naming[name] = append(st.naming[name], s.rendering(s.linking(w.dir))...)
				}
			}
		}
	}
	for _, t := range st.texts {
		named := map[string]bool{}
		for _, text := range t.texts {
			wordsAfterDots(text, func(word []byte) {
				if name, ok := wanted.find(word); ok {
					named[name] = true
				}
			})
		}
		for name := range named {
			st.naming[name] = append(st.naming[name], t.tests...)
		}
	}
	return st.naming[method]
}

// rendering returns those of the tests whose binary links the templates.
func (s *selection) rendering(tests []int) []int {
	return slices.DeleteFunc(slices.Clone(tests), func(at int) bool {
		return !s.ix.linked[s.in.Map.Tests[at].Package][templatePackage]
	})
}

// templateTexts returns the files that a package embeds, that a test opened,
// or that landed since the map's commit, of which no record says which test
// opens them now; never nil.
func (s *selection) templateTexts() []templateText {
	tests := map[string][]int{}
	for dir, pkg := range s.in.Map.Packages {
		for _, file := range pkg.Embeds {
			tests[file] = append(tests[file], s.rendering(s.linking(dir))...)
		}
	}
	all := make([]int, len(s.in.Map.Tests))
	for at := range all {
		all[at] = at
	}
	all = s.rendering(all)
	for _, at := range all {
		for _, file := range s.in.Map.Tests[at].Read {
			tests[file] = append(tests[file], at)
		}
	}
	for _, c := range s.in.Since {
		tests[c.Path] = all
	}
	texts := []templateText{}
	for file, by := range tests {
		if len(by) == 0 || strings.HasSuffix(file, "/") || strings.HasSuffix(file, ".go") {
			continue
		}
		if found, _ := s.found(file); len(found) > 0 {
			texts = append(texts, templateText{found, by})
		}
	}
	return texts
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
	// asMember is after the dot of a selector.
	asMember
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
}

func (w *wantedNames) add(name string) {
	if w.names == nil {
		w.names = map[string]string{}
	}
	w.names[name] = name
	w.lengths[name[0]] |= 1 << min(len(name), 63)
}

// parts returns texts of which a file that writes one of the names holds one:
// the names, but for those that hold another of them. It is nil for many
// names: to read the words of a file is quicker then than to look for each.
func (w *wantedNames) parts() [][]byte {
	if len(w.names) > 16 {
		return nil
	}
	var parts [][]byte
	for name := range w.names {
		held := false
		for other := range w.names {
			held = held || other != name && strings.Contains(name, other)
		}
		if !held {
			parts = append(parts, []byte(name))
		}
	}
	return parts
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
				if last == '.' {
					how |= asMember
				} else if next := afterBlanks(src[i:]); (fresh || last == '{' || last == ';') && (next == '(' || next == '/') {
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

// afterBlanks returns the first byte of a text that is no space, 0 for none.
func afterBlanks(src []byte) byte {
	for _, c := range src {
		if byteKinds[c] != blankByte {
			return c
		}
	}
	return 0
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
