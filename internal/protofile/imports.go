// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package protofile

import (
	"maps"
	"slices"
	"strings"
)

// Moved says what may have the Go code generated from an updated version of a
// file import other packages than that of the old one: protoc-gen-go's, and
// that of Connect's and gRPC's services.
type Moved struct {
	// Came and Went are the files whose import line came or went, by the names
	// that the lines give them, sorted. The code of the messages imports the
	// package of each file that the proto file imports, used or not.
	Came, Went []string
	// Calls is set where the code of the services may import other packages than
	// it did among those of these files and the file's own: a service is another,
	// or none of the rpcs of one version alone takes or returns a message of the
	// file itself.
	Calls bool
	// Serves is set where the file declares a service, and Own where an rpc of
	// each version takes or returns a message that the file itself declares.
	Serves, Own bool
}

// None reports whether the code imports what it did.
func (m Moved) None() bool { return len(m.Came) == 0 && len(m.Went) == 0 && !m.Calls }

// ImportsMoved compares what the Go code generated from two versions of a file
// imports. ok is false where that does not follow from the import lines and the
// services alone: a version declares no message, or one of them alone a
// service; something else that stands beside the messages, the enums and the
// services differs, such as an option or an extension; an import line that came
// or went has more words than the file's name (public, weak, option); or
// something within a message brings an import of its own: a default that is no
// finite number (the package math), and an option that chooses which code is
// generated (features).
func ImportsMoved(old, updated File) (moved Moved, ok bool) {
	of := func(f File, kind string) []Statement {
		return slices.DeleteFunc(slices.Clone(f.Statements), func(s Statement) bool {
			is, _ := s.declaresIn("")
			return is != kind
		})
	}
	same := func(of func(File) []Statement) bool {
		return slices.EqualFunc(of(old), of(updated), Statement.equal)
	}
	was, is := of(old, "service"), of(updated, "service")
	switch {
	case len(of(old, "message")) == 0 || len(of(updated, "message")) == 0 || (len(was) == 0) != (len(is) == 0),
		!same(func(f File) []Statement { return settings(f.WithoutImports().Statements) }),
		!same(func(f File) []Statement { return choosing(f.Statements) }):
		return Moved{}, false
	}
	before, after := old.lines(), updated.lines()
	// gone returns those of some lines that the other version does not have.
	gone := func(lines, other map[string]string) (names []string, plain bool) {
		plain = true
		for _, name := range slices.Sorted(maps.Keys(lines)) {
			if manner, held := other[name]; !held || manner != lines[name] {
				names, plain = append(names, name), plain && lines[name] == ""
			}
		}
		return names, plain
	}
	went, plain := gone(before, after)
	came, plainly := gone(after, before)
	if !plain || !plainly {
		return Moved{}, false
	}
	moved.Came, moved.Went = came, went
	own, still := old.callsItself(), updated.callsItself()
	moved.Serves, moved.Own = len(is) > 0, own && still
	moved.Calls = own != still || !slices.EqualFunc(was, is, Statement.equal)
	return moved, true
}

// lines returns the import lines of the file: how each imports the file it
// names ("public", "weak" or "option"), "" for one that says no more.
func (f File) lines() map[string]string {
	lines := map[string]string{}
	for _, s := range f.Statements {
		if s.Tokens[0] != "import" {
			continue
		}
		manner, names := "", s.Tokens[1:]
		if names[0] == "public" || names[0] == "weak" || names[0] == "option" {
			manner, names = names[0], names[1:]
		}
		lines[text(names)] = manner
	}
	return lines
}

// callsItself reports whether an rpc of the file surely takes or returns a
// message that the file declares: by the name it has in the file, or by its full
// name. A name in part may be another file's.
func (f File) callsItself() bool {
	own, pkg := map[string]bool{}, "."
	if f.Package() != "" {
		pkg = "." + f.Package() + "."
	}
	declared := f.Declared()
	for _, d := range declared {
		if d.Kind == "message" {
			own[d.Name()], own[pkg+d.Name()] = true, true
		}
	}
	return slices.ContainsFunc(declared, func(d Declared) bool {
		if d.Kind != "rpc" {
			return false
		}
		request, response := d.ends()
		return slices.ContainsFunc([][]string{request, response}, func(words []string) bool {
			// "( [stream] <type> )", the second after its "returns".
			words = words[slices.Index(words, "(")+1:]
			if len(words) > 0 && words[0] == "stream" {
				words = words[1:]
			}
			name := strings.TrimSuffix(strings.Join(words, ""), ")")
			return own[name] || own["."+name]
		})
	})
}

// choosing are the statements among some, and in their bodies, that have the
// generator write other code than for any message (ImportsMoved). A field whose
// name or type is one of the words counts too.
func choosing(statements []Statement) []Statement {
	var out []Statement
	for _, s := range statements {
		if slices.ContainsFunc(s.Tokens, func(token string) bool {
			return token == "inf" || token == "nan" || strings.Contains(token, "features")
		}) {
			s.Body = nil
			out = append(out, s)
		}
		out = append(out, choosing(s.Body)...)
	}
	return out
}

// Public reports whether the file hands on to those that import it what
// another file declares (import public).
func (f File) Public() bool {
	return slices.Contains(slices.Collect(maps.Values(f.lines())), "public")
}
