// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"maps"
	"path"
	"slices"
	"strings"
)

// reading is what the selections of one plan share: what one of them read of
// the map, the config, the two trees and the files that differ, and worked
// out from those alone. The levels of a plan are judged by one selection
// each, which differ in Input.Levels and in nothing else (judgeLevels), and
// one that has a file that asks for it has a second one of the files since the
// map's commit (readSince). They ask the same of the same files, and what they
// ask costs far more than what they pick: the first that asks reads, and the
// others take it from here.
//
// So nothing here may depend on a level, on what a selection picked, or on
// which of them asked first. What does is the selection's own: its picks and
// their reasons, its notes, and the names it followed already.
type reading struct {
	ix *index
	// head are the tests of the tree under test, by ID; held says of each
	// recorded test, by its place in the map, whether it is one of them, and
	// place is the place of each that is, by ID.
	head  map[string]bool
	held  []bool
	place map[string]int
	// undone is set where the change took back all that landed since the map's
	// commit (allBack).
	undone bool
	// The rest is as the fields of selection say.
	twice                         map[string]bool
	start                         *startState
	protos                        *protoSources
	dbs                           map[string]*dbState
	bodies                        map[string][2]*bodies
	structs, declared, interfaces map[string]map[string]bool
	clauses                       map[string]string
	pure                          map[string]pureDecls
	embedded                      map[string]*embedSource
	testDecls                     map[string]*testRefs
	builders                      map[string]*builderReach
	values                        map[string]map[string]bool
	// sqlc is what the configs of sqlc say, nil until a change asks (typed),
	// and landedIn the packages that may hold code of a landing that names a
	// key of a keyed file, nil until one asks (landed).
	sqlc     *sqlcState
	landedIn []string
	// stood is the code that was there before the change, as the exported
	// methods that types gain ask it (standing); and by true the code that was
	// there at the map's commit, as those of a landing do (sinceBase).
	stood map[bool]*standing
	// changes are what each Go file of the changes differs in (changeOf),
	// users what the files of a package name of a batch of changed names
	// (usersIn), and landings what a landing left in a file that the change
	// changed too (landedOf).
	changes  map[changeKey]kept[changeRead]
	users    map[usersKey]kept[[]fileUses]
	landings map[string]kept[landingRead]
	// grew says of each changed file of the task runner that a rule of every
	// test names whether its inputs only grew (onlyGrew).
	grew map[string]kept[bool]
	// answers are what else was asked of a changed file and does not depend
	// on a level (once).
	answers map[question]kept[any]
	// since is what the files since the map's commit reach (readSince), and
	// came the packages that came after it (cameSince), each nil until a
	// selection asked.
	since *sinceRead
	came  map[string]bool
	// behind is what stands behind each file that the rule common asked about
	// (behindOf), and imports what the Go files of each package import
	// (importsIn).
	behind  map[string]*behind
	imports map[string]workspaceImports
	// syntax keeps the Go files parsed last, and keySyntax those that were
	// read for the keys of a keyed file.
	syntax    *syntaxes
	keySyntax keySyntax
	// nameUses are the names of each database as a map of tests that used
	// them (usesOfNames), and dbReaches what each changed file of a database
	// reaches a test by (reachOf).
	nameUses  map[string]*nameUses
	dbReaches map[string]*dbReach
	// counted are the uses of each database that the server counted, as an
	// input of their own (countedUses).
	counted map[string]Input
	// oldCode is the code of the tests whose record is older than it
	// (codeOf), nil until one is asked about, and oldUses what each changed
	// file of a database can reach them by (usesNow).
	oldCode *oldCode
	oldUses map[string]map[int]string
	// openers is the code of the packages named by its key, by what it says of the
	// files it opens (openersOf), and oldOpens why the tests with an older record
	// may open each changed file of the task runner (opensNow), and start another
	// program, under "" (startsNow).
	openers  map[string]*openers
	oldOpens map[string]map[int]string
}

// newReading reads what every selection of in starts from: the map's index,
// the tests of the tree under test, and which files both a landing and the
// change changed.
func newReading(in Input) *reading {
	r := &reading{
		ix: newIndex(in.Map, in.Config), head: map[string]bool{}, held: make([]bool, len(in.Map.Tests)), place: map[string]int{}, twice: map[string]bool{},
		start: newStartState(), protos: &protoSources{}, syntax: &syntaxes{}, keySyntax: keySyntax{},
		dbs: map[string]*dbState{}, bodies: map[string][2]*bodies{},
		structs: map[string]map[string]bool{}, declared: map[string]map[string]bool{}, interfaces: map[string]map[string]bool{},
		clauses: map[string]string{}, pure: map[string]pureDecls{}, embedded: map[string]*embedSource{}, testDecls: map[string]*testRefs{},
		builders: map[string]*builderReach{}, values: map[string]map[string]bool{},
		changes: map[changeKey]kept[changeRead]{}, users: map[usersKey]kept[[]fileUses]{}, landings: map[string]kept[landingRead]{}, answers: map[question]kept[any]{},
		grew:     map[string]kept[bool]{},
		nameUses: map[string]*nameUses{}, dbReaches: map[string]*dbReach{}, oldUses: map[string]map[int]string{}, counted: map[string]Input{},
		openers: map[string]*openers{}, oldOpens: map[string]map[int]string{},
		behind: map[string]*behind{}, imports: map[string]workspaceImports{},
	}
	for dir, names := range in.Tests {
		for _, name := range names {
			r.head[dir+" "+name] = true
		}
	}
	for at, t := range in.Map.Tests {
		if id := t.ID(); r.head[id] {
			r.held[at], r.place[id] = true, at
		}
	}
	if _, ok := in.Source.(BaseSource); ok {
		since := map[string]bool{}
		for _, c := range in.Since {
			since[c.Path] = true
		}
		for _, c := range in.Changes {
			if since[c.Path] {
				r.twice[c.Path] = true
			}
		}
		r.undone = len(r.twice) == len(since) && allBack(in)
	}
	return r
}

// selection returns a new selection of in, which reads by r.
func (r *reading) selection(in Input) *selection {
	return &selection{
		in: in, read: r,
		ix: r.ix, head: r.head, held: r.held, place: r.place, twice: r.twice, start: r.start, protos: r.protos,
		dbs: r.dbs, bodies: r.bodies, structs: r.structs, declared: r.declared, clauses: r.clauses, interfaces: r.interfaces, pure: r.pure,
		embedded: r.embedded, testDecls: r.testDecls, builders: r.builders, values: r.values,
		picks: map[int]*Pick{}, spread: map[string]bool{}, reasons: map[int]map[string]bool{}, extra: map[string]*Pick{},
		codeReached: map[int]bool{}, dropped: map[int]bool{}, landings: map[string]*landing{}, testData: map[string]string{}, protoLeft: map[string]map[int]string{},
	}
}

// withoutProtos returns r for a selection in which no proto file answers for
// a descriptor and the Go files a build left are asked for nothing
// (protoSeers): what a changed file and the users of a name say then is read
// apart.
func (r *reading) withoutProtos() *reading {
	apart := *r
	apart.protos = &protoSources{read: true}
	apart.changes, apart.users, apart.answers = map[changeKey]kept[changeRead]{}, map[usersKey]kept[[]fileUses]{}, map[question]kept[any]{}
	return &apart
}

// kept is a reading that the selections of a plan share (keep): what it
// noted, and the files it asked landedOf of, in order, beside its value.
type kept[V any] struct {
	value        V
	notes, asked []string
}

// keep returns what read says of key. The first selection of the plan that
// asks reads, and the others are told the same, from table: nobody may change
// what it returns. What read noted, and the landings it came by, each
// selection notes for itself, as if it had read. read may pick nothing, and
// may not ask for a level.
func keep[K comparable, V any](s *selection, table map[K]kept[V], key K, read func() V) V {
	found, ok := table[key]
	if !ok {
		noted, outer := len(s.notes), s.asked
		s.asked = &found.asked
		found.value = read()
		s.asked = outer
		found.notes = slices.Clone(s.notes[noted:])
		table[key] = found
	}
	for _, note := range found.notes {
		s.note(note)
	}
	for _, file := range found.asked {
		s.landedOf(file)
	}
	return found.value
}

// note adds a note to those of the plan, once.
func (s *selection) note(text string) {
	if !slices.Contains(s.notes, text) {
		s.notes = append(s.notes, text)
	}
}

// question is what a selection asks of a changed file (once), named by what.
// The file is named with its status: one that the index lacks, but the map's
// commit and the working tree have, is listed twice, as gone and as new, and
// each of the two is judged. since tells apart the selection that judges the
// landings since the map's commit (sinceBase). Whatever else an answer depends
// on has to stand in what: the package that embeds a keyed file, or the version
// a file is compared from, where that is not the map's commit's.
type question struct {
	what  string
	of    Change
	since bool
}

// once returns what read says of a changed file, for every selection of the
// plan (keep); what names the question.
func once[T any](s *selection, what string, of Change, read func() T) T {
	return keep(s, s.read.answers, question{what: what, of: of, since: s.sinceBase}, func() any { return read() }).(T)
}

// fromBase names a question whose answer depends on which version a file is
// compared from: with base set the change's base's, else the map's commit's.
func fromBase(what string, base bool) string {
	if base {
		return what + " since the base"
	}
	return what
}

// changeKey names one reading of a changed Go file: with what the types of
// its package and the proto files say of its initialisers, or without
// (typed); and, for a file that both a landing and the change changed, of what
// landed in it since the map's commit alone (landed), or of what the change
// did to it since its base (own).
type changeKey struct {
	file               string
	typed, landed, own bool
}

// changeRead is what a changed Go file differs in, and what the proto files
// answered while its initialisers were judged.
type changeRead struct {
	change GoChange
	protos *protoAnswers
}

// changeOf returns what a changed Go file differs in (goChange). With typed
// set the types of its package and the proto files are asked about its
// initialisers, and protos says what the proto files answered.
func (s *selection) changeOf(c Change, typed bool) (change GoChange, protos *protoAnswers) {
	key := changeKey{file: c.Path, typed: typed, landed: s.sinceBase && s.twice[c.Path]}
	read := keep(s, s.read.changes, key, func() changeRead {
		answered := &protoAnswers{}
		if !typed {
			return changeRead{change: s.goChange(c, nil, nil), protos: answered}
		}
		dir := path.Dir(c.Path)
		return changeRead{change: s.goChange(c, s.resolverWithProtos(dir, true, answered), s.resolverWithProtos(dir, false, answered)), protos: answered}
	})
	return read.change, read.protos
}

// ownChange returns what a Go file that a landing changed too differs in since
// the change's base (diffGo), by the types of its package in the tree under
// test; nil for a test file.
func (s *selection) ownChange(file string, types *typeResolver) GoChange {
	return keep(s, s.read.changes, changeKey{file: file, typed: types != nil, own: true}, func() changeRead {
		return changeRead{change: diffGo(s.former(file)[1], s.in.Source.New(file), types, types, nil)}
	}).change
}

// fileUses is what a Go file of the tree under test names of a batch of
// changed names (findUses); ok is false for a file that does not parse, and
// protos what the proto files answered for the initialisers that name one.
type fileUses struct {
	file   string
	uses   Uses
	ok     bool
	protos *protoAnswers
}

// usersKey names what the files of the package user say of a batch of changed
// names (batch.asks).
type usersKey struct {
	user, batch string
	// left is set where the files that a build left are passed over
	// (selection.left).
	left bool
}

// asks names what a batch asks of a package: its own package, and the names
// and members to look for.
func (b batch) asks() string {
	return strings.Join([]string{b.dir, b.pkg, strings.Join(sortedKeys(b.names), " "), strings.Join(sortedKeys(b.members), " ")}, "\n")
}

// usersIn returns the Go files of the package user, its test files among them
// where the tree under test has tests of it, that hold one of the names or
// members at all, each with what of it names one. names and members are those
// of the batch b that user can read, and asks is b's (batch.asks).
func (s *selection) usersIn(user string, b batch, asks string, names, members map[string]bool) []fileUses {
	return keep(s, s.read.users, usersKey{user: user, batch: asks, left: s.left != nil}, func() []fileUses {
		files := s.in.Source.GoFiles(user)
		if len(s.in.Tests[user]) > 0 {
			files = append(files, s.in.Source.TestFiles(user)...)
		}
		var found []fileUses
		for _, file := range files {
			src := s.in.Source.New(file)
			if src == nil || s.left != nil && s.left(file) || !mentions(src, names, members) {
				continue
			}
			in := fileUses{file: file, protos: &protoAnswers{}}
			in.uses, in.ok = findUses(src, s.in.Config.ImportPath(b.dir), b.pkg, user == b.dir, names, members, s.structIn(b.dir, false), s.resolverWithProtos(user, false, in.protos))
			found = append(found, in)
		}
		return found
	})
}

// landingRead is what a landing left in a file of the change (landedOf), and
// what of the file is the landing's alone, for the selection's note.
type landingRead struct {
	landing *landing
	left    []string
}

// sinceRead is what the files since the map's commit reach, by a selection of
// their own (old). It is judged at every rule's widest level whatever the
// levels of the plan, so it is one for all of them. It depends on the
// selection it is made for in two things, which are the same at every level
// too (withhold): the tests that one reached by code, of which none may stand
// in for Seed, and the files of the change it judged apart from a landing.
type sinceRead struct {
	old     *selection
	reached map[int]bool
	landed  map[string]bool
}

// readSince returns what the files since the map's commit reach (stale), and
// selects it for the first selection of the plan alone (selectSince). landings
// are the files of the change that the selection judged apart from a landing
// (landedOf).
func (s *selection) readSince(changes []Change, landings map[string]*landing) *selection {
	landed := map[string]bool{}
	for file, l := range landings {
		if l != nil {
			landed[file] = true
		}
	}
	if r := s.read.since; r != nil && maps.Equal(r.reached, s.codeReached) && maps.Equal(r.landed, landed) {
		return r.old
	}
	r := &sinceRead{old: s.selectSince(changes, landings, false), reached: maps.Clone(s.codeReached), landed: landed}
	// Its picks, and what they say, are all that is asked of it from now on.
	r.old.spread, r.old.reasons = nil, nil
	s.read.since = r
	return r.old
}
