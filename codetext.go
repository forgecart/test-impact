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
	// folders above one, and theirs without the end; changed are the changed files of
	// a database, and folders the folders they lie in.
	files            []*usingFile
	holders, folders map[string]bool
	changed          []string
	// loads are those of files that belong to a database, by their names without the
	// end: by one of these a test may have the code that sets a database up apply it.
	loads map[string][]*usingFile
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
	// paths are the texts by which it may open one of sought.files, and loads those
	// of sought.loads whose name is a text of its own.
	paths []openPath
	loads []*usingFile
	// opens is set where it opens a connection to a database, and sends where
	// it may send a statement at all; looks where it, or a library that it uses,
	// looks at the type of a value, and types where it has the library read types by
	// their names (pgx's LoadType).
	opens, sends, looks, types bool
	// walks is set where it walks over a folder that the call does not name, and ends
	// where it holds the end of an SQL file's name: by both it may read any.
	walks, ends bool
}

// unmade returns the part of a statement of the unit that is not all there; ""
// for none.
func (t *codeText) unmade() string {
	if t.open == "" && t.part {
		return t.loose
	}
	return t.open
}

// uses reports whether the text of a file names what a changed file touches, or does
// not say what it uses.
func (t *codeText) uses() bool { return len(t.named) > 0 || t.blind != "" || t.unmade() != "" }

// unread says why what the text does with a database cannot be read off it; "" where
// it can.
func (t *codeText) unread() string {
	switch {
	case t.blind != "":
		return t.blind
	case t.unmade() != "":
		return "has a statement that takes a name when it is made (" + t.unmade() + ")"
	case t.walks && t.ends:
		return "walks over SQL files from a folder that it does not name"
	}
	return ""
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

// startsBinary reports whether name of the package from starts code of another
// binary, a program or a plugin.
func startsBinary(from, name string) bool {
	switch from {
	case "os/exec":
		return strings.HasPrefix(name, "Command") || name == "Cmd"
	case "syscall":
		return strings.HasSuffix(name, "Exec") || name == "StartProcess"
	case "net/http/cgi":
		return name == "Handler"
	}
	return from == "plugin" || name == "StartProcess"
}

// outside notes that the unit takes name of the package from, which is not
// the workspace's.
func (w *sought) outside(t *codeText, from, name string) {
	switch {
	case startsBinary(from, name):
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
	if len(s) < 200 {
		t.loads = append(t.loads, w.loads[strings.TrimSuffix(path.Base(s), ".sql")]...)
	}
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
	for i, x := range words {
		begins := i == 0 || strings.HasSuffix(strings.TrimSpace(s[words[i-1].end:x.start]), ";")
		sql, verb = sql || sqlWords[x.text] || keepingWords[x.text] || begins && beginsStatement(words, i), verb || verbWords[x.text]
		loose = loose || x.text == "rowtype" || x.text == "setof" || begins && makingWords[x.text]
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
			if catalogWords[word] || moreCatalogWords[word] {
				t.blind = first(t.blind, "reads the catalog ("+word+")")
			}
			if takingWords[word] && called {
				name, shown := handedName(s, words, i)
				if !shown {
					t.blind = first(t.blind, "hands "+word+" a name from elsewhere")
				} else if name = w.nameIn(lowerASCII(strings.ReplaceAll(name, `"`, ""))); w.relations[name] {
					t.note(name, false)
				}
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
	if len(parts) > 2 && !w.schemas[parts[0]] && w.schemas[parts[1]] {
		// The name of the database stands before that of the schema.
		parts = parts[1:]
	}
	if len(parts) > 1 && (w.schemas[parts[0]] || strings.ContainsRune(parts[0], hole)) {
		return parts[1]
	}
	return parts[0]
}

// keepingWords are the words of the statements that keep a relation in order, and
// that hold none of sqlWords ("REFRESH MATERIALIZED VIEW totals").
var keepingWords = map[string]bool{"materialized": true, "analyze": true, "vacuum": true, "reindex": true}

// beginsStatement reports whether the word at i begins a statement that may hold none
// of sqlWords ("GRANT ALL ON tasks TO app", "COMMENT ON COLUMN tasks.id IS 'x'",
// "CLUSTER tasks"): elsewhere these are words like any other.
func beginsStatement(words []textWord, i int) bool {
	switch words[i].text {
	case "grant", "cluster":
		return true
	case "comment":
		return i+1 < len(words) && words[i+1].text == "on"
	}
	return false
}

// makingWords are the words that begin the statements which make, change or drop an
// object, or run a block. They give the name of a table more places than a query does
// ("CREATE TABLE x (was tasks)", "DROP FUNCTION f(tasks)", "DECLARE t tasks%TYPE"), so
// it counts wherever it stands in one.
var makingWords = map[string]bool{"create": true, "alter": true, "drop": true, "do": true, "comment": true, "vacuum": true}

// moreCatalogWords are names of the catalog that catalogWords lacks, and of that of
// Citus, by which a statement sees tables that it does not name.
var moreCatalogWords = map[string]bool{
	"pg_statistic": true, "pg_statistic_ext": true, "pg_stats": true, "pg_stats_ext": true, "pg_partitioned_table": true, "pg_partition_tree": true,
	"pg_partition_root": true, "pg_partition_ancestors": true, "pg_rules": true, "pg_publication_rel": true, "pg_publication_tables": true, "pg_shdepend": true,
	"pg_aggregate": true, "pg_operator": true, "pg_range": true, "pg_stat_all_indexes": true, "pg_statio_all_tables": true, "pg_stat_xact_user_tables": true,
	"pg_stat_xact_all_tables": true, "pg_stat_user_functions": true, "pg_get_ruledef": true, "pg_get_partkeydef": true, "pg_get_function_arguments": true,
	"pg_get_function_identity_arguments": true, "pg_get_function_result": true, "pg_describe_object": true, "pg_identify_object": true, "pg_table_is_visible": true,
	"pg_dist_partition": true, "pg_dist_shard": true, "pg_dist_placement": true, "pg_dist_object": true, "pg_dist_colocation": true,
	"citus_tables": true, "citus_shards": true, "citus_schemas": true,
}

// takingWords are functions that a statement hands the name of a table or of a
// sequence: "pg_get_serial_sequence($1, 'id')" takes it from elsewhere.
var takingWords = map[string]bool{
	"pg_get_serial_sequence": true, "nextval": true, "currval": true, "setval": true, "create_distributed_table": true, "create_reference_table": true,
	"undistribute_table": true, "citus_add_local_table_to_metadata": true,
}

// handedName returns the name that a constant hands to the one of takingWords at i
// ("nextval('public.\"Numbers\"')"), and whether the text shows which it is: by the
// constant, whole and by itself, or by what another of them returns
// ("setval(pg_get_serial_sequence('tasks', 'id'), 1)").
func handedName(s string, words []textWord, i int) (name string, shown bool) {
	to := strings.TrimLeft(s[words[i].end:], " \t\r\n(")
	if text, ok := strings.CutPrefix(to, "'"); ok {
		name, rest, closes := strings.Cut(text, "'")
		return name, closes && !strings.ContainsRune(name, hole) && !strings.HasPrefix(strings.TrimLeft(rest, " \t\r\n"), "||")
	}
	return "", i+1 < len(words) && takingWords[words[i+1].text] && len(s)-len(to) == words[i+1].start
}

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
	case between == "" && words[i].text[0] == '.' && strings.Contains(gap, `"`):
		// "schema".name.
		return relationAt(s, words, i-1)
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
	at := listWord(s, words, i)
	return at == notListed || at >= 0 && listBefore[words[at].text]
}

const (
	// inBrackets is what listWord returns in a list in parentheses, which is of
	// columns or of arguments, and notListed where no word says what a list holds.
	inBrackets = -1
	notListed  = -2
)

// listWord returns the place of the word that says what the list holds in which the
// word at i of a text stands: it stands before it, outside the parentheses that close
// on the way.
func listWord(s string, words []textWord, i int) int {
	depth := 0
	for j := i - 1; j >= 0; j-- {
		gap := s[words[j].end:words[j+1].start]
		if depth += strings.Count(gap, ")") - strings.Count(gap, "("); depth < 0 {
			return inBrackets
		}
		if _, ok := listBefore[words[j].text]; ok && depth == 0 {
			return j
		}
	}
	return notListed
}

// openPlace is a word of SQL that the name of a relation follows. In a text in small
// letters one of before must stand before it, or one of after behind it, for the text
// to be read as SQL there: "read from {}" is none. behind are the words one of which
// must stand right before it. always is set where capitals do not tell either
// ("JOIN slots ON {}"), and strict where a word that ends a sentence ("on it.") is not
// taken for a schema whose table is to come.
type openPlace struct {
	before, after, behind []string
	always, strict        bool
}

var openAfter = map[string]openPlace{
	"from":       {before: []string{"select", "delete"}, after: []string{"join", "where", "returning", "limit"}},
	"join":       {before: []string{"select", "from"}, after: []string{"on", "where"}},
	"into":       {before: []string{"insert"}},
	"update":     {after: []string{"set", "returning"}},
	"table":      {before: []string{"create", "alter", "drop", "truncate", "lock", "comment", "analyze"}},
	"truncate":   {after: []string{"cascade", "restart"}},
	"references": {before: []string{"foreign", "constraint", "key"}},
	"using":      {before: []string{"delete", "merge", "join"}},
	"view":       {before: []string{"create", "drop", "alter", "refresh"}},
	"sequence":   {before: []string{"create", "drop", "alter", "grant", "revoke"}},
	"lock":       {after: []string{"mode"}},
	"copy":       {after: []string{"from", "to", "stdin", "stdout"}},
	"analyze":    {strict: true},
	"vacuum":     {strict: true},
	"cluster":    {strict: true},
	"on":         {before: []string{"index", "trigger", "policy", "grant", "revoke"}, always: true, strict: true},
	"index":      {before: []string{"drop", "alter", "reindex"}, always: true, strict: true},
	"column":     {before: []string{"comment"}, always: true, strict: true},
	"like":       {before: []string{"table"}, always: true, strict: true},
	"inherit":    {before: []string{"alter"}, strict: true},
	"inherits":   {before: []string{"create"}, strict: true},
	"of":         {before: []string{"create"}, behind: []string{"partition"}, strict: true},
	"partition":  {before: []string{"alter"}, behind: []string{"attach", "detach"}, strict: true},
}

// says reports whether the word at i of a text, which is of this kind, is one of SQL
// there: by its capitals, or by the words beside it.
func (p openPlace) says(s string, words []textWord, i int) bool {
	x := words[i]
	return x.text != "copy" && len(words) > 1 && !p.always && s[x.start:x.end] == strings.ToUpper(x.text) ||
		slices.ContainsFunc(words[:i], func(y textWord) bool { return slices.Contains(p.before, y.text) }) ||
		slices.ContainsFunc(words[i+1:], func(y textWord) bool { return slices.Contains(p.after, y.text) })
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
		if i > 0 && strings.ContainsRune(x.text, hole) && putIn(x.text) {
			before := strings.TrimRight(s[words[i-1].end:x.start], " \t\r\n\"")
			if strings.HasSuffix(before, "::") && words[i-1].text == "null" {
				// "NULL::{}": the type of a row.
				return showHoles(s[words[i-1].start:x.end]), ""
			}
			if at := listWord(s, words, i); strings.HasSuffix(before, ",") && at >= 0 && listBefore[words[at].text] && openAfter[words[at].text].says(s, words, at) {
				// "TRUNCATE slots, {}".
				return showHoles(s[words[i-1].start:x.end]), ""
			}
		}
		beside, ok := openAfter[x.text]
		if !ok || x.text == "update" && i > 0 && slices.Contains([]string{"for", "key", "do", "on"}, words[i-1].text) ||
			beside.behind != nil && (i == 0 || !slices.Contains(beside.behind, words[i-1].text)) {
			continue
		}
		j, brackets := i+1, ""
		switch x.text {
		case "analyze", "vacuum", "cluster":
			if slices.ContainsFunc(words[:i], func(y textWord) bool { return y.text == "explain" }) {
				// "EXPLAIN ANALYZE {}": a statement stands there.
				continue
			}
			// "VACUUM (FULL, ANALYZE) {}", "VACUUM FULL {}".
			brackets = "(),"
			if rest := strings.TrimLeft(s[x.end:], " \t\r\n"); strings.HasPrefix(rest, "(") {
				for closes := len(s) - len(rest) + strings.IndexByte(rest, ')'); j < len(words) && words[j].start < closes; {
					j++
				}
			}
			for j < len(words) && slices.Contains([]string{"full", "freeze", "verbose", "analyze"}, words[j].text) {
				j++
			}
		case "like":
			// "(LIKE {} INCLUDING ALL)": elsewhere it compares.
			if before := strings.TrimRight(s[:x.start], " \t\r\n"); !strings.HasSuffix(before, "(") && !strings.HasSuffix(before, ",") {
				continue
			}
		case "inherits":
			brackets = "("
		}
		for j < len(words) && slices.Contains([]string{"if", "not", "exists", "only", "concurrently", "table"}, words[j].text) && strings.TrimSpace(s[words[j-1].end:words[j].start]) == "" {
			j++
		}
		gap, end := s[words[j-1].end:], len(s)
		if j < len(words) {
			gap = s[words[j-1].end:words[j].start]
			if beside.strict || !putIn(words[j].text) {
				j = lastPart(s, words, j)
			}
			end = words[j].end
		}
		stands, capitals := strings.Trim(gap, " \t\r\n\""+brackets), s[x.start:x.end] == strings.ToUpper(x.text)
		switch {
		case stands != "" && strings.ContainsRune("{%@?#<[!~^&|", rune(stands[0])), stands == ":" && !strings.HasSuffix(gap, " "):
			// A placeholder: the name of none starts so.
		case stands != "" || j < len(words) && !putIn(s[words[j].start:words[j].end]), beside.strict && j < len(words) && strings.HasSuffix(words[j].text, "."):
			continue
		case gap == "" && (x.text != "from" && x.text != "join" && x.text != "into" || i == 0 && !capitals):
			// The name of a command ("DROP TABLE"), or a word like any other.
			continue
		case i == 0 && (x.text == "truncate" || x.text == "analyze" || x.text == "vacuum") && j < len(words) && strings.Trim(s[end:], " \t\r\n\";") == "":
			// The whole of a statement ("truncate {}").
			return showHoles(s[x.start:end]), ""
		}
		if beside.says(s, words, i) {
			return showHoles(s[x.start:end]), ""
		}
		if i == 0 && !beside.always || i > 0 && slices.Contains([]string{"left", "right", "inner", "outer", "full", "cross"}, words[i-1].text) {
			loose = first(loose, showHoles(s[x.start:end]))
		}
	}
	return "", loose
}

// lastPart returns the place of the word that ends the name which the word at j
// begins, where its parts stand in quotes of their own ("public"."tasks").
func lastPart(s string, words []textWord, j int) int {
	for next := j + 1; next < len(words); next = j + 1 {
		if words[next].text == "." && next+1 < len(words) {
			next++
		}
		between := s[words[j].end:words[next].start]
		if strings.Trim(between, " \t\r\n\".") != "" || !strings.Contains(between, ".") && words[next].text[0] != '.' && !strings.HasSuffix(words[j].text, ".") || words[next].text == "." {
			break
		}
		j = next
	}
	return j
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
// of typed queries. db is set for a fixture or a migration that the change leaves as it
// is, and of is its database (Config.dbOf): the code that sets every test's database up
// applies it for all of them alike, so it counts for other code alone.
type usingFile struct {
	path, owner, of string
	typed, db       bool
	text            codeText
	// asks counts how often a text was held against it (near, takenBy).
	asks int
}

// openable are files, in the order of the tree, each with why it counts, kept so that a
// text finds those that it may be of (among). It is asked for each text that code may
// open a file by, for every package with tests, and hardly a text is of a file.
type openable struct {
	files []*usingFile
	why   map[*usingFile]string
	// under are the places in files of those below each folder, and near those of the
	// files that a text may be of by a name or its end (usingFile.near), by the text.
	under map[string][]int
	near  map[openPath][]int
}

// newOpenable returns those of the files that why says something of.
func newOpenable(files []*usingFile, why func(f *usingFile) string) openable {
	o := openable{why: map[*usingFile]string{}, under: map[string][]int{}, near: map[openPath][]int{}}
	for _, f := range files {
		counts := why(f)
		if counts == "" {
			continue
		}
		for i := range len(f.path) {
			if f.path[i] == '/' {
				o.under[f.path[:i]] = append(o.under[f.path[:i]], len(o.files))
			}
		}
		o.files, o.why[f] = append(o.files, f), counts
	}
	return o
}

// among returns the places in files, in their order, of those that the text may be of
// for code that runs in the directory from: near are those that it may be of wherever
// code runs, for which it is held against each file once, and under those below the
// folder that it leads to from there. Of any other file takenBy says that it is not.
func (o *openable) among(from string, p openPath) (near, under []int) {
	near, held := o.near[p]
	if !held {
		for i, f := range o.files {
			if f.near(p) {
				near = append(near, i)
			}
		}
		o.near[p] = near
	}
	return near, o.under[path.Join(from, p.text)]
}

// openPath is a text by which code may open a file, whole or not: a folder above it,
// a pattern, its name or the end of that (".sql").
type openPath struct {
	text string
	// folder is what stands before the name of the file, as far as the text shows it,
	// and end how the name ends.
	folder, end string
	// names are the last folders that it names one behind the other, "db/seeds" of
	// "../../db/seeds/%s.sql"; the last of them may be a file without the end of its
	// name. away is set where they are more than one, or where something stands before
	// them that does not say where they lie: the root, what leads out of a folder, or
	// what is put in. sure is set where they are a path, and no word of another text
	// or part of a URL ("/tasks"), base where they lead to the folder of a changed
	// database (sought.opened), gap where a folder within the path is put in, and led
	// where that is one before them, behind the root.
	names                      string
	away, sure, base, gap, led bool
}

// pathOpen are the bytes of a path that stand for others: those of a pattern and of
// a format, and "*" for what is put in (unitReader.path).
const pathOpen = "*%?["

func newOpenPath(s string) openPath {
	p := openPath{text: s}
	p.folder, p.end = path.Split(s)
	if at := strings.LastIndexAny(p.end, pathOpen); at >= 0 && p.end[at] == '*' {
		p.end = p.end[at+1:]
	} else if at >= 0 {
		p.end = path.Ext(p.end)
	}
	if at := strings.IndexAny(p.folder, pathOpen); at >= 0 {
		p.folder = p.folder[:strings.LastIndexByte(p.folder[:at], '/')+1]
	}
	parts := strings.Split(s, "/")
	if path.Ext(path.Base(s)) != "" {
		parts = parts[:len(parts)-1]
	}
	named := func(i int) bool {
		// Of a line of words the last one before the "/" alone belongs to a path.
		part := parts[i][strings.LastIndexAny(parts[i], " \t\n")+1:]
		return strings.Trim(part, ".") != "" && !strings.ContainsAny(part, pathOpen)
	}
	end := len(parts)
	for end > 0 && !named(end-1) {
		end--
	}
	start := end
	for start > 0 && named(start-1) {
		start--
	}
	several := end-start > 1
	p.names, p.away = strings.Join(parts[start:end], "/"), start > 0 || several
	p.sure = several || start > 0 && (strings.Contains(s, "..") || parts[0] == "*" || strings.HasSuffix(s, ".sql"))
	p.gap = len(parts) > 1 && strings.ContainsAny(strings.Join(parts[1:], "/"), pathOpen)
	p.led = start > 0 && (strings.ContainsAny(strings.Join(parts[1:start], "/"), pathOpen) || strings.ContainsAny(parts[0], pathOpen) && len(parts[0]) > 2)
	return p
}

// near reports whether the text may be of the file for code that runs in some directory,
// but for one from which the text leads to a folder above the file: by the name of the
// file, by the end of that, or by its folders.
func (f *usingFile) near(p openPath) bool {
	f.asks++
	return f.db && strings.Contains(p.text, path.Base(f.path)) || p.end != "" && strings.HasSuffix(f.path, p.end) || f.named(p)
}

// takenBy reports whether the text may be of the file, for code that runs in the
// directory from. There it is a folder that holds the file, or a pattern or the end
// of its name, for a file below the folder that stands before that, or for any that
// lies with the package there; a file of typed queries counts so for code of its own
// package alone (own). Anywhere it counts by the name of the file, and by those of the
// folders above it where the path does not start in from: code that finds the root of
// the repository, or that another package's test runs. Two of these do not count: a
// folder of the database is not meant for another of the same name, and what lies in the
// testdata of another package is opened by a path that names that folder, or leaves one
// open.
func (f *usingFile) takenBy(from string, own bool, p openPath) bool {
	f.asks++
	in, end := path.Join(from, p.folder), path.Base(p.text)
	switch {
	case f.db && (strings.Contains(p.text, path.Base(f.path)) || strings.HasSuffix(end, ".sql") && end != ".sql" && !strings.ContainsAny(end, pathOpen)):
		// By a text that names one of them whole the code opens no other.
		return strings.Contains(p.text, path.Base(f.path))
	case f.typed && !own:
	case strings.HasPrefix(f.path, path.Join(from, p.text)+"/"),
		p.end != "" && strings.HasSuffix(f.path, p.end) && (f.owner == from || p.folder != "" && (in == "." || strings.HasPrefix(f.path, in+"/"))):
		return true
	}
	data := func(folders string) bool { return strings.Contains("/"+folders+"/", "/testdata/") }
	if (f.typed || f.db) && !p.sure || p.base || f.owner != from && data(path.Dir(f.path)) && !data(p.text) && !p.gap {
		return false
	}
	return f.named(p)
}

// named reports whether the folders that the text names one behind the other are above
// the file, or the last of them is its name without the end.
func (f *usingFile) named(p openPath) bool {
	lies := "/" + path.Dir(f.path)
	switch {
	case p.names == "":
		return false
	case p.away && (strings.Contains(lies+"/", "/"+p.names+"/") || strings.HasSuffix("/"+p.names, lies)):
		// A folder above it, or its own behind one above the repository's.
		return true
	}
	return strings.HasSuffix("/"+strings.TrimSuffix(f.path, path.Ext(f.path)), "/"+p.names)
}

// opened reads a text of a unit as the path of a file: one whose name it holds
// whole says what it says. Which other files it may open the package of the test
// decides too (codeUnit.opens).
func (w *sought) opened(t *codeText, s string) {
	base := path.Base(s)
	t.ends = t.ends || strings.HasSuffix(s, ".sql")
	for ext := path.Ext(base); strings.ContainsAny(base, pathOpen) && (ext == "" || strings.ContainsAny(ext, pathOpen)); ext = path.Ext(base) {
		// All that the folder holds ("testdata/*").
		s = path.Dir(s)
		base = path.Base(s)
	}
	if !w.holders[base] && !strings.Contains(s, ".sql") && !slices.Contains(dataFiles, path.Ext(base)) {
		return
	}
	if w.holders[base] && !strings.HasSuffix(s, "/") {
		// A folder, also one with a point in its name ("seeds.d").
		s += "/"
	}
	p := newOpenPath(s)
	for folder := range w.folders {
		p.base = p.base || p.away && !p.led && strings.HasPrefix(p.names+"/", folder+"/")
	}
	// "*/*/*.sql": of the folders of an SQL file it names none.
	t.walks = t.walks || p.names == "" && strings.Count(s, "/") > 1 && strings.ContainsAny(s[:strings.LastIndexByte(s, '/')], pathOpen) && strings.HasSuffix(s, ".sql")
	t.paths = append(t.paths, p)
	for _, file := range w.files {
		if !file.db && strings.Contains(s, path.Base(file.path)) {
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

// path reads a text as a path of the repository: of a changed file of a
// database by its base name, or of the folder it lies in or a file there, as
// far as the text says it ("db/migrations", "../../migrations/a"), or of a folder
// above that one ("../../db"), over which code may walk.
func (w *sought) path(t *codeText, s string) {
	p := newOpenPath(s)
	for _, file := range w.changed {
		if strings.Contains(s, path.Base(file)) {
			t.folder = first(t.folder, file)
		}
	}
	elems := strings.Split(strings.Trim(s, "/"), "/")
	for _, folder := range sortedKeys(w.folders) {
		if p.names != "" && p.sure && strings.Contains("/"+folder+"/", "/"+p.names+"/") {
			t.folder = first(t.folder, folder)
		}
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
