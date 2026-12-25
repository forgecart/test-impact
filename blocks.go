// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"sort"
)

// The blocks of the map (format 3).
//
// A coverage profile says which blocks of a function a test executed, and
// the map of format 2 folded them into "it executed the function". Format 3
// keeps them: for each function where its blocks stand (FuncBlocks), and for
// each test which of them it executed (Test.Seen). A change inside a
// function's body then reaches a test only through a block the test
// executed (pickBlocks); every other rule of the selection reads the map as
// before, and a map without blocks is read as before in every rule.
//
// Where a block stands is kept in the function's own tokens, comments left
// out, counted from its first one: a function that moved in its file, or
// that a comment was written into, keeps its blocks, as the function rule
// keeps the function (DiffGo compares tokens too). FuncBlocks.Sum names the
// text the blocks are of. A function whose text at the map's commit is
// another one has no blocks the selection reads, and the function rule
// answers for it.
//
// Which blocks a change touches is read from the two versions of the
// function, statement by statement, not from the lines of a diff: a line
// can stand in no block and still decide who runs what follows it (an else
// added to an if reaches the tests that did NOT execute the if's body). The
// rule is in touched.

// FuncBlocks are the blocks of one function of Map.Funcs.
type FuncBlocks struct {
	// Sum names the text of the function the blocks are of: the start of
	// the SHA-256 of its tokens, as hex.
	Sum string `json:"sum"`
	// At are the blocks in the order of the function, two numbers each:
	// how many tokens after the end of the block before it the block
	// starts (after the function's first token, for the first block; less
	// than zero for a block that starts inside the one before), and how
	// many tokens it holds. Small numbers, which the map's compression
	// folds well; spans gives each block's first token and the one after
	// its last.
	At []int `json:"at"`
	// Seen are the sets of blocks tests executed, each once: a set is the
	// blocks' bits as hex, the block at place i of At being bit i%8 of byte
	// i/8. A test names its set by its place here (Test.Seen).
	Seen []string `json:"seen,omitempty"`
	// Sometimes is the set of the blocks a test was seen to execute in one
	// recording and not in another of the same text of the function
	// (Carry): a branch that a background pass or a wait took or did not.
	// A change that touches one of them is judged by the function, as a
	// change to a function executed only sometimes is by its package
	// (Map.Sometimes). Empty where no two recordings differed.
	Sometimes string `json:"sometimes,omitempty"`
}

// Layout is where the blocks of one function stand, as a recording hands it
// to Build: FuncBlocks without the tests' sets.
type Layout struct {
	Sum string
	At  []int
	// Sometimes is FuncBlocks.Sometimes.
	Sometimes string
}

// same reports whether two layouts are of the same text and the same blocks:
// only then does a set of one say anything of the other.
func (l Layout) same(other Layout) bool {
	if l.Sum != other.Sum || len(l.At) != len(other.At) {
		return false
	}
	for i, at := range l.At {
		if other.At[i] != at {
			return false
		}
	}
	return true
}

// spans returns the blocks of a layout's At as places among the function's
// tokens, two each: the block's first token and the one after its last.
func spans(at []int) []int {
	out := make([]int, 0, len(at))
	end := 0
	for i := 0; i+1 < len(at); i += 2 {
		start := end + at[i]
		end = start + at[i+1]
		out = append(out, start, end)
	}
	return out
}

// sumLength is the number of bytes of the hash FuncBlocks.Sum keeps.
const sumLength = 6

// sumOf names a function's text (its tokens, a space between two).
func sumOf(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:sumLength])
}

// setSize is the length of a set of n blocks as hex.
func setSize(n int) int { return 2 * ((n + 7) / 8) }

// validSet reports whether set is a set of n blocks.
func validSet(set string, n int) bool {
	if len(set) != setSize(n) {
		return false
	}
	_, err := hex.DecodeString(set)
	return err == nil
}

// setOf makes the set of the blocks marked in hit.
func setOf(hit []bool) string {
	bits := make([]byte, (len(hit)+7)/8)
	for i, on := range hit {
		if on {
			bits[i/8] |= 1 << (i % 8)
		}
	}
	return hex.EncodeToString(bits)
}

// joinSets returns the blocks of either set; "" (not known) when one of
// them is not known or they are of different layouts.
func joinSets(a, b string) string {
	if a == b {
		return a
	}
	x, err1 := hex.DecodeString(a)
	y, err2 := hex.DecodeString(b)
	if a == "" || b == "" || err1 != nil || err2 != nil || len(x) != len(y) {
		return ""
	}
	for i := range x {
		x[i] |= y[i]
	}
	return hex.EncodeToString(x)
}

// differing returns the blocks one of two sets of a layout holds and the
// other does not; "" when they hold the same.
func differing(a, b string) string {
	x, err1 := hex.DecodeString(a)
	y, err2 := hex.DecodeString(b)
	if a == b || err1 != nil || err2 != nil || len(x) != len(y) {
		return ""
	}
	for i := range x {
		x[i] ^= y[i]
	}
	return hex.EncodeToString(x)
}

// meets reports whether set holds one of the blocks marked in hit.
func meets(set string, hit []bool) bool {
	bits, err := hex.DecodeString(set)
	if err != nil {
		return true
	}
	for i, on := range hit {
		if on && i/8 < len(bits) && bits[i/8]&(1<<(i%8)) != 0 {
			return true
		}
	}
	return false
}

// seen returns the set of blocks the test executed of the function at place
// i of its Executed; "" when the map does not say.
func (m *Map) seen(t Test, i int) string {
	if i >= len(t.Seen) || t.Seen[i] < 0 || len(m.Blocks) == 0 {
		return ""
	}
	return m.Blocks[t.Executed[i]].Seen[t.Seen[i]]
}

// seenAt returns which of the sets of blocks of the function at place f of Funcs
// (FuncBlocks.Seen) is the one of the test at place test; -1 where the map does
// not say.
func (m *Map) seenAt(test, f int) int {
	t := m.Tests[test]
	if i, ok := slices.BinarySearch(t.Executed, f); ok && i < len(t.Seen) {
		return t.Seen[i]
	}
	return -1
}

// layouts returns the layout of every function the map holds blocks of, by
// the function's key.
func (m *Map) layouts() map[string]Layout {
	out := map[string]Layout{}
	for at, blocks := range m.Blocks {
		if blocks != nil {
			out[m.Funcs[at]] = Layout{Sum: blocks.Sum, At: blocks.At, Sometimes: blocks.Sometimes}
		}
	}
	return out
}

// checkBlocks holds what a map says of blocks to its own lists: Read refuses
// a map that names a block or a set it does not hold.
func (m *Map) checkBlocks() string {
	if len(m.Blocks) != 0 && len(m.Blocks) != len(m.Funcs) {
		return fmt.Sprintf("the map holds blocks of %d functions and %d functions", len(m.Blocks), len(m.Funcs))
	}
	for at, blocks := range m.Blocks {
		if blocks == nil {
			continue
		}
		if len(blocks.At)%2 != 0 {
			return fmt.Sprintf("the map's function %d has half a block", at)
		}
		for _, set := range blocks.Seen {
			if !validSet(set, len(blocks.At)/2) {
				return fmt.Sprintf("the map's function %d has a set that is not of its %d blocks", at, len(blocks.At)/2)
			}
		}
		if blocks.Sometimes != "" && !validSet(blocks.Sometimes, len(blocks.At)/2) {
			return fmt.Sprintf("the map's function %d marks blocks that are not of its %d", at, len(blocks.At)/2)
		}
	}
	tests := m.Tests
	if len(m.Holders) > 0 {
		tests = slices.Clone(m.Tests)
		for _, h := range m.Holders {
			tests = append(tests, h.record())
		}
	}
	for _, t := range tests {
		if len(t.Seen) != 0 && len(t.Seen) != len(t.Executed) {
			return fmt.Sprintf("the map's test %s names the blocks of %d functions and executed %d", t.ID(), len(t.Seen), len(t.Executed))
		}
		for i, set := range t.Seen {
			if set < 0 {
				continue
			}
			if len(m.Blocks) == 0 || m.Blocks[t.Executed[i]] == nil || set >= len(m.Blocks[t.Executed[i]].Seen) {
				return fmt.Sprintf("the map's test %s names set %d of function %d, which has none such", t.ID(), set, t.Executed[i])
			}
		}
	}
	return ""
}

// ---- the recording's side: from a profile's blocks to the map's

// lay reads the file's lines and tokens, once.
func (f *FileFuncs) lay() {
	if f.laid {
		return
	}
	f.laid = true
	f.lines = []int{0}
	for at, b := range f.src {
		if b == '\n' {
			f.lines = append(f.lines, at+1)
		}
	}
	f.tokens = scanTokens(f.src)
}

// offset turns a line and a column of a profile into a place in the file.
func (f *FileFuncs) offset(line, column int) (int, bool) {
	if line < 1 || line > len(f.lines) || column < 1 {
		return 0, false
	}
	at := f.lines[line-1] + column - 1
	return at, at <= len(f.src)
}

// spanOf returns the extent of the function of that name, when the file
// declares exactly one: two init functions of a file share a name, and
// neither's blocks can be told from the other's by it.
func (f *FileFuncs) spanOf(name string) (span, bool) {
	var found span
	count := 0
	for _, s := range f.spans {
		if s.name == name {
			found = s
			count++
		}
	}
	return found, count == 1
}

// Sum names the text of the file's function of that name (FuncBlocks.Sum);
// false for a name the file does not declare exactly once.
func (f *FileFuncs) Sum(name string) (string, bool) {
	s, ok := f.spanOf(name)
	if !ok {
		return "", false
	}
	f.lay()
	return sumOf(f.tokens.between(s.from, s.to)), true
}

// Place returns the function a block of a profile lies in and the tokens of
// that function the block spans, as FuncBlocks.At counts them. ok is false
// for a block outside every function (VarsFunc), of a function the file
// declares twice, or that does not lie in the function it starts in: such a
// function has no blocks in the map.
func (f *FileFuncs) Place(b Block) (name string, from, to int, ok bool) {
	name = f.At(b.Line, b.Column)
	s, ok := f.spanOf(name)
	if !ok {
		return name, 0, 0, false
	}
	f.lay()
	start, ok1 := f.offset(b.Line, b.Column)
	end, ok2 := f.offset(b.EndLine, b.EndColumn)
	if !ok1 || !ok2 || start < s.from || end < start || end > s.to {
		return name, 0, 0, false
	}
	first := sort.SearchInts(f.tokens.offsets, s.from)
	return name, sort.SearchInts(f.tokens.offsets, start) - first, sort.SearchInts(f.tokens.offsets, end) - first, true
}

// Profiles folds the coverage profiles of a recording's tests into what the
// map holds of each: the functions it executed and the blocks of each, and
// where the blocks of every function stand.
type Profiles struct {
	read  func(file string) []byte
	files map[string]*profiled
	known map[string]bool
}

// profiled is one Go file as the profiles show it.
type profiled struct {
	funcs *FileFuncs
	// refs are the file's blocks by where the profile says they stand.
	refs map[[4]int]blockRef
	// layouts are the blocks of each function; bad the functions a profile
	// showed a block of that cannot be placed, or that another profile did
	// not show: they have no blocks in the map.
	layouts map[string]Layout
	bad     map[string]bool
	listed  bool
}

// blockRef is one block: its function, and its place among the function's.
type blockRef struct {
	name   string
	at     int
	placed bool
}

// NewProfiles makes a Profiles; read returns a Go file of the tree the
// tests ran on by its path under the root, nil when it is not there.
func NewProfiles(read func(file string) []byte) *Profiles {
	return &Profiles{read: read, files: map[string]*profiled{}, known: map[string]bool{}}
}

// lay reads where the blocks of a file stand from the first profile that
// shows the file (blocks, every block of the file in that profile).
func (p *Profiles) lay(file string, blocks []Block) {
	f := &profiled{funcs: ParseFuncs(p.read(file)), refs: map[[4]int]blockRef{}, layouts: map[string]Layout{}, bad: map[string]bool{}}
	p.files[file] = f
	type placed struct {
		key      [4]int
		from, to int
	}
	byFunc := map[string][]placed{}
	for _, b := range blocks {
		key := [4]int{b.Line, b.Column, b.EndLine, b.EndColumn}
		if _, ok := f.refs[key]; ok {
			continue
		}
		name, from, to, ok := f.funcs.Place(b)
		f.refs[key] = blockRef{name: name}
		if !ok {
			f.bad[name] = true
			continue
		}
		byFunc[name] = append(byFunc[name], placed{key: key, from: from, to: to})
	}
	for name, list := range byFunc {
		sum, ok := f.funcs.Sum(name)
		if !ok || f.bad[name] {
			f.bad[name] = true
			continue
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].from != list[j].from {
				return list[i].from < list[j].from
			}
			return list[i].to < list[j].to
		})
		layout := Layout{Sum: sum}
		end := 0
		for i, b := range list {
			if i == 0 || b.from != list[i-1].from || b.to != list[i-1].to {
				layout.At = append(layout.At, b.from-end, b.to-b.from)
				end = b.to
			}
			f.refs[b.key] = blockRef{name: name, at: len(layout.At)/2 - 1, placed: true}
		}
		f.layouts[name] = layout
	}
}

// Add folds one test's profile (every block of it) into rec: the functions
// it shows executed (Recorded.Funcs) and the blocks of each (Recorded.Seen).
// With all set it also notes every function of the files the profile holds
// (Known).
func (p *Profiles) Add(blocks []Block, all bool, rec *Recorded) {
	// The files this profile is the first to show, each with its blocks.
	var first map[string][]Block
	for _, b := range blocks {
		if _, ok := p.files[b.File]; !ok {
			if first == nil {
				first = map[string][]Block{}
			}
			first[b.File] = append(first[b.File], b)
		}
	}
	for file, list := range first {
		p.lay(file, list)
	}
	executed := map[string][]bool{}
	var last *profiled
	lastFile := ""
	for _, b := range blocks {
		f := last
		if b.File != lastFile || f == nil {
			f = p.files[b.File]
			last, lastFile = f, b.File
		}
		if all && !f.listed {
			f.listed = true
			for _, name := range f.funcs.Names() {
				p.known[FuncKey(b.File, name)] = true
			}
		}
		ref, ok := f.refs[[4]int{b.Line, b.Column, b.EndLine, b.EndColumn}]
		if !ok {
			// A block the first profile of the file did not show: the
			// blocks of its function are not what the layout says.
			ref = blockRef{name: f.funcs.At(b.Line, b.Column)}
			f.bad[ref.name] = true
		}
		if !b.Executed {
			continue
		}
		key := FuncKey(b.File, ref.name)
		hit, had := executed[key]
		if !had {
			hit = make([]bool, len(f.layouts[ref.name].At)/2)
		}
		if ref.placed && ref.at < len(hit) {
			hit[ref.at] = true
		}
		executed[key] = hit
	}
	keys := make([]string, 0, len(executed))
	for key := range executed {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	rec.Funcs, rec.Seen = keys, make([]string, len(keys))
	for i, key := range keys {
		file, name := splitKey(key)
		if f := p.files[file]; !f.bad[name] && len(executed[key]) > 0 {
			rec.Seen[i] = setOf(executed[key])
		}
	}
}

// Known returns the keys of every function Add noted.
func (p *Profiles) Known() []string {
	keys := make([]string, 0, len(p.known))
	for key := range p.known {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// Layouts returns where the blocks of each function stand, by the
// function's key, for BuildBlocks.
func (p *Profiles) Layouts() map[string]Layout {
	out := map[string]Layout{}
	for file, f := range p.files {
		for name, layout := range f.layouts {
			if !f.bad[name] {
				out[FuncKey(file, name)] = layout
			}
		}
	}
	return out
}

// ---- the selection's side: which blocks a change touches

// bodies is one version of a Go file read for its functions' statements.
type bodies struct {
	fset   *token.FileSet
	file   *ast.File
	tokens tokens
}

// readBodies parses a version of a Go file; nil for one that is not there
// or does not parse.
func readBodies(src []byte) *bodies {
	if src == nil {
		return nil
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", src, parser.SkipObjectResolution)
	if err != nil || file == nil {
		return nil
	}
	return &bodies{fset: fset, file: file, tokens: scanTokens(src)}
}

// decl returns the declaration of the function of that name (FuncKey's
// name), nil unless the file declares exactly one.
func (b *bodies) decl(name string) *ast.FuncDecl {
	var found *ast.FuncDecl
	for _, d := range b.file.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && funcName(fn) == name {
			if found != nil {
				return nil
			}
			found = fn
		}
	}
	return found
}

// sum names the text of the function of that name (sumOf), "" where the file
// does not declare exactly one.
func (b *bodies) sum(name string) string {
	if b == nil {
		return ""
	}
	fn := b.decl(name)
	if fn == nil {
		return ""
	}
	return sumOf(b.text(fn.Pos(), fn.End()))
}

func (b *bodies) offset(pos token.Pos) int { return b.fset.Position(pos).Offset }

// text joins the tokens that start in [from, to).
func (b *bodies) text(from, to token.Pos) string {
	return b.tokens.between(b.offset(from), b.offset(to))
}

// jumps reports whether a function holds a label or a goto: with one,
// control reaches a statement without passing the one before it, and the
// rule of touched does not hold.
func jumps(fn *ast.FuncDecl) bool {
	found := false
	ast.Inspect(fn, func(n ast.Node) bool {
		switch s := n.(type) {
		case *ast.LabeledStmt:
			found = true
		case *ast.BranchStmt:
			found = found || s.Label != nil || s.Tok == token.GOTO
		}
		return !found
	})
	return found
}

// reach is the comparison of a function's two versions under way.
type reach struct {
	old, updated *bodies
	// first is the place of the function's first token among the old
	// file's.
	first  int
	blocks *FuncBlocks
	// spans are the blocks' places among the function's tokens (spans).
	spans []int
	// hit marks the blocks the change touches; whole is set when a
	// statement that changed stands in no block of the function, and the
	// function rule answers.
	hit   []bool
	whole bool
}

// touched returns the blocks of the function name, as the map holds them
// (blocks, of the old version), that a change of its body touches: a test
// that executed none of them executes in the new version, statement for
// statement, what it executed in the old. ok is false where blocks cannot
// say that, and the function rule answers: the map's blocks are of another
// text than the old version, a version does not declare the function
// exactly once, its signature changed, it holds a label or a goto, or a
// statement that changed stands in no block.
//
// The rule. The two bodies are compared list of statements by list of
// statements. A statement of the old list that went or changed, and one
// that came, is reached only by a test that reached the place it stands at:
// the start of the first old statement of the changed run, or for a run
// that only came the start of the statement after it (the one before it at
// a list's end). That place is touched: the blocks that hold its token are
// marked, and where no block holds it (a statement of an empty list, a
// brace) the enclosing statement's start stands for it, up to the function.
// A compound statement whose header is the same in both versions is not
// changed as a whole: its lists are compared in turn (the body of an if, a
// for, a case, of a function literal). One whose header changed, that
// gained or lost an else, or whose cases changed in number or in what they
// match, is: who enters which of its lists is no longer what the map saw,
// so the test that reached it is reached, whichever list it entered then.
func touched(old, updated *bodies, name string, blocks *FuncBlocks) (hit []bool, ok bool) {
	if old == nil || updated == nil || blocks == nil {
		return nil, false
	}
	was, is := old.decl(name), updated.decl(name)
	if was == nil || is == nil || was.Body == nil || is.Body == nil || jumps(was) || jumps(is) {
		return nil, false
	}
	if sumOf(old.text(was.Pos(), was.End())) != blocks.Sum {
		return nil, false
	}
	r := &reach{old: old, updated: updated, blocks: blocks, spans: spans(blocks.At), hit: make([]bool, len(blocks.At)/2)}
	r.first = sort.SearchInts(old.tokens.offsets, old.offset(was.Pos()))
	if !r.same(was.Pos(), was.Body.Lbrace, is.Pos(), is.Body.Lbrace) {
		return nil, false
	}
	r.list(was.Body.List, is.Body.List, nil, was.Body.Rbrace)
	if r.whole {
		return nil, false
	}
	for _, on := range r.hit {
		if on {
			return r.hit, true
		}
	}
	// The texts differ and no statement does (a semicolon written out):
	// nothing a block could answer for.
	return nil, false
}

// same reports whether the tokens of [from, to) of the old version are those
// of [from2, to2) of the new.
func (r *reach) same(from, to, from2, to2 token.Pos) bool {
	return r.old.text(from, to) == r.updated.text(from2, to2)
}

// touch marks the blocks that hold the first place of chain that stands in
// one; chain is a statement's start and those of the statements around it,
// the innermost first.
func (r *reach) touch(chain []token.Pos) {
	for _, pos := range chain {
		at := sort.SearchInts(r.old.tokens.offsets, r.old.offset(pos)) - r.first
		found := false
		for i := 0; i+1 < len(r.spans); i += 2 {
			if r.spans[i] <= at && at < r.spans[i+1] {
				r.hit[i/2] = true
				found = true
			}
		}
		if found {
			return
		}
	}
	r.whole = true
}

// inside returns chain with pos before it.
func inside(pos token.Pos, chain []token.Pos) []token.Pos {
	return append([]token.Pos{pos}, chain...)
}

// list compares two lists of statements. end is a place inside the old
// list's braces that stands for the list when it is empty; token.NoPos
// where there is none (a case).
func (r *reach) list(olds, news []ast.Stmt, chain []token.Pos, end token.Pos) {
	a, b := make([]string, len(olds)), make([]string, len(news))
	for i, s := range olds {
		a[i] = r.old.text(s.Pos(), s.End())
	}
	for i, s := range news {
		b[i] = r.updated.text(s.Pos(), s.End())
	}
	i0, j0 := 0, 0
	for _, match := range append(align(a, b), [2]int{len(a), len(b)}) {
		i, j := match[0], match[1]
		switch gone, came := i-i0, j-j0; {
		case gone == 0 && came == 0:
		case gone == came:
			// As many went as came: each is read as the change of the one
			// at its place.
			for k := range gone {
				r.stmt(olds[i0+k], news[j0+k], chain)
			}
		case gone > 0:
			r.touch(inside(olds[i0].Pos(), chain))
		case i < len(olds):
			r.touch(inside(olds[i].Pos(), chain))
		case len(olds) > 0:
			r.touch(inside(olds[len(olds)-1].Pos(), chain))
		case end.IsValid():
			r.touch(inside(end, chain))
		default:
			r.touch(chain)
		}
		i0, j0 = i+1, j+1
	}
}

// stmt compares a statement with the one that took its place.
func (r *reach) stmt(old, updated ast.Stmt, chain []token.Pos) {
	in := inside(old.Pos(), chain)
	done := false
	switch o := old.(type) {
	case *ast.BlockStmt:
		if n, ok := updated.(*ast.BlockStmt); ok {
			r.list(o.List, n.List, in, o.Rbrace)
			done = true
		}
	case *ast.IfStmt:
		if n, ok := updated.(*ast.IfStmt); ok {
			done = r.ifs(o, n, in)
		}
	case *ast.ForStmt:
		if n, ok := updated.(*ast.ForStmt); ok && r.around(o, n, o.Body.Lbrace, n.Body.Lbrace, in) {
			r.list(o.Body.List, n.Body.List, in, o.Body.Rbrace)
			done = true
		}
	case *ast.RangeStmt:
		if n, ok := updated.(*ast.RangeStmt); ok && r.around(o, n, o.Body.Lbrace, n.Body.Lbrace, in) {
			r.list(o.Body.List, n.Body.List, in, o.Body.Rbrace)
			done = true
		}
	case *ast.SwitchStmt:
		if n, ok := updated.(*ast.SwitchStmt); ok {
			done = r.clauses(o, n, o.Body, n.Body, in)
		}
	case *ast.TypeSwitchStmt:
		if n, ok := updated.(*ast.TypeSwitchStmt); ok {
			done = r.clauses(o, n, o.Body, n.Body, in)
		}
	case *ast.SelectStmt:
		if n, ok := updated.(*ast.SelectStmt); ok {
			done = r.clauses(o, n, o.Body, n.Body, in)
		}
	default:
		// A statement without lists of its own, but for the bodies of the
		// function literals it holds.
		done = len(literals(old, old.End())) > 0 && r.around(old, updated, old.End(), updated.End(), in)
	}
	if !done {
		r.touch(in)
	}
}

// ifs compares two if statements: the same header and the same kind of
// else (none, a block, another if), then their lists; false otherwise.
func (r *reach) ifs(o, n *ast.IfStmt, chain []token.Pos) bool {
	oBlock, oIsBlock := o.Else.(*ast.BlockStmt)
	nBlock, nIsBlock := n.Else.(*ast.BlockStmt)
	oIf, oIsIf := o.Else.(*ast.IfStmt)
	nIf, nIsIf := n.Else.(*ast.IfStmt)
	if (o.Else == nil) != (n.Else == nil) || oIsBlock != nIsBlock || oIsIf != nIsIf {
		return false
	}
	if !r.around(o, n, o.Body.Lbrace, n.Body.Lbrace, chain) {
		return false
	}
	r.list(o.Body.List, n.Body.List, chain, o.Body.Rbrace)
	switch {
	case oIsBlock:
		r.list(oBlock.List, nBlock.List, chain, oBlock.Rbrace)
	case oIsIf:
		if in := inside(oIf.Pos(), chain); !r.ifs(oIf, nIf, in) {
			r.touch(in)
		}
	}
	return true
}

// clauses compares two switch or select statements: the same header, as
// many clauses, each matching what it matched; then each clause's list.
func (r *reach) clauses(o, n ast.Stmt, oBody, nBody *ast.BlockStmt, chain []token.Pos) bool {
	if len(oBody.List) != len(nBody.List) {
		return false
	}
	for i := range oBody.List {
		switch oc := oBody.List[i].(type) {
		case *ast.CaseClause:
			nc, ok := nBody.List[i].(*ast.CaseClause)
			if !ok || !r.same(oc.Pos(), oc.Colon+1, nc.Pos(), nc.Colon+1) {
				return false
			}
		case *ast.CommClause:
			nc, ok := nBody.List[i].(*ast.CommClause)
			if !ok || !r.same(oc.Pos(), oc.Colon+1, nc.Pos(), nc.Colon+1) {
				return false
			}
		default:
			return false
		}
	}
	if !r.around(o, n, oBody.Lbrace, nBody.Lbrace, chain) {
		return false
	}
	for i := range oBody.List {
		switch oc := oBody.List[i].(type) {
		case *ast.CaseClause:
			r.list(oc.Body, nBody.List[i].(*ast.CaseClause).Body, chain, token.NoPos)
		case *ast.CommClause:
			r.list(oc.Body, nBody.List[i].(*ast.CommClause).Body, chain, token.NoPos)
		}
	}
	return true
}

// literals returns the function literals of a statement that start before
// to, those inside another one left out.
func literals(node ast.Node, to token.Pos) []*ast.FuncLit {
	var found []*ast.FuncLit
	ast.Inspect(node, func(n ast.Node) bool {
		if lit, ok := n.(*ast.FuncLit); ok {
			if lit.Pos() < to {
				found = append(found, lit)
			}
			return false
		}
		return true
	})
	return found
}

// around reports whether two statements are the same up to their places to
// and to2, the bodies of the function literals that start before those
// left out; it then compares those bodies as lists of their own: what a
// literal's body executes is executed by the test that calls it, and its
// blocks say which did.
func (r *reach) around(o, n ast.Node, to, to2 token.Pos, chain []token.Pos) bool {
	ol, nl := literals(o, to), literals(n, to2)
	if len(ol) != len(nl) {
		return false
	}
	from, from2 := o.Pos(), n.Pos()
	for i := range ol {
		if !r.same(from, ol[i].Body.Lbrace, from2, nl[i].Body.Lbrace) {
			return false
		}
		from, from2 = ol[i].Body.Rbrace, nl[i].Body.Rbrace
	}
	if !r.same(from, to, from2, to2) {
		return false
	}
	for i := range ol {
		r.list(ol[i].Body.List, nl[i].Body.List, chain, ol[i].Body.Rbrace)
	}
	return true
}

// alignLimit bounds the table align fills: beyond it two lists are read as
// sharing only what they start and end with.
const alignLimit = 1 << 22

// align pairs the entries two lists share, in order: a longest common
// subsequence, as places (i, j) with a[i] == b[j].
func align(a, b []string) [][2]int {
	var pairs [][2]int
	start := 0
	for start < len(a) && start < len(b) && a[start] == b[start] {
		pairs = append(pairs, [2]int{start, start})
		start++
	}
	endA, endB := len(a), len(b)
	for endA > start && endB > start && a[endA-1] == b[endB-1] {
		endA--
		endB--
	}
	n, m := endA-start, endB-start
	if n > 0 && m > 0 && n*m <= alignLimit {
		// length[i][j] is the longest common subsequence of a[start+i:endA]
		// and b[start+j:endB].
		length := make([][]int, n+1)
		for i := range length {
			length[i] = make([]int, m+1)
		}
		for i := n - 1; i >= 0; i-- {
			for j := m - 1; j >= 0; j-- {
				switch {
				case a[start+i] == b[start+j]:
					length[i][j] = length[i+1][j+1] + 1
				case length[i+1][j] >= length[i][j+1]:
					length[i][j] = length[i+1][j]
				default:
					length[i][j] = length[i][j+1]
				}
			}
		}
		for i, j := 0, 0; i < n && j < m; {
			switch {
			case a[start+i] == b[start+j]:
				pairs = append(pairs, [2]int{start + i, start + j})
				i++
				j++
			case length[i+1][j] >= length[i][j+1]:
				i++
			default:
				j++
			}
		}
	}
	for k := 0; endA+k < len(a); k++ {
		pairs = append(pairs, [2]int{endA + k, endB + k})
	}
	return pairs
}

// versions returns the two versions of a changed Go file, the map's and
// the tree's, read for their functions' statements once.
func (s *selection) versions(file string) [2]*bodies {
	versions, read := s.bodies[file]
	if !read {
		versions = [2]*bodies{readBodies(s.in.Source.Old(file)), readBodies(s.in.Source.New(file))}
		if s.bodies == nil {
			s.bodies = map[string][2]*bodies{}
		}
		s.bodies[file] = versions
	}
	return versions
}

// pickBlocks judges a function whose body changed by its blocks: it selects
// the tests that executed a block the change touches, and those of which
// the map does not say which blocks they executed. judged is false where
// the blocks cannot answer (touched), where the map holds none, for a
// function a test executes only sometimes, for a change that touches a
// block a test executes only sometimes (FuncBlocks.Sometimes), and for a
// selection that did not ask (Input.Blocks): the function rule then
// answers.
func (s *selection) pickBlocks(c Change, change GoChange, fn string) (picked, judged bool) {
	if !s.in.Blocks || change.File || len(s.in.Map.Blocks) == 0 {
		return false, false
	}
	at, ok := s.ix.place[FuncKey(c.Path, fn)]
	if !ok || s.ix.sometimes[at] || s.in.Map.Blocks[at] == nil {
		return false, false
	}
	blocks := s.in.Map.Blocks[at]
	versions := s.versions(c.Path)
	hit, ok := touched(versions[0], versions[1], fn, blocks)
	if !ok || (blocks.Sometimes != "" && meets(blocks.Sometimes, hit)) {
		return false, false
	}
	meet := make([]bool, len(blocks.Seen))
	for i, set := range blocks.Seen {
		meet[i] = meets(set, hit)
	}
	touchedBlocks, count := 0, 0
	for _, on := range hit {
		if on {
			touchedBlocks++
		}
	}
	// A test whose blocks the map does not say is judged by the function, as
	// where the map holds no blocks.
	common, whole := s.commonBlocks(at, hit), s.commonUseOf(at)
	for _, test := range s.ix.byFunc[at] {
		set := s.in.Map.seenAt(test, at)
		reached := false
		switch {
		case set < 0:
			reached = s.pickAs(test, "executed "+c.Path+" "+fn+", which changed, and the map does not say which of its blocks the test executed", whole)
		case meet[set]:
			reached = s.pickAs(test, "executed "+c.Path+" "+fn+", which changed in a block the test executed", common[set])
		}
		if reached {
			count++
		}
		picked = picked || reached
	}
	s.notes = append(s.notes, fmt.Sprintf("%s %s changed in %d of its %d blocks: %d of the %d tests that executed it executed one of those, or the map does not say which blocks they executed",
		c.Path, fn, touchedBlocks, len(hit), count, len(s.ix.byFunc[at])))
	return picked, true
}
