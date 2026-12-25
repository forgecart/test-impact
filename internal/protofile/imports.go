// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package protofile

import (
	"slices"
	"strings"
)

// KeepsImports reports whether the Go code generated from two versions of a
// file surely imports the same packages: protoc-gen-go's, and that of Connect's
// and gRPC's services. It imports one for each file that the proto file
// imports, those that every message needs, and for a service the package of
// what each rpc takes and returns. So the versions have to agree in all that
// stands beside their messages and enums, the import lines, the options and the
// extensions among it, and in their services, and each has to declare a
// message. Two things within a message bring an import too: a default that is
// no finite number (the package math), and an option that chooses which code is
// generated (features).
func KeepsImports(old, updated File) bool {
	services := func(f File) []Statement {
		return slices.DeleteFunc(slices.Clone(f.Statements), func(s Statement) bool {
			kind, _ := s.declaresIn("")
			return kind != "service"
		})
	}
	message := func(s Statement) bool {
		kind, _ := s.declaresIn("")
		return kind == "message"
	}
	same := func(of func(File) []Statement) bool {
		return slices.EqualFunc(of(old), of(updated), Statement.equal)
	}
	return slices.ContainsFunc(old.Statements, message) && slices.ContainsFunc(updated.Statements, message) &&
		same(func(f File) []Statement { return settings(f.Statements) }) && same(services) &&
		same(func(f File) []Statement { return choosing(f.Statements) })
}

// choosing are the statements among some, and in their bodies, that have the
// generator write other code than for any message (KeepsImports). A field whose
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
	return slices.ContainsFunc(f.Statements, func(s Statement) bool {
		return len(s.Tokens) > 2 && s.Tokens[0] == "import" && s.Tokens[1] == "public"
	})
}
