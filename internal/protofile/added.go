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
// or a field of one, an extension, a field that is required or has options,
// which may ask something of a message that does not set it, and a name that
// may change the Go name of another (renames).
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
	for _, a := range added {
		if kind != "message" || len(a.In) > len(within) {
			continue
		}
		if had := a.renames(old, false); had != "" {
			return nil, "the " + a.Kind + " " + a.Name + " came beside " + had + ", which the generated code may name otherwise by now"
		}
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

// renames returns a field or a oneof of a message, whose body before the
// addition that is, which the generated Go code may name otherwise now that
// the addition stands beside it; "" for none. Where two names clash in Go,
// the generator writes a "_" or a number behind one of them, and that need
// not be the one that came: of two fields (or a field and a oneof) with the
// same name in Go, or of which one is named as a method of the other is, and
// of a field of a oneof (inOneof) and a message or an enum of its name.
func (a Addition) renames(body []Statement, inOneof bool) string {
	came := plain(a.Name)
	for _, s := range body {
		name := ""
		switch at := slices.Index(s.Tokens, "="); {
		case s.Tokens[0] == "oneof" && len(s.Tokens) == 2:
			if had := a.renames(s.Body, true); had != "" {
				return had
			}
			name = s.Tokens[1]
		case at > 1:
			name = s.Tokens[at-1]
		default:
			continue
		}
		had := plain(name)
		if a.Kind == "field" && (came == had || slices.ContainsFunc(fieldMethods, func(method string) bool { return came == method+had || had == method+came })) ||
			a.Kind != "field" && inOneof && came == had {
			return name
		}
	}
	return ""
}

// fieldMethods are what the names of the methods a field has in Go start
// with, before the field's own, without capitals.
var fieldMethods = []string{"get", "set", "has", "clear", "which"}

// plain is a name without its capitals and its "_": two names that are the
// same in Go are the same in it. A "_" that starts a name is an X in Go.
func plain(name string) string {
	if name[0] == '_' {
		name = "x" + name
	}
	return strings.ToLower(strings.ReplaceAll(name, "_", ""))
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

// Declares returns the names of the messages and the enums a file declares
// outside any message, and those of its services.
func (f File) Declares() (types, services []string) {
	for _, s := range f.Statements {
		if !s.Block || len(s.Tokens) < 2 {
			continue
		}
		// An edition's file may have "export" or "local" before the kind.
		switch name := s.Tokens[len(s.Tokens)-1]; s.Tokens[len(s.Tokens)-2] {
		case "message", "enum":
			types = append(types, name)
		case "service":
			services = append(services, name)
		}
	}
	return types, services
}

// NewCalls returns the services of the old version of a file that have an rpc
// in the updated one which they did not have as it is: one that came, or that
// takes or returns something else than before. A type written by hand to serve
// such a service serves it no more. The options of an rpc change nothing of
// that, and a service that came had no such type.
func NewCalls(old, updated File) (services []string) {
	rpcs := func(f File) map[string][][]string {
		calls := map[string][][]string{}
		for _, s := range f.Statements {
			if s.Tokens[0] != "service" || len(s.Tokens) != 2 {
				continue
			}
			calls[s.Tokens[1]] = [][]string{}
			for _, rpc := range s.Body {
				if rpc.Tokens[0] == "rpc" {
					calls[s.Tokens[1]] = append(calls[s.Tokens[1]], rpc.Tokens)
				}
			}
		}
		return calls
	}
	had := rpcs(old)
	for service, calls := range rpcs(updated) {
		before, stood := had[service]
		if stood && slices.ContainsFunc(calls, func(rpc []string) bool {
			return !slices.ContainsFunc(before, func(was []string) bool { return slices.Equal(was, rpc) })
		}) {
			services = append(services, service)
		}
	}
	slices.Sort(services)
	return services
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
