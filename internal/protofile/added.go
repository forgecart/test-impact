// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package protofile

import (
	"slices"
	"strings"
)

// Addition is a declaration that came to a file.
type Addition struct {
	// Kind is "message", "enum", "service", "rpc" or "field".
	Kind string
	// Name is its name, and In the names of the messages, or of the
	// service, it stands in, outermost first.
	Name string
	In   []string
}

// Added returns what the updated version of a file declares beyond the old
// one, where that is all that changed: every statement of the old version
// stands in the updated one, with the same words in the same order, and what
// came between or after them is a message, an enum or a service of the file,
// an rpc of a service, or a field, a message or an enum of a message. The
// code generated from the old statements is then generated as before. A map
// field brings the message the compiler makes for its entries too.
//
// why says what else changed, and "" where nothing did. Everything but those
// additions is something else: a statement that went, moved or changed, an
// import, an option, a reserved name or number, a value of an enum, a oneof
// or a field of one, an extension, and a field that is required or has
// options, which may ask something of a message that does not set it.
func Added(old, updated File) (added []Addition, why string) {
	added, why = addedIn("", nil, old.Statements, updated.Statements)
	// An edition's file may make every field a required one.
	if updated.Mentions("LEGACY_REQUIRED") && slices.ContainsFunc(added, func(a Addition) bool { return a.Kind == "field" }) {
		return nil, "a field came, where a field may be required (LEGACY_REQUIRED)"
	}
	return added, why
}

// addedIn is Added for the statements of one body: of the file (kind ""),
// or of the message or the service within names.
func addedIn(kind string, within []string, old, updated []Statement) (added []Addition, why string) {
	next := 0
	for _, s := range updated {
		if next < len(old) && old[next].equal(s) {
			next++
			continue
		}
		if next < len(old) && s.Block && old[next].Block && slices.Equal(s.Tokens, old[next].Tokens) && (s.Tokens[0] == "message" || s.Tokens[0] == "service") && len(s.Tokens) == 2 {
			more, why := addedIn(s.Tokens[0], append(slices.Clip(within), s.Tokens[1]), old[next].Body, s.Body)
			if why != "" {
				return nil, why
			}
			added = append(added, more...)
			next++
			continue
		}
		addition, ok := s.addition(kind)
		if !ok {
			return nil, "\"" + s.head() + "\" came or changed"
		}
		addition.In = within
		added = append(added, addition)
		if addition.Kind == "field" && s.Tokens[0] == "map" {
			added = append(added, Addition{Kind: "message", Name: entryName(addition.Name), In: within})
		}
	}
	if next < len(old) {
		return nil, "\"" + old[next].head() + "\" went, moved or changed"
	}
	return added, ""
}

// addition returns what a statement that came to a body of a kind declares,
// and false for one that is no addition alone (Added).
func (s Statement) addition(kind string) (Addition, bool) {
	first := s.Tokens[0]
	switch {
	case s.Block && len(s.Tokens) == 2 && (first == "message" || first == "enum") && kind != "service",
		s.Block && len(s.Tokens) == 2 && first == "service" && kind == "":
		return Addition{Kind: first, Name: s.Tokens[1]}, true
	case first == "rpc" && kind == "service" && len(s.Tokens) > 2 && s.Tokens[2] == "(":
		return Addition{Kind: first, Name: s.Tokens[1]}, true
	case kind == "message" && !s.Block:
		// "[optional|repeated] <type> <name> = <number>": the type is a name
		// or map<...>, which ends in a name or a ">".
		at := slices.Index(s.Tokens, "=")
		if at < 2 || !isWord(s.Tokens[at-1]) || !isWord(s.Tokens[at-2]) && s.Tokens[at-2] != ">" || slices.Contains([]string{"option", "reserved", "extensions", "required"}, first) || slices.Contains(s.Tokens, "[") {
			return Addition{}, false
		}
		return Addition{Kind: "field", Name: s.Tokens[at-1]}, true
	}
	return Addition{}, false
}

// entryName is the name of the message the compiler makes for the entries of
// a map field.
func entryName(field string) string {
	var b strings.Builder
	for part := range strings.SplitSeq(field, "_") {
		if part != "" {
			b.WriteString(strings.ToUpper(part[:1]) + part[1:])
		}
	}
	return b.String() + "Entry"
}

// isWord reports whether a token is a name.
func isWord(token string) bool { return wordByte(token[0]) && (token[0] < '0' || token[0] > '9') }

// equal reports whether two statements are the same, their bodies too.
func (s Statement) equal(other Statement) bool {
	return s.Block == other.Block && slices.Equal(s.Tokens, other.Tokens) && slices.EqualFunc(s.Body, other.Body, Statement.equal)
}

// head is the start of a statement, for a reason that names it.
func (s Statement) head() string {
	return strings.Join(s.Tokens[:min(len(s.Tokens), 4)], " ")
}

// Mentions reports whether a statement of the file holds the name as a word
// of its own.
func (f File) Mentions(name string) bool {
	return mentions(f.Statements, name)
}

func mentions(statements []Statement, name string) bool {
	return slices.ContainsFunc(statements, func(s Statement) bool {
		return slices.Contains(s.Tokens, name) || mentions(s.Body, name)
	})
}
