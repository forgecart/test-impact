// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"cmp"
	"encoding/json"
	"go/ast"
	"go/token"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Keyed embedded files. A package that embeds a directory of data often
// embeds many files of one shape: a JSON object whose keys the code names,
// such as the texts of messages by their identifier or the declarations of
// errors by their code, one file for each part of the program. One reader
// reads them all (the //go:embed rule), and most tests execute it, while a
// test can only see the value of a key that it asks for, and whether the
// file has it. Where the config lists the file (KeyedEmbed), a key whose
// value changed, one that came and one that went reach, among the tests that
// executed a reader of the variable, only those that may have asked for the
// key:
//
//   - the tests of the embedding package itself, which hold the files to
//     their rules: a file the reader refuses fails every test that reads
//     it, and these first (unheld);
//   - the tests that executed a function whose body names the key: as a
//     string literal, as a string constant whose value it is, the
//     function's own or a package's, as a sum of such, or as a
//     package-level variable whose initialiser names it. Constants and
//     variables are followed from one to another, through the workspace's
//     packages that the file imports, in every build; a function literal of
//     such a variable is its file's VarsFunc. A function of the tree that
//     the map does not hold stands for every function of its package,
//     unless the change itself adds it (addedHere), and so does one a test
//     executes in one run and not in another (markFunc);
//   - where an init function names the key, or an initialiser that calls, or
//     a function of a package of which the map holds none, every test whose
//     binary links the package;
//   - the tests that executed one of KeyedEmbed.Every: the functions that
//     read, list or count every key, hand on the file as it is, or read a
//     key named in a way that this rule does not follow. They are reached
//     where no key changed too, but the order of the keys or the space
//     between them;
//   - the tests of a package whose test files name the key, the same way;
//   - where code that came after the map's commit names the key, a package
//     or a function that a landing brought, the tests whose record is older
//     than the code they run (namedSince) and that may run that code (mayRun)
//     or start another program now (startsNow); where a key came or went, or a
//     landing changed the file too, the tests with an older record that
//     executed a reader and may ask for it (keysSince).
//
// What named a key that went may have gone with it: the functions and the
// test files are read for it at the map's commit too.
//
// A file that came brings all of its keys, and its name beside them. A test
// that looked for it in vain asked for it by that name: a text that is a part
// of the file's path and holds a word of its name, such as "codes/orders.json"
// or "orders", counts as a key that came (keyNames.sought). A function that hands
// on the names of the files, or says how many there are, is for the config to
// name in Every, as one that lists the keys.
//
// The keys are those of the file's outermost object, and a value may be any
// JSON: whatever differs in it is the change of its key. A function whose
// result depends on keys that neither it nor its caller names, by their
// number or place, by what their values hold or by a value that refers to
// another key, is for the config to name in Every: the source does not tell
// it from one that reads the key it is handed. So is one that names a key by
// a constant of a package outside the workspace, by a number made a text, or
// in a struct tag: nothing of these is read.
//
// Every test that executed a reader is picked instead, as the //go:embed
// rule picks, when the file is not a JSON object at the map's commit or in
// the tree under test, or gives a key twice (which of its values counts is
// the reader's own affair); when nothing is known to hold the file to the
// reader's rules (unheld); when the map holds the package of a function of
// Every and not the function; when a Go file that has to be read does not
// parse; and when a file that came brought its directory, whose name a function
// that lists the directories hands on (heldBeside). A file that went is not
// judged by its keys, but as any embedded file is (pickEmbedded): a pattern
// that names it no longer builds.

// KeyedEmbed is a set of embedded files whose keys the code names
// (keyedEmbeds of the config).
type KeyedEmbed struct {
	// Paths are the patterns of the files.
	Paths []string
	// Every are the keys of the functions that read, list or count every
	// key of a file, hand on the file as it is, pick keys by what their
	// values hold, read a key that the code makes at run time or names
	// in a way that is not followed, or hand on the names of the files or
	// how many there are.
	Every []string
	// Why says what the files are, and why a test sees no more of them
	// than the keys it asks for, for the reasons of the picks.
	Why string
}

// keyReach is what a changed keyed file reaches: the tests that may have
// asked for one of its changed keys, each with the first reason found.
type keyReach struct {
	// tests are the places of the tests, with their reason. spread are
	// those that may ask for one only because a test executes the function
	// that does in one run and not in another (RuleSometimes).
	tests, spread map[int]string
	// moved says that a key came or went, or the file came, and landed that a
	// landing changed the file too, whose keys the change does not answer for;
	// left are then the tests that executed a reader and that no changed key is
	// seen to reach (keysSince).
	moved, landed bool
	left          map[int]bool
	// keeps says that the change takes no key away from what its base has in the
	// file; false where no source reads the base.
	keeps bool
	// entry is the config's entry of the file, and names finds what names a
	// changed key in the tree under test.
	entry *KeyedEmbed
	names *keyNames
	// problem says why the file's keys cannot be followed; "" where they
	// can.
	problem string
}

// keyedOf returns what the changed file c, which the package in dir
// embeds, reaches by its keys; nil where the config lists no such file.
func (s *selection) keyedOf(dir string, c Change) *keyReach {
	entry := s.keyedEntry(c.Path)
	if entry == nil {
		return nil
	}
	// Two packages may embed one file: the tests that hold it to its rules
	// are each package's own.
	key := dir + " " + c.Path
	if r, ok := s.keyed[key]; ok {
		return r
	}
	if s.keyed == nil {
		s.keyed = map[string]*keyReach{}
	}
	// What the file reaches is one for every level. Which tests no changed
	// key reaches is noted as each selection picks (pickReaders).
	r := *once(s, "keys of "+dir, c, func() *keyReach { return s.readKeyReach(dir, c, entry) })
	r.left = map[int]bool{}
	s.keyed[key] = &r
	return &r
}

// keyedEntry returns the config's entry of a file that it lists as keyed, nil
// for any other.
func (s *selection) keyedEntry(file string) *KeyedEmbed {
	if s.in.Config == nil {
		return nil
	}
	for i := range s.in.Config.KeyedEmbeds {
		if anyMatches(s.in.Config.KeyedEmbeds[i].Paths, file) {
			return &s.in.Config.KeyedEmbeds[i]
		}
	}
	return nil
}

// readKeyReach reads the keys that differ between the change's base and the
// tree under test (a key whose value changed, one that came and one that
// went), and the tests that may have asked for them. The base is the map's
// commit's version, unless a landing changed the file since: a key that the
// change left as the base has it is that landing's then. Its gate judged it,
// and it marks the records older than their code (selectSince), for which the
// file is compared from the map's commit to the base. A tree that did not have
// the file has no key of it; where the base did not, its name came with its keys.
func (s *selection) readKeyReach(dir string, c Change, entry *KeyedEmbed) *keyReach {
	keysOf := func(body []byte) (map[string][]byte, string) {
		if body == nil && c.Status == 'A' {
			return map[string][]byte{}, ""
		}
		return objectKeys(body)
	}
	was := s.in.Source.Old(c.Path)
	before, problem := keysOf(was)
	if problem != "" {
		return &keyReach{problem: "it " + problem + " at the map's commit"}
	}
	if s.twice[c.Path] {
		was = s.before(c.Path)
		if before, problem = keysOf(was); problem != "" {
			return &keyReach{problem: "it " + problem + " at the change's base"}
		}
	}
	fileCame := was == nil
	if fileCame && !s.heldBeside(dir, c.Path) {
		return &keyReach{problem: "it came with its directory, whose name a function may hand on"}
	}
	after, problem := objectKeys(s.judged(c.Path))
	if problem != "" {
		return &keyReach{problem: "it " + problem + " in the tree under test"}
	}
	for _, key := range entry.Every {
		// A map that holds the package's functions and not this one was
		// recorded before it came, moved or was renamed. One that holds
		// none of them is of tests that can execute none.
		file, _ := splitKey(key)
		if _, ok := s.ix.place[key]; !ok && len(s.ix.byDir[path.Dir(file)]) > 0 {
			return &keyReach{problem: "the map does not hold " + show(key) + ", which reads every key"}
		}
	}
	changed, went, came := map[string]bool{}, map[string]bool{}, fileCame
	for k, v := range before {
		now, kept := after[k]
		if !kept {
			went[k] = true
		}
		// One that went has no value now.
		if !bytes.Equal(v, now) {
			changed[k] = true
		}
	}
	for k := range after {
		if _, had := before[k]; !had {
			changed[k], came = true, true
		}
	}
	now := s.namesOf(changed, false)
	if fileCame {
		now.cameTo(strings.TrimPrefix(c.Path, dir+"/"))
	}
	r := &keyReach{tests: map[int]string{}, spread: map[int]string{}, moved: came || len(went) > 0, landed: s.againstBase(c.Path), entry: entry, names: now}
	byPackage := map[string][]int{}
	for at, t := range s.in.Map.Tests {
		byPackage[t.Package] = append(byPackage[t.Package], at)
	}
	_, based := s.in.Source.(BaseSource)
	r.keeps = based && len(went) == 0
	r.mark(byPackage[dir], "is a test of "+dir+", which holds the files to its rules")
	now.testFiles(byPackage, r)
	// A function of Every is asked where no key changed too: one that
	// hands on the file as it is hands on the order of its keys and the
	// space between them.
	for _, key := range entry.Every {
		s.markFunc(r, key, entry.readsEvery())
	}
	now.functions(r)
	// What named a key that went may have gone with it: the constant that
	// held it, the function that named the constant.
	gone := s.namesOf(went, true)
	gone.testFiles(byPackage, r)
	gone.functions(r)
	for _, k := range []*keyNames{now, gone} {
		if k.problem != "" {
			return &keyReach{problem: k.problem}
		}
	}
	return r
}

// heldBeside reports whether the change's base has a file that the package in dir
// embedded from the directory of the given one, or from one below it, when the map
// was recorded.
func (s *selection) heldBeside(dir, file string) bool {
	in := path.Dir(file) + "/"
	return slices.ContainsFunc(s.in.Map.Packages[dir].Embeds, func(embedded string) bool {
		return strings.HasPrefix(embedded, in) && s.before(embedded) != nil
	})
}

// readsEvery words, for a reason, what a function of Every does.
func (e *KeyedEmbed) readsEvery() string { return "can read every key (" + e.Why + ")" }

// mark notes that the tests may have asked for a changed key, and why.
func (r *keyReach) mark(tests []int, why string) { firstReason(r.tests, tests, why) }

// firstReason gives each of the tests that has none yet the reason why.
func firstReason(reasons map[int]string, tests []int, why string) {
	for _, at := range tests {
		if _, ok := reasons[at]; !ok {
			reasons[at] = why
		}
	}
}

// markFunc marks the tests that may execute the function key, which asks
// for a changed key as asks says it: those that executed it when recorded;
// every test that executed its package, where the map does not hold it and,
// apart (keyReach.spread), where a test executes it in one run and not in
// another; every test whose binary links its package, where the map holds
// no function of that at all; and those that lost a function of its package
// (Test.Lost), of which this may be the new name, apart too where a test
// executed that one only sometimes (Test.LostSometimes).
func (s *selection) markFunc(r *keyReach, key, asks string) {
	file, _ := splitKey(key)
	dir := path.Dir(file)
	at, held := s.ix.place[key]
	switch {
	case held:
		r.mark(s.ix.byFunc[at], "executed "+show(key)+", which "+asks)
		if s.ix.sometimes[at] {
			firstReason(r.spread, s.funcsTests(s.ix.byDir[dir]), "executed the package "+dir+", and "+show(key)+", which a test executes in one run and not in another, "+asks)
		}
	case len(s.ix.byDir[dir]) > 0:
		r.mark(s.funcsTests(s.ix.byDir[dir]), "executed the package "+dir+", whose "+show(key)+", which the map does not hold, "+asks)
	default:
		r.mark(s.ix.linkers[dir], "links "+dir+", whose "+show(key)+", which the map does not hold, "+asks)
	}
	for _, at := range s.ix.lost[dir] {
		reasons := r.tests
		if !s.in.Map.Tests[at].lostForSure(dir) {
			reasons = r.spread
		}
		firstReason(reasons, []int{at}, "executed a function of "+dir+" the tree no longer has under that name, which may be "+show(key)+" now, which "+asks)
	}
}

// unfollowed says why the tests that executed the function reader of the
// package in dir cannot be told apart by the keys of a file it reads
// (keyed); "" where they can, and where the config lists no such file.
func (s *selection) unfollowed(dir, reader string, keyed *keyReach) string {
	switch {
	case keyed == nil:
		return ""
	case keyed.problem != "":
		return keyed.problem
	}
	return s.unheld(dir, reader, keyed)
}

// unheld says why nothing is known to hold the files the package in dir
// embeds to the rules of the function reader, one that can read them; ""
// where something is, or where every test that executed the reader is
// reached all the same (KeyedEmbed.Every). A file the reader refuses, for a
// value that breaks its rules or for two keys that do not agree, fails
// every test that executed the reader, whichever key it asks for: only
// where a test of the package itself executes the reader, and so fails
// first, may the others be left to the keys they name.
//
// The map says what the tests of the module planned executed; a reader that
// a test executes in one run and not in another (Map.Sometimes) may be one
// the package's own test comes to only sometimes. Of a package of another
// module the map holds no test: that module's own plan picks them, and here
// the package's source says whether one of them comes to the reader, by
// name (testNames).
func (s *selection) unheld(dir, reader string, keyed *keyReach) string {
	if slices.Contains(keyed.entry.Every, reader) {
		return ""
	}
	if len(s.in.Tests[dir]) == 0 {
		if s.testNames(dir, reader) {
			return ""
		}
		return "the map holds no test of " + dir + ", and no test in its test files names it, which would hold the file to its rules"
	}
	place := s.ix.place[reader]
	if s.ix.sometimes[place] {
		return "a test executes it in one run and not in another, and no test of " + dir + " is known to execute it in every run, which would hold the file to its rules"
	}
	for _, at := range s.ix.byFunc[place] {
		if t := s.in.Map.Tests[at]; t.Package == dir && t.Passed && !t.Skipped && s.head[t.ID()] {
			return ""
		}
	}
	return "no test of " + dir + " executed it when recorded, which would hold the file to its rules"
}

// testNames reports whether a test of the package in dir, of those the
// gate's build holds, names the function reader of the package, directly
// or through other declarations of the package and of its test files.
func (s *selection) testNames(dir, reader string) bool {
	src := s.in.Source
	tests := src.TestFiles(dir)
	refs := newTestRefs()
	for _, file := range slices.Concat(src.GoFiles(dir), tests) {
		if parsed, ok := parseForEmbeds(file, src.New(file)); ok {
			for _, decl := range parsed.file.Decls {
				refs.add(file, decl, initScope{})
			}
		}
	}
	refs.index()
	_, fn := splitKey(reader)
	reach := refs.reach([]changedDecl{{key: fn, triggers: []string{fn[strings.LastIndexByte(fn, '.')+1:]}}})
	for _, file := range tests {
		body := src.New(file)
		if !s.in.Config.Built(file, body) {
			continue
		}
		for _, name := range TestsOf(body) {
			for _, at := range refs.byName[name] {
				if _, ok := reach.next[at]; ok && refs.decls[at].test {
					return true
				}
			}
		}
	}
	return false
}

// testFiles marks the tests of each package with recorded tests one of
// whose test files names a key.
func (k *keyNames) testFiles(byPackage map[string][]int, r *keyReach) {
	if len(k.keys) == 0 && k.file == "" {
		return
	}
	for _, p := range slices.Sorted(maps.Keys(byPackage)) {
		d := k.dir(p, true)
		for _, f := range d.files {
			if !f.test {
				continue
			}
			if key, _, ok := k.namedIn(d, f, f.file); ok {
				r.mark(byPackage[p], "a test file of its package, "+f.path+", "+k.names()+key)
				break
			}
		}
	}
}

// functions marks the tests that may execute a function that names a key,
// or whose binary runs one as it starts, of every package that the map
// holds a function of or that a recorded test binary links: one that holds
// declarations alone has no function, and its initialisers may call.
func (k *keyNames) functions(r *keyReach) {
	if len(k.keys) == 0 && k.file == "" {
		return
	}
	s := k.s
	packages := map[string]bool{}
	for p := range s.ix.byDir {
		packages[p] = true
	}
	for p := range s.ix.linkers {
		packages[p] = true
	}
	for _, p := range sortedKeys(packages) {
		k.namers(p, func(key, named string) {
			if !s.addedHere(key) {
				s.markFunc(r, key, k.names()+named)
			}
		}, func(file, what, named string) {
			r.mark(s.ix.linkers[p], "links "+p+", whose "+what+" in "+file+" "+k.names()+named+" when every process that links the package starts")
		})
	}
}

// landedAsk is a package that asks for a changed key of a keyed file with
// code no record knows, or may: why says which code of it, for a reason.
type landedAsk struct {
	in, why string
}

// namedSince returns, of a keyed file, the packages that ask for a changed key
// of it with code that came after the map's commit, or may. No record knows such
// code: a test whose code changed since may ask for the key through it, in
// a package it did not execute when it was recorded (stale). It is what a
// package that came since holds (came, by directory), and what a landing
// brought to another (landed): a function that the map does not hold and the
// change did not add, and what runs as a process starts.
func (s *selection) namedSince(file string, came map[string]bool) []landedAsk {
	var asks []landedAsk
	for _, of := range sortedKeys(mapKeys(s.keyed)) {
		r := s.keyed[of]
		if r.names == nil || !strings.HasSuffix(of, " "+file) {
			continue
		}
		for _, p := range s.landed(came) {
			if why := s.askedSince(p, came[p], r); why != "" {
				asks = append(asks, landedAsk{in: p, why: why})
			}
		}
	}
	return asks
}

// keysSince returns the tests that executed a reader of a keyed file of which a key
// came or went, that the key is not seen to reach (keyReach.left), and that may ask
// for it all the same where their record is older than the code they run, each with
// the reason. What a test asks for is read off the functions it executed: such a
// test may ask for the key through a function that stood already, and that its record
// does not hold (stale). Where the change takes no key away from the file, and names
// tell which code may see one (unnamed), that code is looked for (newKeySeen).
//
// So it is for a value that the change edits in a file that a landing changed too
// (keyReach.landed), of the tests that the landing's keys reach: one may take another
// way by the value that landed, to code that asks for the change's.
func (s *selection) keysSince(file string) map[int]string {
	asks := map[int]string{}
	for _, of := range sortedKeys(mapKeys(s.keyed)) {
		if !strings.HasSuffix(of, " "+file) {
			continue
		}
		r, wide := s.keyed[of], "it may ask for that through a function its record does not hold"
		left := slices.Sorted(maps.Keys(r.left))
		if old := s.landedReach(of, r); old != nil {
			left = slices.DeleteFunc(left, func(at int) bool { return old.tests[at] == "" && old.spread[at] == "" })
		}
		if r.keeps {
			// The answer is one for every level: it is that of the widest.
			blind := once(s, "unnamed "+of, Change{Path: file}, func() (why string) {
				s.withhold(func() bool { why = s.unnamed(r.entry); return false })
				return why
			})
			if blind == "" {
				for _, at := range left {
					if why := s.newKeySeen(of, r, at); why != "" {
						firstReason(asks, []int{at}, why)
					}
				}
				continue
			}
			wide += ", for " + blind
		}
		firstReason(asks, left, wide)
	}
	return asks
}

// landedReach returns what the keys that landed in the keyed file of reach, where the
// change edits values of it and no more; nil where it does more, or where these
// keys cannot be followed. It reads that file alone, and not what else landed
// (older): most often no test is left to ask about.
func (s *selection) landedReach(of string, r *keyReach) *keyReach {
	if r.moved || !r.landed || len(r.left) == 0 {
		return nil
	}
	dir, file, _ := strings.Cut(of, " ")
	at := slices.IndexFunc(s.in.Since, func(c Change) bool { return c.Path == file })
	if at < 0 {
		return nil
	}
	old := s.read.selection(s.in)
	old.sinceBase = true
	if _, why := old.embedReaders(dir, s.in.Since[at]); why != "" {
		return nil
	}
	if reach := old.keyedOf(dir, s.in.Since[at]); reach.problem == "" {
		return reach
	}
	return nil
}

// keysMoved reports whether a key of a changed keyed file came or went.
func (s *selection) keysMoved(file string) bool {
	for of, r := range s.keyed {
		if r.moved && strings.HasSuffix(of, " "+file) {
			return true
		}
	}
	return false
}

// askedSince is namedSince for one of the packages landed returns and for
// what the file reaches; came says that the package came after the map's
// commit.
func (s *selection) askedSince(p string, came bool, r *keyReach) string {
	since := ", in a package that came after the map's commit, "
	if !came {
		since = ", which the map does not hold, "
	}
	asks := ""
	// Of a package the map knows, only a file that a landing changed holds
	// code that came since.
	fresh := func(file string) bool { return !s.known(p) || s.since(file) }
	r.names.namers(p, func(key, named string) {
		file, _ := splitKey(key)
		if _, held := s.ix.place[key]; !held && fresh(file) && !s.addedHere(key) {
			asks = cmp.Or(asks, "of which "+show(key)+since+"names "+named)
		}
	}, func(file, what, named string) {
		if fresh(file) {
			asks = cmp.Or(asks, "of which the "+what+" in "+file+since+"names "+named)
		}
	})
	for _, key := range r.entry.Every {
		if file, _ := splitKey(key); path.Dir(file) == p && !s.known(p) {
			asks = cmp.Or(asks, "of which "+show(key)+since+r.entry.readsEvery())
		}
	}
	if r.names.problem != "" {
		asks = cmp.Or(asks, "and "+r.names.problem+since+"and may name a key of it")
	}
	return asks
}

// known reports whether the map knows the package in dir: it holds a
// function of it, or a recorded test binary links it.
func (s *selection) known(dir string) bool {
	return len(s.ix.byDir[dir])+len(s.ix.linkers[dir]) > 0
}

// since reports whether a landing changed the file after the map's commit
// (Input.Since).
func (s *selection) since(file string) bool {
	return slices.ContainsFunc(s.in.Since, func(c Change) bool { return c.Path == file })
}

// landed returns the packages that may hold code the map does not know and
// the change did not bring, sorted: those that came after the map's commit,
// those with a Go file a landing changed since, and those the map does not
// know that such a file imports, directly or through others, however long
// they stood. They are read once, for the first keyed file of the change.
func (s *selection) landed(came map[string]bool) []string {
	if s.read.landedIn != nil {
		return s.read.landedIn
	}
	packages := maps.Clone(came)
	var files []string
	for _, c := range s.in.Since {
		if !strings.HasSuffix(c.Path, ".go") {
			continue
		}
		files = append(files, c.Path)
		if !strings.HasSuffix(c.Path, "_test.go") {
			packages[path.Dir(c.Path)] = true
		}
	}
	for ; len(files) > 0; files = files[1:] {
		specs, _ := importSpecs(s.in.Source.New(files[0]))
		for _, spec := range specs {
			if dir, ok := s.in.Config.PackageDir(spec.path); ok && !packages[dir] && !s.known(dir) {
				packages[dir] = true
				files = append(files, s.in.Source.GoFiles(dir)...)
			}
		}
	}
	s.read.landedIn = append([]string{}, sortedKeys(packages)...)
	return s.read.landedIn
}

// names words, for a reason, that code names a key, and in which tree.
func (k *keyNames) names() string {
	if k.old {
		return "at the map's commit names "
	}
	return "names "
}

// namers calls byName for each function of the package in p whose body
// names a key, with its key in the map and how it names it (VarsFunc for a
// function literal of a package-level variable), and atStart for what names
// one as every process that links the package starts, with its file: an
// init function, and an initialiser that calls.
func (k *keyNames) namers(p string, byName func(key, named string), atStart func(file, what, named string)) {
	d := k.dir(p, false)
	for _, f := range d.files {
		if f.test {
			continue
		}
		for _, decl := range f.file.Decls {
			switch decl := decl.(type) {
			case *ast.FuncDecl:
				if decl.Body == nil {
					continue
				}
				named, _, ok := k.namedIn(d, f, decl.Body)
				if !ok {
					continue
				}
				if name := funcName(decl); name != "init" {
					byName(FuncKey(f.path, name), named)
				} else {
					atStart(f.path, "init function", named)
				}
			case *ast.GenDecl:
				if decl.Tok != token.VAR {
					continue
				}
				for _, spec := range decl.Specs {
					for _, value := range spec.(*ast.ValueSpec).Values {
						named, _, ok := k.namedIn(d, f, value)
						if !ok {
							continue
						}
						if callsAtStart(value) {
							atStart(f.path, "initialiser", named)
						}
						if hasFuncLit(value) {
							byName(FuncKey(f.path, VarsFunc), named)
						}
					}
				}
			}
		}
	}
}

// addedHere reports whether the change itself added the function key. No
// recorded test executed such a function, and one comes to it only through
// code that changed with it, which its own rule judges. One that a landing
// added since the map's commit is not: a record older than the landing may
// lack its caller too. Where the change edits a file a landing changed as
// well, and what each did to it cannot be told apart (landedOf), it reports
// false.
func (s *selection) addedHere(key string) bool {
	file, fn := splitKey(key)
	of := func(c Change) bool { return c.Path == file }
	at := slices.IndexFunc(s.in.Changes, of)
	if at < 0 {
		return false
	}
	var base *goFile
	if slices.ContainsFunc(s.in.Since, of) {
		l := s.landedOf(file)
		if l == nil {
			return false
		}
		base = l.file
	} else if s.in.Changes[at].Status == 'A' {
		// Its function literals too.
		return true
	}
	return slices.Contains(diffGo(s.in.Source.Old(file), s.in.Source.New(file), nil, nil, base).Added, fn)
}

// funcsTests returns the tests that executed one of the functions.
func (s *selection) funcsTests(funcs []int) []int {
	var tests []int
	for _, f := range funcs {
		tests = append(tests, s.ix.byFunc[f]...)
	}
	return tests
}

// objectKeys returns the members of a JSON object, each value compacted,
// or what keeps them from being read.
func objectKeys(body []byte) (map[string][]byte, string) {
	if body == nil {
		return nil, "is missing"
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, "is no JSON object"
	}
	members := map[string][]byte{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, "is no JSON object"
		}
		key, ok := tok.(string)
		if !ok {
			return nil, "is no JSON object"
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, "is no JSON object"
		}
		if _, twice := members[key]; twice {
			return nil, "gives the key " + strconv.Quote(key) + " twice"
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, raw); err != nil {
			return nil, "is no JSON object"
		}
		members[key] = compact.Bytes()
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return nil, "is no JSON object"
	}
	if _, err := dec.Token(); err == nil {
		return nil, "holds more than one JSON value"
	}
	return members, ""
}

// keyNames finds where the Go source of one tree names one of keys: the
// packages are read as asked for, each once.
//
// Every file of a package is read, whichever build it is of, and a name
// stands for each of its declarations: two builds may each have one, and so
// may the package's test files and those of its external test package.
type keyNames struct {
	s *selection
	// old is set for the tree of the map's commit, and not for the tree
	// under test.
	old  bool
	keys map[string]bool
	// text holds every key, and the path of a file that came, for what a part of
	// one may be (part).
	text string
	// file is the path of a file that came, from the directory of the package
	// that embeds it, "" for none, and words are those of its name (cameTo).
	file  string
	words []string
	dirs  map[string]*keyDir
	// problem is the first problem of a package read.
	problem string
	// open are the constants being evaluated, cuts counts how often one of
	// them was asked for again (values); reading are the packages whose
	// holders are being read (holdersOf).
	open    map[constName]bool
	cuts    int
	reading []*keyDir
}

// keySyntax keeps the Go files that were read for the keys of a file, by path: the
// keys of the change and those that landed before it are looked for in the same
// source, and so are those of each other keyed file. Nobody may change one.
type keySyntax map[string]keyParsed

// keyParsed is a file as it was read last, and what parseForEmbeds returned.
type keyParsed struct {
	body   []byte
	parsed parsedFile
	ok     bool
}

// parse is parseForEmbeds, which it asks where the file was not read with this body.
func (k keySyntax) parse(name string, body []byte) (parsedFile, bool) {
	found, held := k[name]
	if !held || !bytes.Equal(found.body, body) {
		found = keyParsed{body: body}
		found.parsed, found.ok = parseForEmbeds(name, body)
		k[name] = found
	}
	return found.parsed, found.ok
}

// keyDir is the source of one package: its files, its constants and
// variables, and which of them hold a key.
type keyDir struct {
	dir string
	// clauses are the names in the package clauses of its files: one, but
	// where a file that no build holds (a program that generates code) or an
	// external test package has a clause of its own.
	clauses []string
	files   []*keyFile
	// broken is a file of it that does not parse, "" for none.
	broken string
	// consts are the declarations of the package's constants by name, each
	// with its file and the expression of its value; those of its test files
	// are in testConsts. values holds what those of consts asked for may be.
	consts, testConsts map[string][]constSpec
	values             map[string][]string
	// holders are the package-level variables whose initialisers name a
	// key, with the key; nil until they are asked for.
	holders map[string]string
	tests   bool
}

type keyFile struct {
	path string
	file *ast.File
	test bool
	// imports are the directories of the workspace's packages the file
	// imports, by each name it may know them by; dots those it imports with
	// a dot.
	imports  map[string][]string
	dots     []string
	resolved bool
}

type constSpec struct {
	f     *keyFile
	value ast.Expr
}

// constName is a constant of a package: of its test files where test is
// set, and of its other files where it is not.
type constName struct {
	dir, name string
	test      bool
}

// namesOf finds what names keys in the tree under test, or in the tree of
// the map's commit where old is set.
func (s *selection) namesOf(keys map[string]bool, old bool) *keyNames {
	return &keyNames{s: s, old: old, keys: keys, text: strings.Join(sortedKeys(keys), "\x00"), dirs: map[string]*keyDir{}, open: map[constName]bool{}}
}

// cameTo has a file that came looked for by its name, beside its keys: file is
// its path from the directory of the package that embeds it.
func (k *keyNames) cameTo(file string) {
	name := path.Base(file)
	words := strings.FieldsFunc(strings.TrimSuffix(name, path.Ext(name)), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	// One of signs alone has no word, and is asked for whole.
	k.file, k.text, k.words = file, k.text+"\x00"+file, append(words, name)
}

// sought reports whether a text is one of the keys, or asks for the file that
// came: a part of its path whose end is of its name and holds a word of that.
// So do "codes/orders.json", "/orders" and "orders" for codes/orders.json,
// whatever the code puts before and after them, and "codes/" does not.
func (k *keyNames) sought(text string) bool {
	end := text[strings.LastIndexByte(text, '/')+1:]
	return k.keys[text] || strings.Contains(k.file, text) && strings.Contains(path.Base(k.file), end) &&
		slices.ContainsFunc(k.words, func(word string) bool { return strings.Contains(end, word) })
}

// part reports whether a key holds the text: no other text is a part of a
// sum that comes to a key.
func (k *keyNames) part(text string) bool { return strings.Contains(k.text, text) }

// read returns a file as the tree has it, nil where it has none.
func (k *keyNames) read(file string) []byte {
	if k.old {
		return k.s.in.Source.Old(file)
	}
	return k.s.in.Source.New(file)
}

// files returns the Go files of the package in p, or its test files, that
// the tree may hold.
func (k *keyNames) files(p string, tests bool) []string {
	switch {
	case k.old:
		return k.s.filesAtMap(p, tests)
	case tests:
		return k.s.in.Source.TestFiles(p)
	}
	return k.s.in.Source.GoFiles(p)
}

// dir returns the package in p, with its test files where tests is set.
func (k *keyNames) dir(p string, tests bool) *keyDir {
	if d, ok := k.dirs[p]; ok && (d.tests || !tests) {
		return d
	}
	d := &keyDir{dir: p, consts: map[string][]constSpec{}, testConsts: map[string][]constSpec{}, values: map[string][]string{}, tests: tests}
	k.dirs[p] = d
	read := func(names []string, test bool) {
		for _, name := range names {
			body := k.read(name)
			if body == nil && k.old {
				// It came since.
				continue
			}
			parsed, ok := k.s.read.keySyntax.parse(name, body)
			if !ok {
				d.broken = name
				if k.problem == "" {
					k.problem = name + " does not parse"
					if k.old {
						k.problem += " at the map's commit"
					}
				}
				return
			}
			f := &keyFile{path: name, file: parsed.file, test: test, imports: map[string][]string{}}
			if clause := parsed.file.Name.Name; !slices.Contains(d.clauses, clause) {
				d.clauses = append(d.clauses, clause)
			}
			d.files = append(d.files, f)
		}
	}
	read(k.files(p, false), false)
	if tests {
		read(k.files(p, true), true)
	}
	for _, f := range d.files {
		into := d.consts
		if f.test {
			into = d.testConsts
		}
		for _, decl := range f.file.Decls {
			if gen, ok := decl.(*ast.GenDecl); ok && gen.Tok == token.CONST {
				eachConst(gen, func(name string, value ast.Expr) { into[name] = append(into[name], constSpec{f: f, value: value}) })
			}
		}
	}
	return d
}

// eachConst calls each for every constant of a declaration, with the
// expression of its value: a specification without one repeats that of the
// one before.
func eachConst(gen *ast.GenDecl, each func(name string, value ast.Expr)) {
	var last []ast.Expr
	for _, spec := range gen.Specs {
		vs := spec.(*ast.ValueSpec)
		if len(vs.Values) > 0 {
			last = vs.Values
		}
		for i, n := range vs.Names {
			if i < len(last) {
				each(n.Name, last[i])
			}
		}
	}
}

// importsOf fills in the imports of f, once the packages it imports are
// known by name.
func (k *keyNames) importsOf(f *keyFile) {
	if f.resolved {
		return
	}
	f.resolved = true
	cfg := k.s.in.Config
	for _, spec := range f.file.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		dir, ok := cfg.PackageDir(importPath)
		if !ok {
			continue
		}
		switch {
		case spec.Name == nil:
			for _, clause := range k.dir(dir, false).clauses {
				f.imports[clause] = append(f.imports[clause], dir)
			}
		case spec.Name.Name == ".":
			f.dots = append(f.dots, dir)
		default:
			// No code writes the name of a blank import.
			f.imports[spec.Name.Name] = append(f.imports[spec.Name.Name], dir)
		}
	}
}

// values returns what a constant of the package d may be (texts), by any of
// its declarations; one of its test files too where test is set.
func (k *keyNames) values(d *keyDir, name string, test bool) []string {
	texts, done := d.values[name]
	if !done && len(d.consts[name]) > 0 {
		cuts := k.cuts
		texts = k.declared(constName{dir: d.dir, name: name}, d, d.consts[name])
		if k.cuts == cuts {
			d.values[name] = texts
		}
	}
	if test && len(d.testConsts[name]) > 0 {
		texts = slices.Concat(texts, k.declared(constName{dir: d.dir, name: name, test: true}, d, d.testConsts[name]))
	}
	return texts
}

// declared evaluates the declarations of one constant. One that is asked
// for again on the way to its own value is that of two builds, each of
// which makes one of the two of the other: no build comes to it so.
func (k *keyNames) declared(name constName, d *keyDir, specs []constSpec) []string {
	if k.open[name] {
		k.cuts++
		return nil
	}
	k.open[name] = true
	defer delete(k.open, name)
	var texts []string
	for _, spec := range specs {
		texts = append(texts, k.texts(d, spec.f, nil, spec.value)...)
	}
	return texts
}

// texts returns what a constant expression of a string may be, of the texts
// that a key holds (part): a literal, a sum, a name, or a conversion, min or
// max of such; nothing for any other expression. own are what the constants
// of the function it stands in may be, by name.
func (k *keyNames) texts(d *keyDir, f *keyFile, own map[string][]string, e ast.Expr) []string {
	switch e := e.(type) {
	case *ast.BasicLit:
		// A character is a text once it is converted to one, a number none.
		if text, err := strconv.Unquote(e.Value); err == nil && k.part(text) {
			return []string{text}
		}
	case *ast.ParenExpr:
		return k.texts(d, f, own, e.X)
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return nil
		}
		var sums []string
		after := k.texts(d, f, own, e.Y)
		for _, x := range k.texts(d, f, own, e.X) {
			for _, y := range after {
				if sum := x + y; k.part(sum) && !slices.Contains(sums, sum) {
					sums = append(sums, sum)
				}
			}
		}
		return sums
	case *ast.CallExpr:
		// A conversion has the text of its argument, min and max that of
		// one of theirs.
		var texts []string
		for _, arg := range e.Args {
			texts = append(texts, k.texts(d, f, own, arg)...)
		}
		return texts
	case *ast.Ident:
		texts := slices.Concat(own[e.Name], k.values(d, e.Name, f.test))
		k.importsOf(f)
		for _, dot := range f.dots {
			texts = append(texts, k.values(k.dir(dot, false), e.Name, false)...)
		}
		return texts
	case *ast.SelectorExpr:
		x, ok := e.X.(*ast.Ident)
		if !ok {
			return nil
		}
		k.importsOf(f)
		var texts []string
		for _, dir := range f.imports[x.Name] {
			// Only an external test package imports its own: it sees what
			// the test files of that declare.
			from := k.dir(dir, false)
			texts = append(texts, k.values(from, e.Sel.Name, from == d)...)
		}
		return texts
	}
	return nil
}

// holdersOf returns the package-level variables of d whose initialisers
// name a key, followed from one to another and from package to package. A
// package that is asked for while another is read is read with it, and all
// of them until none gains a holder: the files of two builds may make two
// packages import each other, which no build does.
func (k *keyNames) holdersOf(d *keyDir) map[string]string {
	if d.holders != nil {
		return d.holders
	}
	d.holders = map[string]string{}
	first := len(k.reading) == 0
	k.reading = append(k.reading, d)
	if !first {
		return d.holders
	}
	for grew := true; grew; {
		grew = false
		for at := 0; at < len(k.reading); at++ {
			grew = k.hold(k.reading[at]) || grew
		}
	}
	k.reading = nil
	return d.holders
}

// hold adds to the holders of d those that name a key by what is known, and
// reports whether there were any.
func (k *keyNames) hold(d *keyDir) bool {
	grew := false
	for _, f := range d.files {
		if f.test {
			continue
		}
		for _, decl := range f.file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.VAR {
				continue
			}
			for _, spec := range gen.Specs {
				vs := spec.(*ast.ValueSpec)
				for _, value := range vs.Values {
					_, key, ok := k.namedIn(d, f, value)
					if !ok {
						continue
					}
					for _, n := range vs.Names {
						if _, known := d.holders[n.Name]; !known && n.Name != "_" {
							d.holders[n.Name] = key
							grew = true
						}
					}
				}
			}
		}
	}
	return grew
}

// namedIn returns the first key node names, quoted, with how it names it,
// and whether it names one: as a string literal, a sum of constants, a
// constant whose value it is, or a variable that holds one.
func (k *keyNames) namedIn(d *keyDir, f *keyFile, node ast.Node) (how, key string, named bool) {
	// own are the constants of the function being read, each once it is
	// declared: no code before that can name it.
	own := map[string][]string{}
	is := func(texts []string) {
		for _, text := range texts {
			if !named && k.sought(text) {
				key = strconv.Quote(text)
				how, named = key, true
			}
		}
	}
	member := func(d *keyDir, name, as string, test bool) {
		if held, ok := k.member(d, name, test); ok && !named {
			how, key, named = as+", which holds "+held, held, true
		}
	}
	var visit func(ast.Node) bool
	visit = func(n ast.Node) bool {
		if named {
			return false
		}
		switch n := n.(type) {
		case *ast.FuncDecl:
			clear(own)
		case *ast.BasicLit, *ast.BinaryExpr:
			is(k.texts(d, f, own, n.(ast.Expr)))
		case *ast.GenDecl:
			if n.Tok == token.CONST {
				eachConst(n, func(name string, value ast.Expr) {
					own[name] = append(own[name], k.texts(d, f, own, value)...)
				})
			}
		case *ast.SelectorExpr:
			x, ok := n.X.(*ast.Ident)
			if !ok {
				return true
			}
			k.importsOf(f)
			dirs := f.imports[x.Name]
			if len(dirs) == 0 {
				// A field or a method: only what it is taken from may
				// name a key.
				ast.Inspect(n.X, visit)
				return false
			}
			for _, dir := range dirs {
				member(k.dir(dir, false), n.Sel.Name, dir+"."+n.Sel.Name, false)
			}
			return false
		case *ast.Ident:
			member(d, n.Name, n.Name, f.test)
			k.importsOf(f)
			for _, dot := range f.dots {
				member(k.dir(dot, false), n.Name, dot+"."+n.Name, false)
			}
		}
		return true
	}
	ast.Inspect(node, visit)
	return how, key, named
}

// member returns the key a constant or a holder of d named name holds.
func (k *keyNames) member(d *keyDir, name string, test bool) (string, bool) {
	for _, text := range k.values(d, name, test) {
		if k.sought(text) {
			return strconv.Quote(text), true
		}
	}
	if key, ok := k.holdersOf(d)[name]; ok {
		return key, true
	}
	return "", false
}
