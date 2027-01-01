// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package protofile

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Declared is a message, an enum, a service or an rpc that a file declares.
type Declared struct {
	// Kind is "message", "enum", "service" or "rpc".
	Kind string
	// Path is its name after those of the messages, or of the service, it
	// stands in, outermost first.
	Path []string
	// Statement is all of it.
	Statement Statement
}

// Name is its path as a proto file writes it, "Outer.Inner".
func (d Declared) Name() string { return strings.Join(d.Path, ".") }

// Members are the names of a message's fields and oneofs, or of an enum's
// values.
func (d Declared) Members() []string { return without(d.Statement.own(), nil) }

// Declared returns what a file declares, each before what stands in it.
func (f File) Declared() []Declared { return declaredIn(Declared{}, f.Statements) }

// declaredIn returns what some statements declare that stand in a declaration,
// or in the file, which is the zero one.
func declaredIn(within Declared, statements []Statement) []Declared {
	var out []Declared
	for _, s := range statements {
		kind, name := s.declaresIn(within.Kind)
		if kind == "" {
			continue
		}
		d := Declared{Kind: kind, Path: append(slices.Clip(within.Path), name), Statement: s}
		out = append(append(out, d), declaredIn(d, s.Body)...)
	}
	return out
}

// declaresIn is declares for a statement that stands in a declaration of a
// kind, "" for the file. What no compiler takes there declares nothing.
func (s Statement) declaresIn(in string) (kind, name string) {
	kind, name = s.declares()
	if kind == "rpc" && in == "service" || kind == "service" && in == "" || (kind == "message" || kind == "enum") && (in == "" || in == "message") {
		return kind, name
	}
	return "", ""
}

// declares returns the kind and the name of what a statement declares, ""
// for one that is no message, enum, service or rpc. An edition's word for
// who may import a message or an enum ("export", "local") stands before its
// kind.
func (s Statement) declares() (kind, name string) {
	tokens := s.Tokens
	if tokens[0] == "export" || tokens[0] == "local" {
		tokens = tokens[1:]
	}
	switch {
	case s.Block && len(tokens) == 2 && slices.Contains([]string{"message", "enum", "service"}, tokens[0]),
		len(tokens) > 2 && tokens[0] == "rpc" && tokens[2] == "(":
		return tokens[0], tokens[1]
	}
	return "", ""
}

// Comparison is what differs between two versions of a file.
type Comparison struct {
	// Whole says why all that the file declares counts as changed, "" where
	// only Changed does.
	Whole string
	// Changed are the messages, the enums and the services that came, that
	// went, or of which a statement of their own differs, by Declared.Name. A
	// message does not count for a message or an enum within it.
	Changed map[string]bool
	// Moved is set where one came or went: the place of another among its
	// neighbours may be a different one then.
	Moved bool
	// Lost is set where code that uses the old version may not compile with
	// the updated one: something went or is another, or a service has other
	// rpcs, which whoever serves it has to have too.
	Lost bool
	// Members are the fields, the oneofs and the values that one of the
	// versions does not hold as the other does, by the message or the enum they
	// stand in.
	Members map[string][]string
	// RPCs are the rpcs that came, went or differ, and all those of a service
	// that differs in a statement of its own, by Declared.Name.
	RPCs map[string]bool
}

// NewComparison is one in which nothing differs.
func NewComparison() Comparison {
	return Comparison{Changed: map[string]bool{}, Members: map[string][]string{}, RPCs: map[string]bool{}}
}

// Add notes what differs in another comparison too.
func (c *Comparison) Add(other Comparison) {
	c.Whole = cmp.Or(c.Whole, other.Whole)
	c.Moved, c.Lost = c.Moved || other.Moved, c.Lost || other.Lost
	maps.Copy(c.Changed, other.Changed)
	maps.Copy(c.RPCs, other.RPCs)
	for name, members := range other.Members {
		c.Members[name] = append(c.Members[name], members...)
	}
}

// WithoutImports returns the file as if it imported none.
func (f File) WithoutImports() File {
	f.Imports, f.Statements = nil, slices.DeleteFunc(slices.Clone(f.Statements), func(s Statement) bool { return s.Tokens[0] == "import" })
	return f
}

// Undeclared returns the file without the messages, the enums and the services it
// declares: what a new one is held against.
func (f File) Undeclared() File {
	f.Statements = settings(f.Statements)
	return f
}

// Call is an rpc: its name, and the names of its request and its response without
// what they are declared in. Ends holds the words by which the file names both: they
// may be messages of those names of another package, or streams of them.
type Call struct{ Name, Request, Response, Ends string }

// Calls returns the rpcs of each service that the file declares.
func (f File) Calls() map[string][]Call {
	out := map[string][]Call{}
	for _, d := range f.Declared() {
		switch service := d.Path[0]; d.Kind {
		case "service":
			out[service] = []Call{}
		case "rpc":
			request, response := d.ends()
			out[service] = append(out[service], Call{d.Path[1], lastName(request), lastName(response), strings.Join(slices.Concat(request, response), " ")})
		}
	}
	return out
}

// lastName returns the last word of the type among the words of an rpc's end:
// "( stream desk.v1.Order.Line )".
func lastName(words []string) string {
	for _, word := range slices.Backward(words) {
		if name := word[strings.LastIndexByte(word, '.')+1:]; name != "" && wordByte(name[0]) {
			return name
		}
	}
	return ""
}

// Same reports whether nothing differs but comments, spacing, and which of a
// message and an enum stands first.
func (c Comparison) Same() bool { return c.Whole == "" && len(c.Changed) == 0 }

// Compare returns what differs between two versions of a file.
//
// All of a file counts where the change says something of all of it: its
// syntax or edition, its package, an import, an option of the file, an
// extension, whose message is another's. So it does where this package does
// not follow a declaration by its name: two of one name, the declarations in
// another order, and a group of proto2, which is a field and a message at
// once.
func Compare(old, updated File) Comparison {
	c := NewComparison()
	was, is := settings(old.Statements), settings(updated.Statements)
	for at := range max(len(was), len(is)) {
		switch {
		case at >= len(was):
			c.Whole = `"` + is[at].head() + `" came`
		case at >= len(is):
			c.Whole = `"` + was[at].head() + `" went`
		case !was[at].equal(is[at]):
			c.Whole = `"` + was[at].head() + `" changed, or something came before it`
		}
		if c.Whole != "" {
			return c
		}
	}
	for _, f := range []File{old, updated} {
		seen := map[string]bool{}
		for _, d := range f.Declared() {
			if seen[d.Name()] {
				c.Whole = "it declares " + d.Name() + " twice"
				return c
			}
			seen[d.Name()] = true
		}
		if grouped(f.Statements) {
			c.Whole = "it holds a group"
			return c
		}
	}
	if !c.compare(Declared{}, old.Statements, updated.Statements) {
		c.Whole = "its declarations stand in another order"
	}
	return c
}

// settings are the statements of a file that no message, enum or service of
// it answers for, the extensions within its messages among them.
func settings(statements []Statement) []Statement {
	var out []Statement
	for _, s := range statements {
		switch kind, _ := s.declaresIn(""); kind {
		case "":
			out = append(out, s)
		case "message":
			out = append(out, extensions(s.Body)...)
		}
	}
	return out
}

// extensions are the extend statements among those of a message, and of the
// messages within it.
func extensions(statements []Statement) []Statement {
	var out []Statement
	for _, s := range statements {
		if kind, _ := s.declaresIn("message"); kind == "message" {
			out = append(out, extensions(s.Body)...)
		} else if s.extends() {
			out = append(out, s)
		}
	}
	return out
}

// extends reports whether a statement is an extension. A field whose type is
// named so has no body.
func (s Statement) extends() bool { return s.Block && s.Tokens[0] == "extend" }

// grouped reports whether one of some statements is a group, or holds one:
// a field with a body, "[optional|repeated|required] group <name> = <number>".
func grouped(statements []Statement) bool {
	return anyOf(statements, func(s Statement) bool {
		return s.Block && slices.Contains(s.Tokens[:min(2, len(s.Tokens))], "group") && slices.Contains(s.Tokens, "=")
	})
}

// anyOf reports whether one of some statements, or of those in their bodies, is
// one that is asked for.
func anyOf(statements []Statement, is func(Statement) bool) bool {
	return slices.ContainsFunc(statements, func(s Statement) bool { return is(s) || anyOf(s.Body, is) })
}

// compare notes what differs between two versions of the declarations of a
// body: that of the file, or of the message within names. It reports whether
// those that both hold stand in the same order, among their own kind: each
// kind has a list of its own.
func (c *Comparison) compare(within Declared, old, updated []Statement) (ordered bool) {
	was, is := declarations(within, old), declarations(within, updated)
	for _, at := range slices.Sorted(maps.Keys(was)) {
		s, now := was[at].Statement, is[at].Statement
		if _, both := is[at]; !both {
			c.whole(within, s)
			c.Lost = true
			continue
		}
		before, after := s.own(), now.own()
		inOrder := c.compare(was[at], s.Body, now.Body)
		if !inOrder || !slices.Equal(s.Tokens, now.Tokens) || !slices.EqualFunc(before, after, Statement.equal) {
			name, went := was[at].Name(), without(before, after)
			c.Changed[name] = true
			c.Lost = c.Lost || len(went) > 0
			came := slices.DeleteFunc(without(after, before), func(member string) bool { return slices.Contains(went, member) })
			c.Members[name] = append(went, came...)
			c.rpcs(name, s, now)
		}
		// An option of a message may hold for all that is declared within it.
		if was[at].Kind == "message" && !slices.EqualFunc(options(before), options(after), Statement.equal) {
			for _, d := range declaredIn(was[at], slices.Concat(s.Body, now.Body)) {
				c.Changed[d.Name()] = true
			}
		}
	}
	for at, d := range is {
		if _, both := was[at]; !both {
			c.whole(within, d.Statement)
		}
	}
	order := func(statements []Statement, other map[string]Declared) []string {
		var names []string
		for _, kind := range []string{"message", "enum", "service"} {
			for _, d := range declaredIn(within, statements) {
				if at := d.Kind + " " + d.Name(); d.Kind == kind && other[at].Kind != "" {
					names = append(names, at)
				}
			}
		}
		return names
	}
	return slices.Equal(order(old, is), order(updated, was))
}

// own are the statements of a declaration's body that say something of itself:
// of a message, all but the declarations within it, which are compared by
// themselves.
func (s Statement) own() []Statement {
	kind, _ := s.declares()
	return slices.DeleteFunc(slices.Clone(s.Body), func(inner Statement) bool {
		declared, _ := inner.declaresIn("message")
		return kind == "message" && declared != ""
	})
}

// options are the options among some statements.
func options(statements []Statement) []Statement {
	return slices.DeleteFunc(slices.Clone(statements), func(s Statement) bool { return s.Tokens[0] != "option" })
}

// whole notes a declaration that came or went, and all that stands in it.
func (c *Comparison) whole(within Declared, s Statement) {
	c.Moved = true
	for _, d := range declaredIn(within, []Statement{s}) {
		if d.Kind == "rpc" {
			c.RPCs[d.Name()] = true
		} else {
			c.Changed[d.Name()], c.Members[d.Name()] = true, d.Members()
		}
	}
}

// rpcs notes the rpcs that one version of a declaration does not hold as the
// other does, and all of them where something else of the service differs.
func (c *Comparison) rpcs(name string, old, updated Statement) {
	in, _ := old.declares()
	isRPC := func(s Statement) bool { kind, _ := s.declaresIn(in); return kind == "rpc" }
	other := func(s Statement) []Statement { return slices.DeleteFunc(slices.Clone(s.Body), isRPC) }
	all := !slices.EqualFunc(other(old), other(updated), Statement.equal)
	for _, versions := range [][2]Statement{{old, updated}, {updated, old}} {
		for _, s := range versions[0].Body {
			if !isRPC(s) {
				continue
			}
			if all || !slices.ContainsFunc(versions[1].Body, s.equal) {
				c.RPCs[name+"."+s.Tokens[1]] = true
			}
			c.Lost = c.Lost || !slices.ContainsFunc(versions[1].Body, func(o Statement) bool { return slices.Equal(o.Tokens, s.Tokens) })
		}
	}
}

// declarations are the messages, the enums and the services among some
// statements of a declaration, by their kind and name.
func declarations(within Declared, statements []Statement) map[string]Declared {
	out := map[string]Declared{}
	for _, d := range declaredIn(within, statements) {
		if d.Kind != "rpc" && len(d.Path) == len(within.Path)+1 {
			out[d.Kind+" "+d.Name()] = d
		}
	}
	return out
}

// without returns the names of the fields, the oneofs and the values among some
// statements that others do not hold as they are.
func without(statements, others []Statement) []string {
	var out []string
	for _, s := range statements {
		if slices.ContainsFunc(others, s.equal) {
			continue
		}
		if s.Tokens[0] == "oneof" && len(s.Tokens) > 1 {
			var inner []Statement
			if at := slices.IndexFunc(others, func(o Statement) bool { return slices.Equal(o.Tokens, s.Tokens) }); at >= 0 {
				inner = others[at].Body
			}
			out = append(append(out, s.Tokens[1]), without(s.Body, inner)...)
		} else if at := slices.Index(s.Tokens, "="); at > 0 && s.Tokens[0] != "option" {
			out = append(out, s.Tokens[at-1])
		}
	}
	return out
}

// Holders returns the declarations of some files that hold one of the names,
// directly or through others, by their file and Declared.Name: the messages
// that name one, those one stands in, the enums of such a name, and the rpcs
// that name one. files are the versions of each file, all of which count, and
// names grows by the name of every message that is a holder.
//
// A name counts wherever it stands as a word: as the type of a field or of a
// map's values, in a longer name, in an option, in the text of one. What it
// means there is not asked: a message of another package that has the name of a
// changed one is taken for it, and what holds it is a holder too many, never one
// too few.
func Holders(files map[string][]File, names map[string]bool) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	declared := map[string][]Declared{}
	for file, versions := range files {
		out[file] = map[string]bool{}
		for _, f := range versions {
			declared[file] = append(declared[file], f.Declared()...)
		}
	}
	for grew := true; grew; {
		grew = false
		for file, all := range declared {
			for _, d := range all {
				if d.Kind == "service" || out[file][d.Name()] || !d.Statement.holds(names) {
					continue
				}
				out[file][d.Name()], grew = true, true
				if d.Kind != "rpc" {
					names[d.Path[len(d.Path)-1]] = true
				}
			}
		}
	}
	return out
}

// holds reports whether a statement, or one in its body, has one of the names
// as a word, or as one of a text: a rule for a message is an expression in the
// text of an option, and may ask for a value of an enum or make a message.
//
//	int32 way = 1 [(buf.validate.field).cel.expression = "this != shop.v1.Way.WAY_SEA"];
func (s Statement) holds(names map[string]bool) bool {
	named := func(word string) bool { return names[word] }
	between := func(r rune) bool { return r >= utf8.RuneSelf || !wordByte(byte(r)) }
	return anyOf([]Statement{s}, func(s Statement) bool {
		text := s.quoted()
		return slices.ContainsFunc(s.Tokens, named) || slices.ContainsFunc(strings.FieldsFunc(text, between), named) || strings.Contains(text, `\`)
	})
}

// Texts is what the strings of the file say (quoted): that of an option may name
// what stands in a file that this one does not import, for no compiler reads it.
func (f File) Texts() string {
	var all strings.Builder
	anyOf(f.Statements, func(s Statement) bool {
		all.WriteString(s.quoted())
		return false
	})
	return all.String()
}

// quoted is what the strings of a statement say, a blank before each: those
// that stand side by side are one. A "\" in it starts a letter that is written
// by its number, and such a text may have any name.
func (s Statement) quoted() string {
	text, beside := "", false
	for _, token := range s.Tokens {
		is := token[0] == '"' || token[0] == '\''
		if is && !beside {
			text += " "
		}
		if beside = is; is {
			text += token[1 : len(token)-1]
		}
	}
	return escapes.Replace(text)
}

// escapes are the signs a text may have behind a "\", but for the numbers of
// letters.
var escapes = strings.NewReplacer(`\a`, " ", `\b`, " ", `\f`, " ", `\n`, " ", `\r`, " ", `\t`, " ", `\v`, " ", `\\`, " ", `\'`, " ", `\"`, " ", `\?`, " ")

// Extensions returns the paths of the extensions that the file declares, each its
// name after those of the messages it stands in.
func (f File) Extensions() [][]string { return extended(nil, f.Statements) }

// extended returns those that stand in some statements of the file, or of the
// message within names.
func extended(within []string, statements []Statement) [][]string {
	var out [][]string
	for _, s := range statements {
		if kind, name := s.declaresIn("message"); kind == "message" {
			out = append(out, extended(append(slices.Clip(within), name), s.Body)...)
		} else if s.extends() {
			for _, field := range s.Body {
				if at := slices.Index(field.Tokens, "="); at > 0 {
					out = append(out, append(slices.Clip(within), field.Tokens[at-1]))
				}
			}
		}
	}
	return out
}

// Extends reports whether an extension of the file has one of the names as a
// word: what it extends, or the type of a field it adds.
func (f File) Extends(names map[string]bool) bool {
	return slices.ContainsFunc(settings(f.Statements), func(s Statement) bool { return s.extends() && s.holds(names) })
}

// Takes and Returns report whether an rpc's request, or its response, has one
// of the names as a word. An option of the rpc counts for both.
func (d Declared) Takes(names map[string]bool) bool {
	request, _ := d.ends()
	return Statement{Tokens: request, Body: d.Statement.Body}.holds(names)
}

func (d Declared) Returns(names map[string]bool) bool {
	_, response := d.ends()
	return Statement{Tokens: response, Body: d.Statement.Body}.holds(names)
}

// ends returns the words of an rpc's request and those of its response:
// "rpc <name> ( [stream] <type> ) returns ( [stream] <type> )".
func (d Declared) ends() (request, response []string) {
	words := d.Statement.Tokens[2:]
	at := slices.Index(words, ")") + 1
	return words[:at], words[at:]
}

// Registers returns the full names that the code generated from the file
// registers as a process starts, where no other file may register one: those
// of what stands outside its messages, the values of an enum among them.
func (f File) Registers() []string {
	pkg := f.Package()
	if pkg != "" {
		pkg += "."
	}
	var out []string
	for _, s := range f.Statements {
		kind, name := s.declaresIn("")
		if kind != "" {
			out = append(out, pkg+name)
		}
		for _, inner := range s.Body {
			if at := slices.Index(inner.Tokens, "="); at > 0 && (kind == "enum" || s.extends()) && inner.Tokens[0] != "option" {
				out = append(out, pkg+inner.Tokens[at-1])
			}
		}
	}
	return out
}

// Numbers returns the numbers that the extensions of the file take, each behind the
// name of the message it is taken of, without what that is declared in: no two files of
// a process may take one.
func (f File) Numbers() []string {
	var out []string
	for _, s := range settings(f.Statements) {
		if !s.extends() {
			continue
		}
		for _, field := range s.Body {
			at := slices.Index(field.Tokens, "=")
			if at < 0 || at+1 == len(field.Tokens) || field.Tokens[0] == "option" {
				continue
			}
			number := field.Tokens[at+1]
			if n, err := strconv.ParseUint(number, 0, 32); err == nil {
				number = strconv.FormatUint(n, 10)
			}
			out = append(out, lastName(s.Tokens)+" "+number)
		}
	}
	return out
}

// PassesOn reports whether a file that imports this one is handed what the
// file of that name declares, by an "import public" of it.
func (f File) PassesOn(name string) bool {
	return slices.ContainsFunc(f.Statements, func(s Statement) bool {
		return len(s.Tokens) > 2 && s.Tokens[0] == "import" && s.Tokens[1] == "public" && text(s.Tokens[2:]) == name
	})
}

// Package is the package the file names in its package statement; "" for
// none.
func (f File) Package() string {
	for _, s := range f.Statements {
		if s.Tokens[0] == "package" {
			return strings.Join(s.Tokens[1:], "")
		}
	}
	return ""
}
