// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"slices"
	"strings"
)

// What a migration or a fixture file touches, read from its SQL.
//
// The reading is of statements, not of the grammar: each statement is
// taken by its first words, and of each kind this file knows it takes the
// object the statement changes and the objects the change hangs new
// duties on (the tables a new foreign key refers to). Of a statement that
// makes or alters an object it also keeps the words, for all else the object
// may refer to (sqlRefers). A statement of a kind it does not know, or of a known kind in a form it does not know, makes
// the whole file unknown: the selection then runs every test that applied
// the file, as before this reading existed (dbuse.go).

// The classes of a name in a statement: which names of the catalog it may
// stand for.
const (
	classRelation = 'r' // a table, a view or a sequence
	classIndex    = 'i'
	classFunction = 'f'
	classType     = 't'
)

// The roles of a name in a statement.
const (
	// roleTouch: the statement changes the object, or rows of it.
	roleTouch = iota
	// roleRows: the statement updates or removes rows of the table, which
	// reaches the tables whose foreign keys refer to it, and so on down.
	roleRows
	// roleWrite: the statement writes rows of the table, so its triggers
	// run.
	roleWrite
	// roleParent: a new foreign key refers to the table.
	roleParent
	// roleCall: the statement calls the function, if it is one of the
	// database's own.
	roleCall
	// roleArgument: the statement hands the table to a function of
	// ArgumentFunctions.
	roleArgument
)

// sqlRef is one name of a statement with what the statement does to it.
type sqlRef struct {
	class byte
	role  int
	name  string
	// what is the statement, for a reason: "ALTER TABLE".
	what string
	// by is the function of a roleArgument.
	by string
}

// sqlMade is an object a statement makes.
type sqlMade struct {
	class byte
	// kind is the object's kind (KindTable, ...); for an index, table is
	// the name of its table.
	kind, name, table string
	// body is a function's body, where it is written as a string; opaque is
	// true for a function whose body is not.
	body   string
	opaque bool
}

// sqlTrigger is a trigger a statement makes: its table and its function.
type sqlTrigger struct {
	table, function string
}

// sqlWrite is one statement that writes rows (INSERT INTO, UPDATE, DELETE
// FROM): its table, the names it calls, and the relations it reads other
// than through its table. The refs of a file are flat; this keeps which
// call and which read belong to which table, for what Seed writes
// (dbuse.go, seedRoots).
type sqlWrite struct {
	target, what string
	// calls are the names the statement calls, each followed by "(", with
	// its schema where the call names one ("public.next_number").
	calls []string
	// reads are the relations named after FROM, JOIN, USING or TABLE that
	// are not called (INSERT ... SELECT ... FROM r, UPDATE ... FROM r,
	// DELETE ... USING r, a subquery's FROM r, TABLE r), and those that
	// follow a comma or a JOIN after a FROM item that is no plain name
	// (FROM (VALUES ...) v, r).
	reads []string
}

// sqlHook is what a statement may hang on a table, or on a domain, that
// runs when a row of it is written: a column's default, a check, a
// generated column, a policy's expression, a domain's check, the defaults
// LIKE copies. The catalog holds these as edges, which a changed file's
// statements do not give (declare): here they are kept as they stand, to be
// read against the names once every changed file is declared (dbuse.go,
// hooked).
type sqlHook struct {
	// class is classRelation for a table, classType for a domain; name is
	// its name, and what the statement.
	class      byte
	name, what string
	// calls are the names followed by "(", literals the string constants
	// that read as a name (nextval('s'), 't'::regclass), and names every
	// other name, which may be a column's type.
	calls, literals, names []string
	// computed names a call that takes a relation by a name it computes
	// (computedCalls); like is set where the statement says LIKE.
	computed string
	like     bool
}

// sqlRefers is a statement that makes or alters an object, as it stands.
// What the object refers to from then on is among the names of the
// statement: the tables behind REFERENCES and those a view reads, the type of
// a column, the functions and the sequences of a default, a check, a policy or
// an index, the function of a trigger. PostgreSQL refuses to drop these, and
// to alter some of them, so they reach the tests whose code does (dbuse.go,
// dbChange). Any name counts, that of a column too: it takes too much rather
// than too little, and few tests drop or alter anything.
type sqlRefers struct {
	// what is the statement, with the object it touches: "CREATE TABLE
	// archive_notes".
	what   string
	tokens []sqlToken
}

// computedCalls are the functions of the system that touch a relation by
// the name they are handed: a call whose first argument is no string
// constant touches a relation no name of the text says.
var computedCalls = map[string]bool{
	"nextval": true, "setval": true, "currval": true, "query_to_xml": true, "query_to_xml_and_xmlschema": true,
	"table_to_xml": true, "cursor_to_xml": true, "to_regclass": true,
}

// sqlFile is what one file's statements do.
type sqlFile struct {
	refs []sqlRef
	made []sqlMade
	// fks are the pairs [child, parent] of the foreign keys it adds;
	// triggers the triggers it makes.
	fks      [][2]string
	triggers []sqlTrigger
	// writes are its statements that write rows; hooks what it hangs on a
	// table or a domain that runs when rows are written.
	writes []sqlWrite
	hooks  []sqlHook
	// refers are its statements that make or alter an object.
	refers []sqlRefers
	// global says why every test that holds a database runs; full, why
	// every test runs; unknown, which statement was not understood.
	global, full, unknown string
}

// The argument functions (Database.ArgumentFunctions of the config) are
// the functions of the database a migration calls as a statement of their
// own, SELECT f('<table>'), and that change the table their argument names
// and nothing else. A function is believed only while the digest of its
// body in the map's catalog is the one the config gives: a migration that
// replaces it makes its calls unknown until the config is reviewed against
// the new body.

// cursor walks the tokens of one statement.
type cursor struct {
	t []sqlToken
	i int
}

func (c *cursor) done() bool { return c.i >= len(c.t) }

// word consumes the key word if it is next.
func (c *cursor) word(w string) bool {
	if c.i < len(c.t) && c.t[c.i].is(w) {
		c.i++
		return true
	}
	return false
}

// words consumes the key words if they are next, all or none.
func (c *cursor) words(ws ...string) bool {
	if c.i+len(ws) > len(c.t) {
		return false
	}
	for j, w := range ws {
		if !c.t[c.i+j].is(w) {
			return false
		}
	}
	c.i += len(ws)
	return true
}

func (c *cursor) punct(p string) bool {
	if c.i < len(c.t) && c.t[c.i].punct(p) {
		c.i++
		return true
	}
	return false
}

// name consumes a name, with its schema if it has one: "public.tasks".
func (c *cursor) name() (string, bool) {
	if c.i >= len(c.t) || !c.t[c.i].name() {
		return "", false
	}
	name := c.t[c.i].text
	c.i++
	for c.i+1 < len(c.t) && c.t[c.i].punct(".") && c.t[c.i+1].name() {
		name += "." + c.t[c.i+1].text
		c.i += 2
	}
	return name, true
}

// skipParens consumes a parenthesised group if one is next.
func (c *cursor) skipParens() {
	if c.i >= len(c.t) || !c.t[c.i].punct("(") {
		return
	}
	depth := 0
	for ; c.i < len(c.t); c.i++ {
		switch {
		case c.t[c.i].punct("("):
			depth++
		case c.t[c.i].punct(")"):
			depth--
			if depth == 0 {
				c.i++
				return
			}
		}
	}
}

// seek moves to just after the next key word w outside parentheses and
// reports whether there is one.
func (c *cursor) seek(w string) bool {
	depth := 0
	for j := c.i; j < len(c.t); j++ {
		switch {
		case c.t[j].punct("("):
			depth++
		case c.t[j].punct(")"):
			depth--
		case depth == 0 && c.t[j].is(w):
			c.i = j + 1
			return true
		}
	}
	return false
}

// has reports whether the key word stands anywhere from the cursor on.
func (c *cursor) has(w string) bool {
	for j := c.i; j < len(c.t); j++ {
		if c.t[j].is(w) {
			return true
		}
	}
	return false
}

// readSQLFile reads what the statements of a migration or fixture do.
func readSQLFile(src []byte) *sqlFile {
	f := &sqlFile{}
	tokens, ok := scanSQL(string(src))
	if !ok {
		f.unknown = "its text does not read to its end"
		return f
	}
	for _, statement := range splitStatements(tokens) {
		f.statement(&cursor{t: statement})
	}
	return f
}

// head words a statement's first words, for a reason.
func head(t []sqlToken) string {
	var words []string
	for _, tok := range t {
		if tok.kind != tokWord || len(words) == 3 {
			break
		}
		words = append(words, strings.ToUpper(tok.text))
	}
	if len(words) == 0 {
		return "a statement that starts with no key word"
	}
	return strings.Join(words, " ")
}

func (f *sqlFile) lost(c *cursor) {
	if f.unknown == "" {
		f.unknown = "the statement " + head(c.t) + " ..."
	}
}

func (f *sqlFile) touch(class byte, role int, name, what string) {
	f.refs = append(f.refs, sqlRef{class: class, role: role, name: name, what: what})
}

// statement reads one statement.
func (f *sqlFile) statement(c *cursor) {
	switch {
	case c.word("create"):
		f.referring(c, f.create)
	case c.word("alter"):
		f.referring(c, f.alter)
	case c.word("drop"):
		f.drop(c)
	case c.word("comment"):
		f.comment(c)
	case c.word("grant"), c.word("revoke"):
		f.grant(c)
	case c.words("insert", "into"):
		f.rows(c, "INSERT INTO", false)
	case c.word("update"):
		f.rows(c, "UPDATE", true)
	case c.words("delete", "from"):
		f.rows(c, "DELETE FROM", true)
	case c.word("truncate"):
		c.word("table")
		f.list(c, func(name string) {
			f.touch(classRelation, roleTouch, name, "TRUNCATE")
			f.touch(classRelation, roleRows, name, "TRUNCATE")
			f.touch(classRelation, roleWrite, name, "TRUNCATE")
		})
	case c.word("select"):
		f.call(c)
	case c.word("begin"), c.word("commit"), c.word("end"), c.words("start", "transaction"):
		// The frame of a transaction changes no object.
	case c.words("set", "local", "lock_timeout"), c.words("set", "local", "statement_timeout"),
		c.words("set", "lock_timeout"), c.words("set", "statement_timeout"):
		// How long the migration itself may wait: no object changes.
	case c.word("set"), c.word("reset"):
		f.full = "the statement " + head(c.t) + " changes a setting of the session that applies the migrations"
	default:
		f.lost(c)
	}
}

// referring reads a statement that makes or alters an object by read, and
// keeps its words where it touches one that read knows (sqlRefers).
func (f *sqlFile) referring(c *cursor, read func(*cursor)) {
	before := len(f.refs)
	read(c)
	if len(f.refs) > before {
		touched := f.refs[before]
		f.refers = append(f.refers, sqlRefers{what: touched.what + " " + touched.name, tokens: c.t})
	}
}

func (c *cursor) ifExists() { _ = c.words("if", "not", "exists") || c.words("if", "exists") }

func (f *sqlFile) create(c *cursor) {
	c.words("or", "replace")
	if c.word("temp") || c.word("temporary") || c.word("global") || c.word("local") {
		f.lost(c)
		return
	}
	c.word("unlogged")
	unique := c.word("unique")
	c.word("constraint")
	c.word("recursive")
	materialized := c.word("materialized")
	switch {
	case c.word("table"):
		c.ifExists()
		name, ok := c.name()
		if !ok || c.has("inherits") || c.words("partition", "of") {
			f.lost(c)
			return
		}
		f.made = append(f.made, sqlMade{class: classRelation, kind: KindTable, name: name})
		f.touch(classRelation, roleTouch, name, "CREATE TABLE")
		f.hook(c, classRelation, name, "CREATE TABLE")
		f.references(c, name, "CREATE TABLE")
	case c.word("index"):
		c.word("concurrently")
		c.ifExists()
		index := ""
		if !c.word("on") {
			var ok bool
			if index, ok = c.name(); !ok || !c.word("on") {
				f.lost(c)
				return
			}
		}
		c.word("only")
		table, ok := c.name()
		if !ok {
			f.lost(c)
			return
		}
		what := "CREATE INDEX"
		if unique {
			what = "CREATE UNIQUE INDEX"
		}
		if index != "" {
			f.made = append(f.made, sqlMade{class: classIndex, name: index, table: table})
		}
		f.touch(classRelation, roleTouch, table, what)
		// An index's expression runs when a row is written, as a default
		// does.
		f.hook(c, classRelation, table, what)
	case c.word("function"), c.word("procedure"):
		name, ok := c.name()
		if !ok {
			f.lost(c)
			return
		}
		made := sqlMade{class: classFunction, kind: KindFunction, name: name, opaque: true}
		c.skipParens()
		if c.seek("as") && !c.done() && c.t[c.i].kind == tokString {
			made.body, made.opaque = c.t[c.i].text, false
		}
		f.made = append(f.made, made)
		f.touch(classFunction, roleTouch, name, "CREATE FUNCTION")
	case c.word("trigger"), c.word("policy"):
		what := "CREATE " + strings.ToUpper(c.t[c.i-1].text)
		if _, ok := c.name(); !ok || !c.seek("on") {
			f.lost(c)
			return
		}
		table, ok := c.name()
		if !ok {
			f.lost(c)
			return
		}
		f.touch(classRelation, roleTouch, table, what)
		if what == "CREATE POLICY" {
			f.hook(c, classRelation, table, what)
		}
		if what == "CREATE TRIGGER" {
			trigger := sqlTrigger{table: table}
			// Its WHEN condition runs when a row is written, as a default
			// does: what it calls is hung on the table. The function it
			// executes is its edge (declare); the arguments handed to that
			// are text the function reads, which its body answers for.
			start := c.i
			found := c.seek("execute")
			end := len(c.t)
			if found {
				end = c.i - 1
			}
			f.hookIn(c.t[start:end], classRelation, table, what)
			if found && (c.word("function") || c.word("procedure")) {
				trigger.function, _ = c.name()
			}
			f.triggers = append(f.triggers, trigger)
		}
	case c.word("view"):
		c.ifExists()
		name, ok := c.name()
		if !ok {
			f.lost(c)
			return
		}
		kind := KindView
		if materialized {
			kind = KindTable
		}
		f.made = append(f.made, sqlMade{class: classRelation, kind: kind, name: name})
		f.touch(classRelation, roleTouch, name, "CREATE VIEW")
	case c.word("type"), c.word("domain"):
		domain := c.t[c.i-1].is("domain")
		name, ok := c.name()
		if !ok {
			f.lost(c)
			return
		}
		f.made = append(f.made, sqlMade{class: classType, kind: KindType, name: name})
		f.touch(classType, roleTouch, name, "CREATE TYPE")
		if domain {
			f.hook(c, classType, name, "CREATE DOMAIN")
		}
	case c.word("sequence"):
		c.ifExists()
		name, ok := c.name()
		if !ok {
			f.lost(c)
			return
		}
		f.made = append(f.made, sqlMade{class: classRelation, kind: KindSequence, name: name})
		f.touch(classRelation, roleTouch, name, "CREATE SEQUENCE")
	case c.word("schema"), c.word("extension"):
		f.full = "the statement " + head(c.t) + " changes what every name of the database is read against"
	case c.word("role"), c.word("user"), c.word("group"):
		f.global = "the statement " + head(c.t) + " changes a role"
	default:
		f.lost(c)
	}
}

// references notes the tables the rest of a statement refers to by a new
// foreign key of child.
func (f *sqlFile) references(c *cursor, child, what string) {
	for ; c.i < len(c.t); c.i++ {
		if !c.t[c.i].is("references") {
			continue
		}
		c.i++
		parent, ok := c.name()
		if !ok {
			f.lost(c)
			return
		}
		c.i--
		f.fks = append(f.fks, [2]string{child, parent})
		f.touch(classRelation, roleParent, parent, what+" "+child)
	}
}

func (f *sqlFile) alter(c *cursor) {
	materialized := c.word("materialized")
	switch {
	case c.word("table"):
		c.ifExists()
		c.word("only")
		name, ok := c.name()
		if !ok || c.has("inherit") || c.has("schema") {
			f.lost(c)
			return
		}
		f.touch(classRelation, roleTouch, name, "ALTER TABLE")
		f.hook(c, classRelation, name, "ALTER TABLE")
		for j := c.i; j+2 < len(c.t); j++ {
			switch {
			case (c.t[j].is("attach") || c.t[j].is("detach")) && c.t[j+1].is("partition"):
				at := &cursor{t: c.t, i: j + 2}
				if part, ok := at.name(); ok {
					f.touch(classRelation, roleTouch, part, "ALTER TABLE")
				} else {
					f.lost(c)
				}
			case c.t[j].is("rename") && c.t[j+1].is("to"):
				at := &cursor{t: c.t, i: j + 2}
				if renamed, ok := at.name(); ok {
					f.made = append(f.made, sqlMade{class: classRelation, kind: KindTable, name: renamed})
				}
			}
		}
		f.references(c, name, "ALTER TABLE")
	case c.word("index"):
		c.ifExists()
		name, ok := c.name()
		if !ok || name == "all" {
			f.lost(c)
			return
		}
		f.touch(classIndex, roleTouch, name, "ALTER INDEX")
	case c.word("function"), c.word("procedure"), c.word("routine"):
		c.ifExists()
		name, ok := c.name()
		if !ok {
			f.lost(c)
			return
		}
		f.touch(classFunction, roleTouch, name, "ALTER FUNCTION")
	case c.word("trigger"), c.word("policy"):
		what := "ALTER " + strings.ToUpper(c.t[c.i-1].text)
		c.ifExists()
		if _, ok := c.name(); !ok || !c.word("on") {
			f.lost(c)
			return
		}
		table, ok := c.name()
		if !ok {
			f.lost(c)
			return
		}
		f.touch(classRelation, roleTouch, table, what)
		if what == "ALTER POLICY" {
			f.hook(c, classRelation, table, what)
		}
	case c.word("view"), c.word("sequence"):
		what := "ALTER " + strings.ToUpper(c.t[c.i-1].text)
		c.ifExists()
		name, ok := c.name()
		if !ok || c.has("schema") {
			f.lost(c)
			return
		}
		f.touch(classRelation, roleTouch, name, what)
	case c.word("type"), c.word("domain"):
		domain := c.t[c.i-1].is("domain")
		name, ok := c.name()
		if !ok || c.has("schema") {
			f.lost(c)
			return
		}
		f.touch(classType, roleTouch, name, "ALTER TYPE")
		if domain {
			f.hook(c, classType, name, "ALTER DOMAIN")
		}
	case !materialized && (c.words("default", "privileges") || c.word("role") || c.word("user") || c.word("group")):
		f.global = "the statement " + head(c.t) + " changes what a role may do"
	case !materialized && (c.word("schema") || c.word("extension") || c.word("database") || c.word("system")):
		f.full = "the statement " + head(c.t) + " changes what every name or setting of the database is read against"
	default:
		f.lost(c)
	}
}

func (f *sqlFile) drop(c *cursor) {
	c.word("materialized")
	c.word("foreign")
	switch {
	case c.word("table"), c.word("view"), c.word("sequence"):
		what := "DROP " + strings.ToUpper(c.t[c.i-1].text)
		c.ifExists()
		f.list(c, func(name string) { f.touch(classRelation, roleTouch, name, what) })
	case c.word("index"):
		c.word("concurrently")
		c.ifExists()
		f.list(c, func(name string) { f.touch(classIndex, roleTouch, name, "DROP INDEX") })
	case c.word("function"), c.word("procedure"), c.word("routine"):
		c.ifExists()
		f.list(c, func(name string) { f.touch(classFunction, roleTouch, name, "DROP FUNCTION") })
	case c.word("trigger"), c.word("policy"):
		what := "DROP " + strings.ToUpper(c.t[c.i-1].text)
		c.ifExists()
		if _, ok := c.name(); !ok || !c.word("on") {
			f.lost(c)
			return
		}
		table, ok := c.name()
		if !ok {
			f.lost(c)
			return
		}
		f.touch(classRelation, roleTouch, table, what)
	case c.word("type"), c.word("domain"):
		c.ifExists()
		f.list(c, func(name string) { f.touch(classType, roleTouch, name, "DROP TYPE") })
	case c.word("role"), c.word("user"), c.word("group"), c.word("owned"):
		f.global = "the statement " + head(c.t) + " changes a role"
	case c.word("schema"), c.word("extension"):
		f.full = "the statement " + head(c.t) + " changes what every name of the database is read against"
	default:
		f.lost(c)
	}
}

// list reads names separated by commas, each with the arguments of a
// function after it if it has them, up to a closing key word or the
// statement's end, and hands each to note.
func (f *sqlFile) list(c *cursor, note func(string)) {
	for {
		c.word("only")
		name, ok := c.name()
		if !ok {
			f.lost(c)
			return
		}
		c.punct("*")
		c.skipParens()
		note(name)
		if !c.punct(",") {
			break
		}
	}
	for !c.done() {
		switch {
		case c.word("cascade"), c.word("restrict"), c.words("restart", "identity"), c.words("continue", "identity"):
		case c.t[c.i].is("to"), c.t[c.i].is("from"):
			return
		default:
			f.lost(c)
			return
		}
	}
}

// comment reads COMMENT ON <kind> <name> IS ...: it changes what the
// catalog says of the object.
func (f *sqlFile) comment(c *cursor) {
	if !c.word("on") {
		f.lost(c)
		return
	}
	c.word("materialized")
	c.word("foreign")
	switch {
	case c.word("table"), c.word("view"), c.word("sequence"):
		if name, ok := c.name(); ok {
			f.touch(classRelation, roleTouch, name, "COMMENT ON")
			return
		}
	case c.word("index"):
		if name, ok := c.name(); ok {
			f.touch(classIndex, roleTouch, name, "COMMENT ON")
			return
		}
	case c.word("column"):
		if name, ok := c.name(); ok && strings.Contains(name, ".") {
			f.touch(classRelation, roleTouch, name[:strings.LastIndexByte(name, '.')], "COMMENT ON COLUMN")
			return
		}
	case c.word("function"), c.word("procedure"), c.word("routine"):
		if name, ok := c.name(); ok {
			f.touch(classFunction, roleTouch, name, "COMMENT ON")
			return
		}
	case c.word("type"), c.word("domain"):
		if name, ok := c.name(); ok {
			f.touch(classType, roleTouch, name, "COMMENT ON")
			return
		}
	case c.word("constraint"), c.word("trigger"), c.word("policy"):
		if _, ok := c.name(); ok && c.word("on") && !c.word("domain") {
			if name, ok := c.name(); ok {
				f.touch(classRelation, roleTouch, name, "COMMENT ON")
				return
			}
		}
	}
	f.lost(c)
}

// grant reads GRANT and REVOKE. A right on named tables, sequences,
// functions or types changes those objects; anything wider, and a role
// given to a role, changes what a role may do everywhere.
func (f *sqlFile) grant(c *cursor) {
	what := strings.ToUpper(c.t[0].text)
	if !c.seek("on") {
		f.global = "the statement " + what + " gives or takes a role"
		return
	}
	class := byte(classRelation)
	switch {
	case c.word("table"), c.word("sequence"):
	case c.word("function"), c.word("procedure"), c.word("routine"):
		class = classFunction
	case c.word("type"), c.word("domain"):
		class = classType
	case c.word("all"), c.word("schema"), c.word("database"), c.word("language"), c.word("tablespace"),
		c.word("foreign"), c.word("large"), c.word("parameter"):
		f.global = "the statement " + what + " changes a right wider than named objects"
		return
	}
	f.list(c, func(name string) { f.touch(class, roleTouch, name, what) })
}

// rows reads INSERT INTO, UPDATE and DELETE FROM: the statement writes rows
// of its table.
func (f *sqlFile) rows(c *cursor, what string, changes bool) {
	c.word("only")
	name, ok := c.name()
	if !ok {
		f.lost(c)
		return
	}
	f.touch(classRelation, roleTouch, name, what)
	f.touch(classRelation, roleWrite, name, what)
	if changes {
		f.touch(classRelation, roleRows, name, what)
	}
	f.calls(c, what)
	w := sqlWrite{target: name, what: what, reads: reads(c.t[c.i:])}
	for j := c.i; j+1 < len(c.t); j++ {
		if !c.t[j].name() || !c.t[j+1].punct("(") {
			continue
		}
		// A call by its schema keeps it: public.next_number( is
		// next_number of public, never of another schema.
		called := c.t[j].text
		if j > 0 && c.t[j-1].punct(".") {
			if j < 2 || !c.t[j-2].name() {
				continue
			}
			called = c.t[j-2].text + "." + called
		}
		w.calls = append(w.calls, called)
	}
	f.writes = append(f.writes, w)
}

// reads returns the relations a statement's tokens read: the name after
// FROM, JOIN, USING or TABLE that is not called, and the one after a comma
// or a JOIN that follows a FROM item that is no plain name. A word that only
// stands there in a function's arguments (EXTRACT(EPOCH FROM at)) is read
// as a relation too: it costs a narrowing, never a test.
func reads(t []sqlToken) []string {
	var out []string
	// item reads the FROM item at j: a name that is not called is a read.
	// It returns where the item ends, its alias and the alias's columns
	// left out, and whether it was a plain name.
	item := func(j int) (int, bool) {
		at := &cursor{t: t, i: j}
		switch {
		case at.done():
			return at.i, false
		case at.t[at.i].punct("("):
			at.skipParens()
		case at.t[at.i].name():
			name, _ := at.name()
			if at.punct("(") {
				at.i--
				at.skipParens()
				break
			}
			if !slices.Contains(out, name) {
				out = append(out, name)
			}
			return at.i, true
		default:
			return at.i, true
		}
		at.word("as")
		if !at.done() && at.t[at.i].name() && !joins(at.t[at.i]) && !clauseWord(at.t[at.i]) {
			at.i++
			at.skipParens()
		}
		return at.i, false
	}
	for j := 0; j+1 < len(t); j++ {
		if !t[j].is("from") && !t[j].is("join") && !t[j].is("using") && !t[j].is("table") {
			continue
		}
		next, plain := item(j + 1)
		for !plain && next < len(t) && (t[next].punct(",") || joins(t[next])) {
			for next < len(t) && joins(t[next]) && !t[next].is("join") {
				next++
			}
			if next >= len(t) {
				break
			}
			next, plain = item(next + 1)
		}
	}
	return out
}

// joins reports whether the token starts or ends the words of a join.
func joins(t sqlToken) bool {
	for _, w := range []string{"join", "inner", "left", "right", "full", "cross", "natural", "outer", "lateral"} {
		if t.is(w) {
			return true
		}
	}
	return false
}

// clauseWord reports whether the token starts a clause after a FROM item.
func clauseWord(t sqlToken) bool {
	for _, w := range []string{"where", "group", "having", "order", "limit", "offset", "returning", "on", "window", "union", "except", "intersect", "for", "fetch", "values", "select", "do"} {
		if t.is(w) {
			return true
		}
	}
	return false
}

// hook keeps what the rest of a statement may hang on the table or domain
// name, as it stands (sqlHook).
func (f *sqlFile) hook(c *cursor, class byte, name, what string) {
	f.hookIn(c.t[c.i:], class, name, what)
}

// hookIn is hook for the tokens t of a statement.
func (f *sqlFile) hookIn(t []sqlToken, class byte, name, what string) {
	h := sqlHook{class: class, name: name, what: what}
	for j, tok := range t {
		called := j+1 < len(t) && t[j+1].punct("(")
		switch {
		case tok.is("like"):
			h.like = true
		case tok.kind == tokString && identifierLike(tok.text):
			h.literals = append(h.literals, tok.text)
		case tok.name() && called:
			h.calls = append(h.calls, tok.text)
			if computedCalls[tok.text] && !constantArgument(t[j+2:]) {
				h.computed = first(h.computed, tok.text)
			}
		case tok.name():
			name := tok.text
			if j+2 < len(t) && t[j+1].punct(".") && t[j+2].name() {
				name += "." + t[j+2].text
			}
			h.names = append(h.names, name)
		}
	}
	f.hooks = append(f.hooks, h)
}

// constantArgument reports whether the tokens of a call's arguments start
// with a string constant that is the whole first argument, cast or not:
// 's', 's'::regclass.
func constantArgument(t []sqlToken) bool {
	if len(t) < 2 || t[0].kind != tokString {
		return false
	}
	at := 1
	if t[at].punct("::") && at+1 < len(t) && t[at+1].name() {
		at += 2
	}
	return at < len(t) && (t[at].punct(")") || t[at].punct(","))
}

// calls notes every name that is called in the rest of the statement: a
// function of the database's own may write.
func (f *sqlFile) calls(c *cursor, what string) {
	for j := c.i; j+1 < len(c.t); j++ {
		if c.t[j].name() && c.t[j+1].punct("(") && (j == 0 || !c.t[j-1].punct(".")) {
			f.touch(classFunction, roleCall, c.t[j].text, what)
		}
	}
}

// call reads SELECT f('<table>', ...) for a function of
// ArgumentFunctions: the first argument a string that names the table, cast
// or not, and every other a constant, by its place or by its name
// (name => 'value'), which the review of the function vouches changes no
// other table. Any other SELECT is not understood.
func (f *sqlFile) call(c *cursor) {
	fn, ok := c.name()
	if !ok || !c.punct("(") || c.done() || c.t[c.i].kind != tokString {
		f.lost(c)
		return
	}
	table := c.t[c.i].text
	c.i++
	c.cast()
	for c.punct(",") {
		if c.i+2 < len(c.t) && c.t[c.i].name() && c.t[c.i+1].punct("=") && c.t[c.i+2].punct(">") {
			c.i += 3
		}
		if !c.constant() {
			f.lost(c)
			return
		}
	}
	if !c.punct(")") || !c.done() {
		f.lost(c)
		return
	}
	bare := fn[strings.LastIndexByte(fn, '.')+1:]
	f.refs = append(f.refs, sqlRef{class: classRelation, role: roleArgument, name: table, what: "SELECT " + bare, by: bare})
}

// cast consumes a cast to a type named by one word, '<text>'::regclass,
// if it is next.
func (c *cursor) cast() {
	if c.i+1 < len(c.t) && c.t[c.i].punct("::") && c.t[c.i+1].name() {
		c.i += 2
	}
}

// constant consumes a constant, cast or not: a string, a number, true,
// false or null.
func (c *cursor) constant() bool {
	if c.done() {
		return false
	}
	switch t := c.t[c.i]; {
	case t.kind == tokString, t.kind == tokNumber, t.is("true"), t.is("false"), t.is("null"):
		c.i++
		c.cast()
		return true
	}
	return false
}
