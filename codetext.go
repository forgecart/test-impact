// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"path"
	"slices"
	"strings"
)

// What the texts of a declaration say of a database (codenames.go): which of
// the names that a changed file of a database reaches a test by (olduse.go) its
// statements hold, and whether one of its statements is not all there.
//
// A text is a string constant, or one put together from constants and other
// values, with a hole for each value (joined). It is read as SQL where it
// holds one of sqlWords. The name of a relation then counts where a relation
// can stand: after FROM, JOIN, INTO, UPDATE and the like, in the list that
// follows one of them, in quotes, after a cast, and as the text's first word,
// for the text may go on from another. The name of a function, a type or an
// index counts wherever it stands.
//
// Where a hole or the text's end stands in the place of a relation ("FROM {}"),
// no reading shows the statement whole, and it may use any relation: the name
// that is put in needs no reading of its own, wherever it comes from. Only the
// code that sets a database up is not read so (oldEvidence), so a name that
// stands alone counts where it may be handed there (dbReach.handed).

// sought is what a reading of the code looks for in the texts.
type sought struct {
	// relations, functions and others (types and indexes) are the names, in
	// small letters and without their schema; odd are those with a byte other
	// than a letter, a digit, "_" and "$", and schemas the schemas a name may
	// stand behind.
	relations, functions, others, schemas map[string]bool
	odd                                   []string
	// files are the files of the tree that no database is made from and whose text
	// uses one of the names, or may (usingFiles), and holders the names of the
	// folders that hold one; changed are the changed files of a database, and
	// folders the folders they lie in.
	files            []*usingFile
	holders, folders map[string]bool
	changed          []string
	// linked are the packages that some test binary of the module linked when
	// the map was recorded, those outside the workspace among them.
	linked map[string]bool
}

// codeText is what the texts of a unit say.
type codeText struct {
	// named are the names that its statements hold, set for a relation that
	// one of them may remove rows of, or whose key it may change (removals).
	named map[string]bool
	// alone are the names that are a text of its own, and nothing else: such
	// a one may be handed on for a statement.
	alone map[string]bool
	// open is the part of a statement that is not all there. loose is one that
	// may be prose or the name of a command ("read from {}", "FROM "), and part
	// is set where another text is the part of a statement (unmade).
	open, loose string
	part        bool
	// blind says why else what the unit does with a database cannot be read
	// off its texts; "" where it can.
	blind string
	// folder is a folder or a file of a database that it opens by its path.
	folder string
	// paths are the texts by which it may open a file of SQL or of rows, whole or
	// not: a folder that holds one of sought.files, a pattern, a name or the end
	// of one (".sql").
	paths []string
	// opens is set where it opens a connection to a database, and sends where
	// it may send a statement at all; looks where it, or a library that it uses,
	// looks at the type of a value.
	opens, sends, looks bool
}

// unmade returns the part of a statement of the unit that is not all there; ""
// for none.
func (t *codeText) unmade() string {
	if t.open == "" && t.part {
		return t.loose
	}
	return t.open
}

// unread says why what the text does with a database cannot be read off it; "" where
// it can.
func (t *codeText) unread() string {
	if t.blind == "" && t.unmade() != "" {
		return "has a statement that takes a name when it is made (" + t.unmade() + ")"
	}
	return t.blind
}

// sendingMethods are the methods and functions by which the libraries of a database
// send a statement or open a connection.
var sendingMethods = []string{
	"Exec", "ExecContext", "Query", "QueryContext", "QueryRow", "QueryRowContext", "Prepare", "PrepareContext", "SendBatch", "CopyFrom",
	"Begin", "BeginTx", "BeginFunc", "BeginTxFunc", "Acquire", "AcquireFunc", "AcquireAllIdle", "Conn", "Ping", "PingContext", "Connect", "Get", "Select",
}

// hole stands in a text for what is put in when the text is made.
const hole = '\x00'

// showHoles returns a part of a text for a reason.
func showHoles(s string) string {
	return strings.ReplaceAll(strings.Join(strings.Fields(s), " "), string(hole), "{}")
}

// statementMakers are parts of the import paths of the libraries that make
// statements of Go values or of files of rows: the name of the table is a type's,
// a word handed to a function of theirs, or a file's.
var statementMakers = []string{
	"gorm.io/", "/gorm", "xorm.io/", "/xorm", "uptrace/bun", "go-pg/pg", "entgo.io/ent", "facebook/ent", "/sqlboiler", "/squirrel", "/goqu", "sqlbuilder",
	"go-jet/jet", "/gorp", "upper/db", "gobuffalo/pop", "beego/orm", "client/orm", "stephenafamo/bob", "gocraft/dbr", "go-rel/rel", "bokwoon95/sq", "leporo/sqlf",
	"/testfixtures", "/polluter",
}

// databaseLibrary reports whether the package opens connections to a
// database.
func databaseLibrary(from string) bool {
	return from == "database/sql" || strings.Contains(from, "pgx") || strings.HasSuffix(from, "/pq")
}

// outside notes that the unit takes name of the package from, which is not
// the workspace's.
func (w *sought) outside(t *codeText, from, name string) {
	switch {
	case from == "os/exec" && (strings.HasPrefix(name, "Command") || name == "Cmd"), from == "plugin", name == "StartProcess", from == "syscall" && strings.HasSuffix(name, "Exec"):
		t.blind = first(t.blind, "starts code of another binary ("+from+"."+name+")")
	case databaseLibrary(from):
		t.sends = true
		t.opens = t.opens || strings.HasPrefix(name, "Open") || strings.HasPrefix(name, "Connect") || strings.HasPrefix(name, "New")
	case slices.ContainsFunc(statementMakers, func(part string) bool { return strings.Contains(from, part) }):
		t.blind, t.looks = first(t.blind, "has "+from+" make its statements"), true
	case from == "reflect":
		t.looks = true
	}
	if host, _, _ := strings.Cut(from, "/"); strings.Contains(host, ".") && !databaseLibrary(from) && !w.linked[from] {
		// What it sends by itself, no recorded test can have shown.
		t.blind = first(t.blind, "uses "+from+", which no test binary linked when the map was recorded")
	}
}

func (t *codeText) note(name string, removes bool) {
	if t.named == nil {
		t.named = map[string]bool{}
	}
	t.named[name] = t.named[name] || removes
}

// textWord is a word of a text: letters, digits, "_", "$", "." and holes.
type textWord struct {
	// text is the word in small letters; start and end are its place.
	text       string
	start, end int
}

func textWords(s string) []textWord {
	var words []textWord
	for i := 0; i < len(s); {
		if !textByte(s[i]) {
			i++
			continue
		}
		j := i + 1
		for j < len(s) && textByte(s[j]) {
			j++
		}
		words = append(words, textWord{lowerASCII(s[i:j]), i, j})
		i = j
	}
	return words
}

func textByte(c byte) bool {
	return c == '_' || c == '$' || c == '.' || c == hole || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// lowerASCII is strings.ToLower for the letters that SQL folds: a name keeps
// its place in the text.
func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// verbWords are the words that say what a statement does with the relations
// after its FROM.
var verbWords = map[string]bool{
	"select": true, "insert": true, "update": true, "delete": true, "truncate": true, "merge": true, "copy": true, "lock": true,
	"create": true, "alter": true, "drop": true, "table": true,
}

// text reads one text of a unit.
func (w *sought) text(t *codeText, s string) {
	if strings.Contains(s, "--") || strings.Contains(s, "/*") {
		// A comment may stand between FROM and the name; what looks like one
		// may stand in quotes too.
		w.read(t, uncommented(s))
	}
	w.read(t, s)
	for _, name := range w.odd {
		if strings.Contains(strings.ToLower(s), name) {
			t.note(name, true)
		}
	}
}

// uncommented returns a text of SQL with a space for each comment.
func uncommented(s string) string {
	var b strings.Builder
	for s != "" {
		at, end := len(s), len(s)
		if i := strings.Index(s, "--"); i >= 0 {
			at, end = i, len(s)
			if j := strings.IndexByte(s[i:], '\n'); j >= 0 {
				end = i + j
			}
		}
		if i := strings.Index(s, "/*"); i >= 0 && i < at {
			at, end = i, i+strings.Index(s[i:], "*/")+len("*/")
		}
		b.WriteString(s[:at])
		b.WriteByte(' ')
		s = s[end:]
	}
	return b.String()
}

// single notes a text that is the name of an object and nothing else, or that
// can be one with what is put in for its holes, where it shows three letters
// of it.
func (w *sought) single(t *codeText, words []textWord) {
	if len(words) != 1 {
		return
	}
	part := w.nameIn(words[0].text)
	holes := strings.Count(part, string(hole))
	for _, names := range []map[string]bool{w.relations, w.functions, w.others} {
		if names[part] {
			t.alone = with(t.alone, part)
		}
		if holes == 0 || len(part)-holes < 3 {
			continue
		}
		for name := range names {
			if spells(part, name) {
				t.alone = with(t.alone, name)
			}
		}
	}
}

// words returns the names that stand as words in a file of rows. Who reads such a
// file may remove the rows of a table before it writes them.
func (w *sought) words(s string) map[string]bool {
	found := map[string]bool{}
	for _, x := range textWords(s) {
		if name := w.nameIn(x.text); w.relations[name] || w.functions[name] || w.others[name] {
			found[name] = true
		}
	}
	return found
}

func with(names map[string]bool, name string) map[string]bool {
	if names == nil {
		names = map[string]bool{}
	}
	names[name] = true
	return names
}

func (w *sought) read(t *codeText, s string) {
	words := textWords(s)
	w.single(t, words)
	sql, verb, loose := false, false, false
	for _, x := range words {
		sql, verb = sql || sqlWords[x.text] || keepingWords[x.text], verb || verbWords[x.text]
		loose = loose || x.text == "rowtype" || x.text == "setof"
	}
	var removed map[string]bool
	if sql {
		removed = removals(s)
	}
	for i, x := range words {
		part, called := w.nameIn(x.text), strings.HasPrefix(strings.TrimLeft(s[x.end:], " \t\r\n"), "(")
		if (sql || called) && (w.functions[part] || w.others[part]) {
			t.note(part, false)
		}
		if !sql {
			if w.relations[part] && strings.HasPrefix(strings.TrimLeft(s, " \t\r\n"), ",") {
				// A list that goes on from another text.
				t.note(part, true)
			}
			continue
		}
		for _, word := range strings.Split(x.text, ".") {
			// "pg_get_serial_sequence($1, 'id')" takes its table from elsewhere.
			if catalogWords[word] || word == "pg_get_serial_sequence" && !strings.HasPrefix(strings.TrimLeft(s[x.end:], " \t\r\n("), "'") {
				t.blind = first(t.blind, "reads the catalog ("+word+")")
			}
		}
		if !loose && !relationAt(s, words, i) {
			continue
		}
		if w.relations[part] {
			// "FROM tasks" without a verb may go on from DELETE.
			t.note(part, removed[part] || !verb && i > 0 && words[i-1].text == "from")
		} else if strings.ContainsRune(part, hole) && strings.Trim(part, string(hole)) != "" {
			// A name put together, of which this shows a part.
			for name := range w.relations {
				if spells(part, name) {
					t.note(name, true)
				}
			}
		}
	}
	if sql {
		open, loose := openName(s, words)
		t.sends, t.open, t.loose = true, first(t.open, open), first(t.loose, loose)
		t.part = t.part || loose == "" && (strings.TrimSpace(s) != s || len(words) == 1)
	}
}

// nameIn returns the part of a word that can name an object: the word, what
// stands behind a schema in it, or what stands before a column.
func (w *sought) nameIn(word string) string {
	parts := strings.Split(strings.Trim(word, "."), ".")
	if len(parts) > 1 && (w.schemas[parts[0]] || strings.ContainsRune(parts[0], hole)) {
		return parts[1]
	}
	return parts[0]
}

// keepingWords are the words of the statements that keep a relation in order, and
// that hold none of sqlWords ("REFRESH MATERIALIZED VIEW totals").
var keepingWords = map[string]bool{"materialized": true, "analyze": true, "vacuum": true, "reindex": true}

// relationBefore are the words of SQL after which a relation can stand.
var relationBefore = map[string]bool{
	"from": true, "join": true, "into": true, "update": true, "table": true, "truncate": true, "references": true, "using": true,
	"view": true, "sequence": true, "on": true, "only": true, "copy": true, "lock": true, "analyze": true, "vacuum": true,
	"cluster": true, "like": true, "inherits": true, "of": true, "exists": true, "concurrently": true, "full": true, "verbose": true, "partition": true,
}

// listBefore are the words that say what a list of SQL holds: relations where
// the value is set.
var listBefore = map[string]bool{
	"from": true, "using": true, "truncate": true, "table": true, "view": true, "sequence": true, "lock": true, "on": true, "only": true,
	"select": false, "where": false, "set": false, "values": false, "by": false, "returning": false, "into": false, "distinct": false, "in": false,
}

// relationAt reports whether a relation can stand where the word at i of a
// text of SQL stands.
func relationAt(s string, words []textWord, i int) bool {
	if i == 0 {
		return true
	}
	gap := s[words[i-1].end:words[i].start]
	between := strings.Trim(gap, " \t\r\n\"`")
	switch {
	case words[i-1].text == ".":
		// "schema"."name".
		return relationAt(s, words, max(0, i-2))
	case between == "" && words[i-1].text == "as" && strings.HasPrefix(strings.TrimLeft(s[words[i].end:], " \t\r\n"), ")"):
		// "CAST(NULL AS tasks)": the type of a row.
		return slices.ContainsFunc(words[:i], func(x textWord) bool { return x.text == "cast" })
	case strings.Trim(between, " \t\r\n(") == "":
		// "FROM ((tasks JOIN": as many as the joins behind it need.
		return relationBefore[words[i-1].text]
	case strings.HasSuffix(gap, "'") && strings.HasPrefix(s[words[i].end:], "'"), strings.HasSuffix(between, "::"):
		return true
	case !strings.HasSuffix(between, ","):
		return false
	}
	// A list: the word that says what it holds stands before it, outside the
	// parentheses that close on the way. One in parentheses is of columns or of
	// arguments.
	depth := 0
	for j := i - 1; j >= 0; j-- {
		gap = s[words[j].end:words[j+1].start]
		if depth += strings.Count(gap, ")") - strings.Count(gap, "("); depth < 0 {
			return false
		}
		if holds, ok := listBefore[words[j].text]; ok && depth == 0 {
			return holds
		}
	}
	return true
}

// openAfter are the words of SQL that the name of a relation follows, each
// with those one of which must stand before it, or after it, in a text in
// small letters for the text to be read as SQL there: "read from {}" is none.
var openAfter = map[string]struct{ before, after []string }{
	"from":       {[]string{"select", "delete"}, []string{"join", "where", "returning", "limit"}},
	"join":       {[]string{"select", "from"}, []string{"on", "where"}},
	"into":       {[]string{"insert"}, nil},
	"update":     {nil, []string{"set", "returning"}},
	"table":      {[]string{"create", "alter", "drop", "truncate", "lock", "comment", "analyze"}, nil},
	"truncate":   {nil, []string{"cascade", "restart"}},
	"references": {[]string{"foreign", "constraint", "key"}, nil},
	"using":      {[]string{"delete", "merge", "join"}, nil},
	"view":       {[]string{"create", "drop", "alter", "refresh"}, nil},
	"sequence":   {[]string{"create", "drop", "alter"}, nil},
	"lock":       {nil, []string{"mode"}},
	"copy":       {nil, []string{"from", "to", "stdin", "stdout"}},
}

// openName returns the part of a text of SQL in which something else stands in
// the place of a relation's name, or of a called function's, and is put in
// when the statement is made ("FROM {}", "SELECT {}(", "FROM {{.Table}}"), or
// where the text ends there ("INSERT INTO "); "" where none does. loose is the
// first that the text does not show to be one of a statement, where the text
// starts with it: in small letters without another word of one, or a word by
// itself.
func openName(s string, words []textWord) (open, loose string) {
	for i, x := range words {
		if strings.ContainsRune(x.text, hole) && strings.HasPrefix(s[x.end:], "(") {
			// A function's.
			return showHoles(s[words[max(0, i-1)].start:x.end]) + "(", ""
		}
		beside, ok := openAfter[x.text]
		if !ok || x.text == "update" && i > 0 && slices.Contains([]string{"for", "key", "do", "on"}, words[i-1].text) {
			continue
		}
		j := i + 1
		for j < len(words) && slices.Contains([]string{"if", "not", "exists", "only", "concurrently", "table"}, words[j].text) && strings.TrimSpace(s[words[j-1].end:words[j].start]) == "" {
			j++
		}
		gap, end := s[words[j-1].end:], len(s)
		if j < len(words) {
			gap, end = s[words[j-1].end:words[j].start], words[j].end
		}
		stands, capitals := strings.Trim(gap, " \t\r\n\""), s[x.start:x.end] == strings.ToUpper(x.text)
		switch {
		case stands != "" && strings.ContainsRune("{%@?#<[!~^&|", rune(stands[0])), stands == ":" && !strings.HasSuffix(gap, " "):
			// A placeholder: the name of none starts so.
		case stands != "" || j < len(words) && !putIn(s[words[j].start:words[j].end]):
			continue
		case gap == "" && (x.text != "from" && x.text != "join" && x.text != "into" || i == 0 && !capitals):
			// The name of a command ("DROP TABLE"), or a word like any other.
			continue
		}
		if x.text != "copy" && len(words) > 1 && capitals || slices.ContainsFunc(words[:i], func(y textWord) bool { return slices.Contains(beside.before, y.text) }) ||
			slices.ContainsFunc(words[i+1:], func(y textWord) bool { return slices.Contains(beside.after, y.text) }) {
			return showHoles(s[x.start:end]), ""
		}
		if i == 0 || slices.Contains([]string{"left", "right", "inner", "outer", "full", "cross"}, words[i-1].text) {
			loose = first(loose, showHoles(s[x.start:end]))
		}
	}
	return "", loose
}

// putIn reports whether a word where a name stands is none: a hole, "$TABLE",
// "__TABLE__", or a schema whose table is to come ("public.").
func putIn(word string) bool {
	name := word[strings.LastIndexByte(word, '.')+1:]
	return strings.Trim(name, string(hole)) == "" || strings.HasPrefix(word, "$") || strings.HasPrefix(word, "__")
}

// removals returns the relations, by bare name, that a text of SQL removes
// rows of, or whose key it may change, by which the rows of other tables
// refer to theirs: an UPDATE that sets a column named id, or one named for the
// table (task_id of tasks).
func removals(text string) map[string]bool {
	tokens, _ := scanSQL(text)
	out := map[string]bool{}
	for i := range tokens {
		c, update := &cursor{t: tokens, i: i}, false
		switch {
		case c.words("delete", "from"), c.words("merge", "into"):
		case c.word("truncate"):
			c.word("table")
		case c.word("update"):
			update = true
		default:
			continue
		}
		for {
			c.word("only")
			name, _ := c.name()
			name = strings.ToLower(name[strings.LastIndexByte(name, '.')+1:])
			if !update || setsKey(c, name) {
				out[name] = true
			}
			if !c.punct(",") {
				break
			}
		}
	}
	return out
}

// setsKey reports whether the rest of an UPDATE of the table sets a column
// that may be its key, or does not show which it sets.
func setsKey(c *cursor, table string) bool {
	if !c.seek("set") || c.i >= len(c.t) {
		return true
	}
	for start := c.i; c.i < len(c.t); c.i++ {
		t := c.t[c.i]
		if t.is("where") || t.is("returning") {
			return false
		}
		if t.punct(string(hole)) && (c.i == start || c.t[c.i-1].punct(",") || c.t[c.i-1].punct("(")) {
			return true
		}
		stem, ok := strings.CutSuffix(strings.ToLower(t.text), "id")
		if !ok || !t.name() || c.i+1 < len(c.t) && !c.t[c.i+1].punct("=") && !c.t[c.i+1].punct(",") && !c.t[c.i+1].punct(")") {
			continue
		}
		if strings.HasPrefix(table, stem[:min(3, len(stem))]) {
			return true
		}
	}
	return false
}

// spells reports whether a word with holes (textByte) can be the name: a hole
// stands for any text.
func spells(word, name string) bool {
	ok, _ := path.Match(strings.ReplaceAll(word, string(hole), "*"), name)
	return ok
}

// dataFiles are the extensions of the files, beside those of SQL, from which the
// rows of a test are read.
var dataFiles = []string{".yaml", ".yml", ".json", ".csv", ".tsv", ".toml", ".xml", ".txt"}

// usingFile is a file, but for one of Go, by whose text a test may use a database.
// owner is the package that it lies with (codeIndex.owner), and typed is set for one
// of typed queries.
type usingFile struct {
	path, owner string
	typed       bool
	text        codeText
}

// takenBy reports whether a text of codeText.paths may be of the file, for code that
// opens files below the directory from: a folder that holds it, or, for a file that
// lies with the package there, a pattern or the end of its name.
func (f *usingFile) takenBy(from, s string) bool {
	base := path.Base(s)
	if strings.ContainsAny(base, "*%") {
		base = path.Ext(base)
	}
	return strings.HasPrefix(f.path, path.Join(from, s)+"/") || f.owner == from && strings.HasSuffix(f.path, base)
}

// opened reads a text of a unit as the path of a file: one whose name it holds
// whole says what it says, and so does one in a folder by whose last names the path
// leads, as in "../../db/seeds" for code that another package's test runs. Which
// other files it may open the package of the test decides (oldEvidence.lying).
func (w *sought) opened(t *codeText, s string) {
	base := path.Base(s)
	if ext := path.Ext(base); strings.ContainsAny(base, "*%") && (ext == "" || strings.ContainsAny(ext, "*%")) {
		// All that the folder holds ("testdata/*").
		s = path.Dir(s)
		base = path.Base(s)
	}
	if !w.holders[base] && !strings.Contains(s, ".sql") && !slices.Contains(dataFiles, path.Ext(base)) {
		return
	}
	t.paths = append(t.paths, s)
	folder := strings.TrimLeft(s, "./")
	if path.Ext(base) != "" {
		folder = path.Dir(folder)
	}
	if strings.Contains(folder, "/") {
		w.folder(t, folder)
	}
	for _, file := range w.files {
		if strings.Contains(s, path.Base(file.path)) {
			t.takes(file)
		}
	}
}

// takes notes what the text of a file says, which the unit opens.
func (t *codeText) takes(file *usingFile) {
	for name, removes := range file.text.named {
		t.note(name, removes)
	}
	t.open, t.blind = first(t.open, file.text.unmade()), first(t.blind, file.text.blind)
}

// folder reads the last folders of a path that leads out of the folder of the
// test, as in filepath.Join("..", "db", "seeds", name+".sql"): the files of
// sought.files in any folder of that name count, for where it starts is not said.
func (w *sought) folder(t *codeText, name string) {
	for _, file := range w.files {
		if strings.HasSuffix("/"+path.Dir(file.path), "/"+name) {
			t.takes(file)
		}
	}
}

// path reads a text as a path of the repository: of a changed file of a
// database by its base name, or of the folder it lies in or a file there, as
// far as the text says it ("db/migrations", "../../migrations/a").
func (w *sought) path(t *codeText, s string) {
	for _, file := range w.changed {
		if strings.Contains(s, path.Base(file)) {
			t.folder = first(t.folder, file)
		}
	}
	elems := strings.Split(strings.Trim(s, "/"), "/")
	for _, folder := range sortedKeys(w.folders) {
		parts := strings.Split(folder, "/")
		for i, elem := range elems {
			if elem != parts[len(parts)-1] {
				continue
			}
			same := true
			for j := 1; j <= i && j < len(parts); j++ {
				if up := elems[i-j]; up == ".." || up == "." {
					break
				} else if up != parts[len(parts)-1-j] {
					same = false
					break
				}
			}
			if same {
				t.folder = first(t.folder, folder)
			}
		}
	}
}
