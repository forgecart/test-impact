// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"maps"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// The changed files of a database and the tests whose record is older than the
// code they run.
//
// What a test uses of its database its record says (dbuse.go). A landing
// after the map's commit may have changed the code of the test: what it uses
// now its record does not say. At the widest level of the rule stale such a
// test runs for a migration, a fixture or the roles where its record says that
// it used what the file touches, as every test does, and where its code can
// come to a use of that now. The landing need not name the table for it: a
// constant, a flag or a row that it changed sends code that stood already down
// another branch. So all counts that the test can come to in the tree under
// test (codenames.go), not only what landed.
//
// What the file touches the rules of a changed file say (dbChange). They are
// asked about a map of names (usesOfNames): a test for each object of the
// catalog, which used all that a statement that names the object can use. The
// objects whose tests they pick are the names to look for (dbReach), and the
// texts of the code tell which declarations hold one (codetext.go).
//
// A migration and the code that goes with it come in one change. So such a test
// also runs where it can come to what the change changes too (changedWith): a
// declaration, a typed query, or a file that lies with a package and that the code
// embeds or names.
//
// Where the code does not say what it uses the test runs, with the place in
// its reason (oldEvidence, codeText). And the records hold the reading to
// account: every test that runs the code it was recorded with, and that the
// server counted to have used what the file touches, has to come to a name of
// it. Where one does not, something uses it that no text shows, and every test
// with an old record runs (usesNow).
//
// What a test may still use unseen is in docs/config.md, "Records older than
// the code".

// dbReach is what a changed file of a database reaches a test by.
type dbReach struct {
	// every says why it reaches whoever may use the database; "" where the
	// names say it. opens is set where that is whoever opens a connection to
	// one: the map holds no catalog, for no test of it held a database.
	every string
	opens bool
	// relations, functions and others (types, and the indexes of the
	// relations) are the names that a statement reaches it by, in small
	// letters and without a schema, each with the object, and removed the
	// relations that only a statement does that removes their rows.
	relations, functions, others, removed map[string]string
}

// touched returns the object of the name that the file touches; "" for none.
func (r *dbReach) touched(name string) string {
	return first(first(r.relations[name], r.functions[name]), first(r.others[name], r.removed[name]))
}

// uses returns an object that the file touches and that a text uses with the names
// given, each with whether it removes rows of the table (codeText.named); "" for
// none.
func (r *dbReach) uses(names map[string]bool) string {
	for _, name := range sortedKeys(names) {
		why := first(first(r.relations[name], r.functions[name]), r.others[name])
		if names[name] {
			why = first(why, r.removed[name])
		}
		if why != "" {
			return why
		}
	}
	return ""
}

// like returns an object that the file touches and whose name may be made of a
// word of a text, as "invoices" is of "Invoice"; "" for none.
func (r *dbReach) like(text string) string {
	plain := strings.NewReplacer("_", "", "$", "")
	for _, word := range textWords(text) {
		for _, part := range strings.Split(word.text, ".") {
			stem := strings.TrimSuffix(plain.Replace(part), "y")
			if len(stem) < 3 {
				continue
			}
			for _, names := range []map[string]string{r.relations, r.functions, r.others, r.removed} {
				for _, name := range sortedKeys(mapKeys(names)) {
					if strings.Contains(plain.Replace(name), stem) {
						return names[name]
					}
				}
			}
		}
	}
	return ""
}

// nameUses is a map with a test for every object of a database, which used all
// that a statement that names the object can use: the rules of a changed file
// (dbChange) are asked about it as about any other map.
type nameUses struct {
	in   Input
	read *reading
	// objects are the keys of the objects at the tests' places, "" for a test
	// that used nothing but held a database; removes says whether its
	// statement removes rows.
	objects []string
	removes []bool
}

// namesPackage is the package of the tests of nameUses.
const namesPackage = "names"

// usesOfNames returns the map of names of a database, made once for the plan.
func (s *selection) usesOfNames(database string) *nameUses {
	if u, ok := s.read.nameUses[database]; ok {
		return u
	}
	d := s.db(database)
	g, renamed := d.graph, s.renamed(database)
	u := &nameUses{}
	s.read.nameUses[database] = u
	objects := map[string]bool{"": true}
	for _, names := range []map[string]string{g.relations, g.functions, g.types} {
		for _, k := range names {
			objects[k] = true
		}
	}
	for k := range renamed {
		objects[k] = true
	}
	var tests []Test
	for _, k := range sortedKeys(objects) {
		for _, removes := range []bool{false, true} {
			use := &DBUse{}
			if k != "" {
				use = g.useOf(k, removes, renamed)
			}
			// A test may seed its database now that did not. Whether Seed still
			// runs a stand-in answers for (seedsOf).
			use.Seeded, use.SeededFromRows, use.SeededByFixtures = true, d.rowsSeeded, !d.rowsSeeded
			tests = append(tests, Test{Package: namesPackage, Name: "Test" + strconv.Itoa(len(tests)), DB: use})
			u.objects, u.removes = append(u.objects, k), append(u.removes, removes)
		}
	}
	u.in = s.mapOfUses(database, tests)
	u.read = newReading(u.in)
	return u
}

// mapOfUses returns the input with a map that holds the catalogs and the tests
// given, each with its use of the database, and nothing of what they ran.
func (s *selection) mapOfUses(database string, tests []Test) Input {
	in := s.in
	in.Map = &Map{Commit: s.in.Map.Commit, Module: s.in.Map.Module, Catalog: s.in.Map.Catalog, Catalogs: s.in.Map.Catalogs, Tests: tests}
	in.Tests, in.read = map[string][]string{}, nil
	for i, t := range tests {
		in.Tests[t.Package] = append(in.Tests[t.Package], t.Name)
		if database != "" {
			tests[i].DB, tests[i].DBs = nil, map[string]*DBUse{database: t.DB}
		}
	}
	if fm := s.in.Config.forDatabase(database).Database.FilesMap; fm != nil {
		// Whether the tests make their databases from the files is as in the
		// map (dbState.files).
		for _, fn := range []string{fm.EmbeddedOpen, fm.EmbeddedRoles, fm.Migrate} {
			if _, ok := s.ix.place[fn]; ok {
				in.Map.Funcs = append(in.Map.Funcs, fn)
			}
		}
	}
	return in
}

// countedUses returns the tests that the server's counts show to have used
// what the changed file c touches.
func (s *selection) countedUses(c Change) map[int]bool {
	database := s.in.Config.dbOf(c.Path)
	d := s.db(database)
	if !d.usable {
		return nil
	}
	in, ok := s.read.counted[database]
	if !ok {
		tests := make([]Test, len(d.in.Map.Tests))
		for at, t := range d.in.Map.Tests {
			tests[at] = Test{Package: t.Package, Name: t.Name}
			if t.DB != nil && (t.DB.Unsure == "" || t.DB.shared()) {
				tests[at].DB = &DBUse{Scanned: t.DB.Scanned, Inserted: t.DB.Inserted, Changed: t.DB.Changed, Sequences: t.DB.Sequences}
			}
		}
		in = s.mapOfUses(database, tests)
		in.read = newReading(in)
		s.read.counted[database] = in
	}
	asked := in.read.selection(in)
	asked.dbChange(c, &Plan{})
	out := map[int]bool{}
	for at := range asked.picks {
		out[at] = true
	}
	return out
}

// renamed returns the relations and the functions that a file of the change or a
// landing gives another name, by key, each with the keys of its other names. (A
// type of a new name is one that no rule knows: it reaches every test.) A view that
// such a file makes has what its statement names there, a table what a policy on it
// names, and a table and the partition that it takes in each other: the catalog knows
// none of it.
func (s *selection) renamed(database string) map[string][]string {
	g := s.db(database).graph
	out := map[string][]string{}
	for _, file := range sortedKeys(mapKeys(g.files)) {
		tokens, _ := scanSQL(string(s.in.Source.New(file)))
		for _, st := range splitStatements(tokens) {
			if on, body := hangs(st); on != "" {
				k := first(g.relations[on], g.relations[strings.ToLower(on)])
				for i := range body {
					for _, named := range g.namedBy(body, i) {
						if named != k && !contains(out[k], named) {
							out[k] = append(out[k], named)
						}
					}
				}
				continue
			}
			c, names := &cursor{t: st}, g.relations
			c.word("alter")
			c.word("materialized")
			switch {
			case c.word("table"), c.word("view"), c.word("sequence"):
			case c.word("function"), c.word("procedure"), c.word("routine"):
				names = g.functions
			default:
				continue
			}
			c.ifExists()
			c.word("only")
			was, _ := c.name()
			c.skipParens()
			if c.words("attach", "partition") {
				part, _ := c.name()
				if a, b := names[was], names[part]; a != "" && b != "" {
					out[a], out[b] = append(out[a], b), append(out[b], a)
				}
				continue
			}
			if !c.words("rename", "to") {
				continue
			}
			is, _ := c.name()
			a := names[was]
			b := key(kindOf(a), g.qualify(is))
			out[a], out[b] = append(out[a], b), append(out[b], a)
		}
	}
	return out
}

// hangs returns the name of the view that a statement makes, or of the table that it
// gives a policy, and the tokens that say what it reads; "" for another statement.
func hangs(st []sqlToken) (on string, body []sqlToken) {
	c := &cursor{t: st}
	if (c.word("create") || c.word("alter")) && c.word("policy") {
		c.name()
		if !c.word("on") {
			return "", nil
		}
		on, _ = c.name()
		return on, st[c.i:]
	}
	c = &cursor{t: st}
	if !c.word("create") {
		return "", nil
	}
	c.words("or", "replace")
	for c.word("temp") || c.word("temporary") || c.word("recursive") || c.word("materialized") {
	}
	if !c.word("view") {
		return "", nil
	}
	c.words("if", "not", "exists")
	on, _ = c.name()
	return on, st[c.i:]
}

// useOf returns what a statement that names the object can use: the object,
// what the functions that run with it name (a trigger's, a default's, a
// check's, a policy's), the tables a view reads, and so on. It scans the tables
// that its foreign keys lead to, where a new row's key is looked up, and one
// that removes rows removes them from the tables whose foreign keys lead to it.
// Where a function's body does not say what it uses, or the function of a
// trigger is not known, it may use every object (DBUse.Catalog).
func (g *dbGraph) useOf(object string, removes bool, renamed map[string][]string) *DBUse {
	type step struct {
		object  string
		removes bool
	}
	use := &DBUse{}
	scanned, written, named := map[string]bool{}, map[string]bool{}, map[string]bool{}
	seen := map[step]bool{}
	work := []step{{object, removes}}
	for i := 0; i < len(work); i++ {
		at := work[i]
		if seen[at] {
			continue
		}
		seen[at] = true
		named[at.object] = true
		_, name, _ := strings.Cut(at.object, " ")
		next, gone := slices.Concat(renamed[at.object], g.seedDeps(at.object)), map[string]bool{}
		switch kindOf(at.object) {
		case KindFunction:
			use.Catalog = first(use.Catalog, g.strays(at.object))
			at.removes = false
			for _, body := range g.bodies[at.object] {
				maps.Copy(gone, removals(body))
			}
		case KindType:
			use.Catalog = first(use.Catalog, g.hookedTypes[at.object])
		case KindSequence:
		default:
			written[name] = true
			if at.removes {
				next = slices.Concat(next, g.children[at.object], g.lateChildren[at.object])
			}
			if g.lateTriggered[at.object] {
				use.Catalog = first(use.Catalog, "a trigger of the "+at.object+" runs a function that is not known")
			}
			use.Catalog = first(use.Catalog, g.hooked[at.object])
			for _, parent := range g.parentsOf(at.object) {
				_, parent, _ := strings.Cut(parent, " ")
				scanned[parent] = true
			}
			// The rows of a partition are its parent's too, and a sequence
			// that depends on a table gives its rows their numbers.
			for _, k := range g.dependents[at.object] {
				if kind := kindOf(k); kind == KindTable || kind == KindSequence {
					next = append(next, k)
				}
			}
		}
		for _, k := range next {
			work = append(work, step{k, at.removes || gone[bare(k)]})
		}
	}
	use.Scanned, use.Inserted, use.Named = sortedKeys(scanned), sortedKeys(written), sortedKeys(named)
	return use
}

// strays says why what a function of the database uses is not known by the
// names in its bodies; "" where it is: a body that is not read, one that
// builds its statements, takes a relation by a name it computes, or reads the
// system catalogs. A right it asks for (has_table_privilege) and a cast to a
// relation (regclass) read them for the one object they are handed (ownObject).
func (g *dbGraph) strays(fn string) string {
	if g.opaque[fn] {
		return "the " + fn + " has a body that is not read"
	}
	if why := g.computed[fn]; why != "" {
		return "the " + fn + " " + why
	}
	for _, body := range g.bodies[fn] {
		tokens, ok := scanSQL(body)
		if !ok {
			return "the " + fn + " has a body that does not read to its end"
		}
		for i, t := range tokens {
			switch {
			case t.is("execute"):
				return "the " + fn + " runs statements it builds"
			case !catalogWords[t.text]:
			case t.is("regclass") && i >= 2 && ownObject(tokens[i-2]):
				// "'tasks'::regclass", "CAST('tasks' AS regclass)".
			case strings.HasPrefix(t.text, "has_") && ownArguments(tokens[i+1:]):
			default:
				return "the " + fn + " reads the catalog (" + t.text + ")"
			}
		}
	}
	return ""
}

// ownObject reports whether the token hands an object on that the text names: a
// string constant, or the table of the trigger (tg_relid, tg_table_name).
func ownObject(t sqlToken) bool {
	return t.kind == tokString || strings.HasPrefix(t.text, "tg_")
}

// ownArguments reports whether the tokens after the name of a function that asks
// for a right are arguments of which each is an object that the text names
// (ownObject), the user, or a constant.
func ownArguments(t []sqlToken) bool {
	for i, tok := range t {
		switch {
		case tok.punct(")"):
			return true
		case tok.punct("("), tok.punct(","), tok.punct("::"), ownObject(tok), tok.is("current_user"), tok.is("session_user"):
		case t[max(0, i-1)].punct("::"):
			// The type of a cast.
		default:
			return false
		}
	}
	return false
}

// parentsOf returns the tables that the foreign keys of a table lead to.
func (g *dbGraph) parentsOf(table string) []string {
	if g.parents == nil {
		g.parents = map[string][]string{}
		for _, edges := range []map[string][]string{g.children, g.lateChildren} {
			for parent, children := range edges {
				for _, child := range children {
					g.parents[child] = append(g.parents[child], parent)
				}
			}
		}
	}
	return g.parents[table]
}

// bare returns the name of an object without its kind and its schema, in
// small letters.
func bare(object string) string {
	name := object[strings.IndexByte(object, ' ')+1:]
	return strings.ToLower(name[strings.LastIndexByte(name, '.')+1:])
}

// reachOf returns what a changed file of a database reaches a test by, asked
// once for the plan.
func (s *selection) reachOf(c Change) *dbReach {
	r, ok := s.read.dbReaches[c.Path]
	if !ok {
		r = s.readReach(c)
		s.read.dbReaches[c.Path] = r
	}
	return r
}

func (s *selection) readReach(c Change) *dbReach {
	database := s.in.Config.dbOf(c.Path)
	d := s.db(database)
	if !d.usable {
		return &dbReach{every: "the map holds no catalog to read what a statement names against", opens: true}
	}
	g := d.graph
	for _, l := range s.in.Since {
		if f := g.files[l.Path]; f != nil && first(f.unknown, f.full) != "" {
			return &dbReach{every: l.Path + ", which came after the map's commit, is not understood (" + first(f.unknown, f.full) + "), so what it hangs on the tables is not known"}
		}
	}
	uses := s.usesOfNames(database)
	asked := uses.read.selection(uses.in)
	asked.dbChange(c, &Plan{})
	picked := map[int]string{}
	for at, p := range asked.picks {
		picked[at] = asked.texts[p.All[0]]
	}
	for _, call := range asked.seedCalls {
		for at, why := range call.used {
			picked[at] = first(picked[at], why)
		}
	}
	r := &dbReach{relations: map[string]string{}, functions: map[string]string{}, others: map[string]string{}, removed: map[string]string{}}
	names := func(kind string) map[string]string {
		switch kind {
		case KindFunction:
			return r.functions
		case KindType:
			return r.others
		}
		return r.relations
	}
	places := make([]int, 0, len(picked))
	for at := range picked {
		places = append(places, at)
	}
	sort.Ints(places)
	for _, at := range places {
		object := uses.objects[at]
		if object == "" {
			r.every = first(r.every, picked[at])
			continue
		}
		to := names(kindOf(object))
		if uses.removes[at] && to[bare(object)] == "" {
			to = r.removed
		}
		to[bare(object)] = "the " + object
	}
	for index, table := range g.indexes {
		if why := r.relations[bare(table)]; why != "" {
			r.others[bare(index)] = "an index of " + why
		}
	}
	return r
}

// oldCode is the code that the tests with an old record can come to; problem
// says why it cannot be read. of are the packages of those tests.
type oldCode struct {
	ix      *codeIndex
	problem string
	of      map[string]bool
}

// codeOf reads the code of the tests at the places given, once for the plan:
// the names that all of its changed files of a database reach a test by are
// looked for at once.
func (s *selection) codeOf(tests []int) *oldCode {
	of := map[string]bool{}
	for _, at := range tests {
		of[s.in.Map.Tests[at].Package] = true
	}
	if code := s.read.oldCode; code != nil && !slices.ContainsFunc(sortedKeys(of), func(dir string) bool { return !code.of[dir] }) {
		return code
	}
	code := &oldCode{of: of}
	s.read.oldCode = code
	lister, ok := s.in.Source.(ListSource)
	var files []string
	if ok {
		files, ok = lister.List()
	}
	if !ok {
		code.problem = "the files of the tree under test are not listed"
		return code
	}
	ix := newCodeIndex(s.in.Config, s.in.Source, files, s.soughtNames())
	code.ix, ix.generated = ix, s.generated
	for _, c := range slices.Concat(s.in.Since, s.in.Changes) {
		ix.landed[c.Path] = true
	}
	for _, c := range s.in.Changes {
		if s.in.Config.dbKind(c.Path) != "" {
			continue
		}
		versions := s.former(c.Path)
		ix.before[c.Path] = versions[len(versions)-1]
		if !strings.HasSuffix(c.Path, ".go") && ix.owner(c.Path) != "" {
			ix.changedData = append(ix.changedData, path.Base(c.Path))
		}
	}
	for _, name := range append([]string{""}, s.in.Config.Database.KindNames()...) {
		if fm := s.in.Config.forDatabase(name).Database.FilesMap; fm != nil {
			for _, fn := range []string{fm.EmbeddedOpen, fm.EmbeddedRoles, fm.Migrate} {
				file, _ := splitKey(fn)
				ix.applies[fn], ix.trees[path.Dir(file)] = true, true
			}
		}
	}
	s.usingFiles(ix, files)
	for _, dir := range sortedKeys(of) {
		ix.link(dir)
	}
	ix.resolve()
	return code
}

// soughtNames returns the names that the changed files of a database reach a
// test by, and what else tells of a use of one.
func (s *selection) soughtNames() *sought {
	w := &sought{
		relations: map[string]bool{}, functions: map[string]bool{}, others: map[string]bool{}, schemas: map[string]bool{},
		holders: map[string]bool{}, folders: map[string]bool{}, linked: map[string]bool{}, loads: map[string][]*usingFile{},
	}
	for _, p := range s.in.Map.Paths {
		w.linked[p] = true
	}
	for _, c := range s.in.Changes {
		if s.in.Config.dbKind(c.Path) == "" {
			continue
		}
		w.changed = append(w.changed, c.Path)
		w.folders[s.in.Config.dbFolder(c.Path)] = true
		r := s.reachOf(c)
		for _, names := range []struct {
			of map[string]string
			to map[string]bool
		}{{r.relations, w.relations}, {r.removed, w.relations}, {r.functions, w.functions}, {r.others, w.others}} {
			for name := range names.of {
				if slices.ContainsFunc([]byte(name), func(c byte) bool { return !textByte(c) }) {
					w.odd = append(w.odd, name)
				}
				names.to[name] = true
			}
		}
		d := s.db(s.in.Config.dbOf(c.Path))
		if !d.usable {
			continue
		}
		for _, names := range []map[string]string{d.graph.relations, d.graph.functions, d.graph.types} {
			for _, k := range names {
				_, name, _ := strings.Cut(k, " ")
				schema, _, _ := strings.Cut(name, ".")
				w.schemas[strings.ToLower(schema)] = true
			}
		}
	}
	return w
}

// usingFiles notes the files of typed queries of each package that sqlc generates,
// and the files whose text uses a name sought, or may: the SQL files of the tree, but
// for those of a database, and any other file, but for one of Go, that lies with a
// package and came or changed since the map's commit, for a row of it may name a
// table. (A config of sqlc that does not read runs every test: typedQueries.)
func (s *selection) usingFiles(ix *codeIndex, files []string) {
	cfg := s.in.Config
	for _, file := range files {
		sql := strings.HasSuffix(file, ".sql")
		if kind := cfg.dbKind(file); kind != "" {
			// Who opens a changed one a path to it says (sought.path).
			if kind == "roles" || slices.Contains(ix.want.changed, file) {
				continue
			}
			f := &usingFile{path: file, owner: ix.owner(file), of: cfg.dbOf(file), db: true}
			ix.want.text(&f.text, string(s.in.Source.New(file)))
			if f.text.uses() {
				ix.want.files = append(ix.want.files, f)
				name := strings.TrimSuffix(path.Base(file), path.Ext(file))
				ix.want.loads[name] = append(ix.want.loads[name], f)
				for _, name := range strings.Split(path.Dir(file), "/") {
					ix.want.holders[name] = true
				}
			}
			continue
		}
		if !sql && (!ix.landed[file] || strings.HasSuffix(file, ".go") || slices.Contains(notStatements, path.Ext(file))) {
			continue
		}
		var outs []string
		if cfg.queryFile(file) {
			outs = append(outs, path.Dir(path.Dir(file))+"/"+cfg.Generated.Sqlc.Gen)
		}
		for _, entries := range s.typed().entries {
			for _, e := range entries {
				if sqlcReads(e.queries, file) {
					outs = append(outs, e.outs...)
				}
			}
		}
		for _, out := range outs {
			ix.outs[out] = append(ix.outs[out], file)
		}
		f := &usingFile{path: file, owner: ix.owner(file), typed: len(outs) > 0}
		if sql {
			ix.want.text(&f.text, string(s.in.Source.New(file)))
		} else {
			f.text.named = ix.want.words(path.Base(file) + " " + string(s.in.Source.New(file)))
		}
		if !f.text.uses() || !sql && f.owner == "" {
			continue
		}
		ix.want.files = append(ix.want.files, f)
		for _, name := range strings.Split(strings.TrimSuffix(file, path.Ext(file)), "/") {
			ix.want.holders[name] = true
		}
	}
}

// usesNow returns, for the tests whose records are older than the code they run,
// and for those that a stand-in answered for among them, why the changed file c of
// a database may reach each by what its code can come to now, asked once for the
// plan: "" for a test whose code comes to nothing that the file touches.
func (s *selection) usesNow(c Change) map[int]string {
	if out, ok := s.read.oldUses[c.Path]; ok {
		// Each selection of a plan judges the same records old.
		return out
	}
	old := s.older()
	tests := slices.Concat(slices.Sorted(maps.Keys(old.picks)), slices.Sorted(maps.Keys(old.dropped)))
	out := map[int]string{}
	s.read.oldUses[c.Path] = out
	if len(tests) == 0 {
		return out
	}
	all := func(why string) map[int]string {
		for _, at := range tests {
			out[at] = why
		}
		return out
	}
	r := s.reachOf(c)
	if r.every != "" && !r.opens {
		return all("it reaches every test that may use the database now: " + r.every)
	}
	// Where the record of a test that runs the code it was recorded with says
	// that it used what the file touches, its code must say so too: else
	// something uses it that no text shows, such as a library.
	used := s.countedUses(c)
	var counted []int
	for _, at := range slices.Sorted(maps.Keys(used)) {
		if !s.codeReached[at] && !slices.Contains(tests, at) {
			counted = append(counted, at)
		}
	}
	code := s.codeOf(slices.Concat(tests, counted))
	if code.problem != "" {
		return all(notKnown + code.problem)
	}
	uses := s.judge(s.evidence(c, r, used, code.ix), code.ix)
	for _, at := range counted {
		if uses(at) == "" {
			return all(notKnown + "the record of " + s.in.Map.Tests[at].ID() + " says that it used what the file touches, and no text of its code does")
		}
	}
	changed := s.judge(changedWith(code.ix), code.ix)
	for _, at := range tests {
		if out[at] = uses(at); out[at] == "" {
			out[at] = changed(at)
		}
	}
	return out
}

const notKnown = "what its code can come to now is not known: "

// judge returns what says of a test which of the units of e its code can come to
// now, or why that is not known; "" for none.
func (s *selection) judge(e *oldEvidence, ix *codeIndex) func(at int) string {
	const comes = "its code can come to "
	// binary is a package's test binary: every says why each of its tests may be
	// reached, "" where uses says it of the roots of one.
	type binary struct {
		every string
		uses  func(roots []*codeUnit) string
	}
	binaries := map[string]*binary{}
	return func(at int) string {
		dir, name := s.in.Map.Tests[at].Package, s.in.Map.Tests[at].Name
		b := binaries[dir]
		if b == nil {
			b = &binary{}
			binaries[dir] = b
			if why := ix.unreadIn(dir); why != "" {
				b.every = notKnown + why
			} else if u := ix.startsAnew(dir); u != nil {
				b.every = comes + u.file + " " + u.name + ", which sets a database up as the binary starts, and not as it did when the map was recorded"
			} else {
				b.uses = e.in(ix, dir)
			}
		}
		if b.every != "" {
			return b.every
		}
		roots, ok := ix.roots(dir, name)
		if !ok {
			return notKnown + "no test file of " + dir + " declares " + name
		}
		if why := b.uses(roots); why != "" {
			return comes + why
		}
		return ""
	}
}

// oldEvidence are the units of the code that tell of a use of what a changed
// file of a database touches, each with why.
type oldEvidence struct {
	// named have a statement that names it, and read are those whose doing
	// with a database is not read (codeText.unmade, codeText.blind), and those
	// that read the file. The second count for the tests of the code that sets
	// every database up alike alone, where they are of that code: for the others
	// the cheapest tests that hold a database answer, as for every changed file
	// (dbChange), and the records for what it does in some of them (kitCalls).
	named, read map[*codeUnit]string
	// using are the files whose text names it, and unsure those whose text does
	// not say what it uses.
	using, unsure openable
	// trees are the variables that embed the changed file, or one of a database that is
	// in using or unsure. They count for the code that comes to one but by the code that
	// sets every database up alike.
	trees map[*codeUnit]string
	// anew says of a function whether it may do another thing than when the map was
	// recorded, and in some tests alone: where every recorded test that held a database
	// ran it, the cheapest of them answer for it too (dbChange).
	anew func(u *codeUnit) bool
}

// changedWith returns the units that the change made or changed beside its files of
// a database. An older record does not say whether its test runs them now. For a
// change without such a file it is trusted all the same.
func changedWith(ix *codeIndex) *oldEvidence {
	e := &oldEvidence{named: map[*codeUnit]string{}}
	for _, u := range ix.units {
		if u.changed {
			e.named[u] = "the change changes too"
		}
	}
	return e
}

// evidence returns the units that tell of a use of what the changed file c touches,
// by r. used are the tests that used that (countedUses).
func (s *selection) evidence(c Change, r *dbReach, used map[int]bool, ix *codeIndex) *oldEvidence {
	e := &oldEvidence{named: map[*codeUnit]string{}, read: map[*codeUnit]string{}, trees: map[*codeUnit]string{}}
	database := s.in.Config.dbOf(c.Path)
	files := slices.DeleteFunc(slices.Clone(ix.want.files), func(f *usingFile) bool { return f.db && f.of != database })
	e.using = newOpenable(files, func(f *usingFile) string {
		if why := r.uses(f.text.named); why != "" {
			return "names " + why
		}
		return ""
	})
	e.unsure = newOpenable(files, func(f *usingFile) string { return f.text.unread() })
	asked := map[*codeUnit]bool{}
	e.anew = func(u *codeUnit) bool {
		is, ok := asked[u]
		if !ok {
			is = u.anew() && !s.ranByAll(u.file+"#"+u.name)
			asked[u] = is
		}
		return is
	}
	readers := map[string]string{}
	fm := s.in.Config.forDatabase(database).Database.FilesMap
	if fm != nil && s.in.Config.dbKind(c.Path) == "migration" {
		readers[fm.EmbeddedOpen], readers[fm.Migrate] = "reads the embedded migrations", "applies migrations"
	}
	for _, u := range ix.units {
		t := &u.text
		if len(u.embedded) > 0 && (fm == nil || !fm.Exclusive) {
			if why := u.holds(c.Path, ix.want.files, e); why != "" {
				e.trees[u] = why
			}
		}
		if r.opens && t.opens {
			e.named[u] = "opens a connection to a database, and " + r.every
			continue
		}
		if why := r.uses(t.named); why != "" {
			e.named[u] = "names " + why
		}
		if why := r.handed(u); why != "" {
			e.named[u] = first(e.named[u], "may hand the name of "+why+" to the code that sets a database up")
		}
		if why := e.loads(u); why != "" {
			e.named[u] = first(e.named[u], "may hand "+why+" to the code that sets a database up")
		}
		if why := u.opens(u.dir, &e.using); why != "" {
			e.named[u] = first(e.named[u], why)
		}
		why := first(t.unread(), s.kitCalls(ix, u, r, used))
		if t.folder != "" {
			why = first(why, "names "+t.folder)
		}
		if why = first(first(why, readers[u.file+"#"+u.name]), u.opens(u.dir, &e.unsure)); why != "" {
			e.read[u] = why
		}
	}
	return e
}

// ranByAll reports whether every recorded test that held a database ran the function.
func (s *selection) ranByAll(key string) bool {
	place, ok := s.ix.place[key]
	if !ok {
		return false
	}
	ran := map[int]bool{}
	for _, at := range s.ix.byFunc[place] {
		ran[at] = true
	}
	for at, t := range s.in.Map.Tests {
		if (t.DB != nil || len(t.DBs) > 0) && t.Passed && !ran[at] {
			return false
		}
	}
	return len(ran) > 0
}

// opens says which of the files the unit may open below the directory from, by a name
// that no text shows whole, with what its text does: the first of them; "" for none.
func (u *codeUnit) opens(from string, o *openable) string {
	at := len(o.files)
	if at == 0 {
		return ""
	}
	for _, p := range u.text.paths {
		near, under := o.among(from, p)
		for _, places := range [][]int{near, under} {
			for _, i := range places {
				if i >= at {
					break
				}
				if f := o.files[i]; !(f.db && u.setup) && f.takenBy(from, from == u.dir, p) {
					at = i
				}
			}
		}
	}
	if at == len(o.files) {
		return ""
	}
	return "may open " + o.files[at].path + ", which " + o.why[o.files[at]]
}

// holds says why a variable that embeds files counts for the changed file: it embeds
// that, or another of the database whose text uses what it touches, or may; "" where it
// does not.
func (u *codeUnit) holds(changed string, files []*usingFile, e *oldEvidence) string {
	if u.embeds(changed) {
		return "embeds " + changed
	}
	for _, f := range files {
		if why := first(e.using.why[f], e.unsure.why[f]); why != "" && f.db && u.embeds(f.path) {
			return "embeds " + f.path + ", which " + why
		}
	}
	return ""
}

// loads says of a unit that names or calls the code that sets a database up which file
// of the database it may hand to it by its name, with what the file does; "" for none.
func (e *oldEvidence) loads(u *codeUnit) string {
	if !u.names || u.setup {
		return ""
	}
	for _, v := range append([]*codeUnit{u}, u.next...) {
		if v != u && v.kind != unitConst && v.kind != unitVar {
			continue
		}
		for _, f := range v.text.loads {
			if why := first(e.using.why[f], e.unsure.why[f]); why != "" {
				return f.path + ", which " + why + ","
			}
		}
	}
	return ""
}

// handed returns an object that the file touches and whose name the unit holds
// as a text of its own, or names a constant or a variable for, where it names or
// calls the code that sets a database up, which may put the name into a statement, or
// has the library of the database read types by their names; "" for none.
func (r *dbReach) handed(u *codeUnit) string {
	if !u.names && !u.text.types {
		return ""
	}
	for _, v := range append([]*codeUnit{u}, u.next...) {
		if v != u && v.kind != unitConst && v.kind != unitVar {
			continue
		}
		for _, name := range sortedKeys(v.text.alone) {
			if why := r.touched(name); why != "" {
				return why
			}
		}
	}
	return ""
}

// kitCalls says why a call of the unit to the code that sets a database up may
// use what the file touches; "" where none may. What that code does is not
// read (oldEvidence), so the records answer for it: a recorded test must have run
// the function as it is now, and must not have used what the file touches. What
// they cannot answer for is a function that does another thing for another
// argument, so one that is handed any may not hold the name of what the file
// touches either, nor be handed a word of which it may make one.
func (s *selection) kitCalls(ix *codeIndex, u *codeUnit, r *dbReach, used map[int]bool) string {
	for _, call := range u.calls {
		does := ix.kitDoes(call.key)
		ran, without := false, false
		if place, ok := s.ix.place[call.key]; ok && !does.came {
			for _, at := range s.ix.byFunc[place] {
				if s.in.Map.Tests[at].Passed {
					ran, without = true, without || !used[at]
				}
			}
		}
		what := "calls " + show(call.key) + ", which sets a database up"
		switch {
		case call.dir == "." && !does.sends:
			// Known by its name alone, it is a method of many other types.
		case !ran:
			return what + " and which no recorded test ran as it is now"
		case !without:
			return what + ", and every recorded test that ran it used what the file touches"
		}
		if !call.told.picks {
			continue
		}
		for _, name := range sortedKeys(does.alone) {
			if why := r.touched(name); why != "" {
				return what + " and holds the name of " + why
			}
		}
		for _, text := range call.texts {
			if why := r.like(text); why != "" && does.open {
				return what + " and may make the name of " + why + " of " + strconv.Quote(text)
			}
		}
	}
	return ""
}

// lying returns the units that may open a file below dir that uses what the changed
// file touches, or may: a test runs in the folder of its package, so code elsewhere
// may open such a one for it.
func (e *oldEvidence) lying(ix *codeIndex, dir string) map[*codeUnit]string {
	found, linked := map[*codeUnit]string{}, ix.link(dir)
	for _, u := range ix.opening {
		if !u.partOf(dir, linked) {
			continue
		}
		if why := first(u.opens(dir, &e.using), u.opens(dir, &e.unsure)); why != "" {
			found[u] = why
		}
	}
	return found
}

// in returns, for the test binary of the package in dir, what says of the
// roots of a test (codeIndex.roots) which of the units they come to; "" for
// none.
func (e *oldEvidence) in(ix *codeIndex, dir string) func(roots []*codeUnit) string {
	type found struct {
		units map[*codeUnit]string
		by    []*codeUnit
	}
	lying := e.lying(ix, dir)
	walled := !ix.cfg.setupCode(dir + "/kit.go")
	named, read := e.named, ix.reached(dir, e.read, walled, false)
	if walled {
		// What the code that sets a database up calls of the others may do another
		// thing since a landing, in some of the tests alone.
		named = maps.Clone(named)
		for id, to := range read {
			if to == nil {
				continue
			}
			if u := ix.units[id]; u.kind == unitFunc && !u.setup && !u.test && named[u] == "" && e.anew(u) {
				named[u] = "came since the map was recorded, and can come to " + to.file + " " + to.name + ", which " + e.read[to]
			}
		}
	}
	all := []found{{named, ix.reached(dir, named, false, false)}, {e.read, read}, {lying, ix.reached(dir, lying, false, false)}, {e.trees, ix.reached(dir, e.trees, false, true)}}
	return func(roots []*codeUnit) string {
		for _, f := range all {
			for _, u := range roots {
				if to := f.by[u.id]; to != nil {
					return to.file + " " + to.name + ", which " + f.units[to]
				}
			}
		}
		return ""
	}
}
