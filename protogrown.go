// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"go/ast"
	"path"
	"slices"
	"strings"

	"github.com/forgecart/test-impact/internal/protofile"
)

// Which tests see that Go types have other methods since the rpcs of a service
// changed.
//
// For a service the generators write the interface of its client and that of what
// serves it, with a method for each rpc, and a type that answers every rpc with
// "unimplemented", for the types that are written by hand to embed. An rpc that
// comes or goes gives them a method or takes one, and code that was there may tell
// without a word of the rpc, and without executing anything that was generated:
//
//   - It asks a value whether it is one of the interfaces, or a type whether it
//     has the methods of one. What serves the service by hand is no such value any
//     more (inHand.asks).
//   - It lists the methods of a type that embeds the one that answers. For that
//     type the method came as one does that is written there, and the tests see it
//     that would see such a one (listsRPCs, usersWhoList). That an interface of the
//     workspace has a method of the rpc's name is no reason: it has it with a
//     request of its own, or with one that came with the rpc and that no code
//     names yet.
//
// A binary that such a type keeps from being built is found apart (protoserved.go).

// regrown returns the services of a changed proto file that have other rpcs than
// they had, by their names in Go, each with those that came, went, or take or
// return something else; with all of them where that cannot be told.
func (s *selection) regrown(of *protoChange) map[string][]string {
	is, readable := protofile.File{}, true
	if src := s.judged(of.file); src != nil {
		is, readable = protofile.Parse(src)
	}
	now, out := is.Calls(), map[string][]string{}
	for _, src := range s.former(of.file) {
		was, _ := protofile.Parse(src)
		for service, calls := range was.Calls() {
			for _, call := range slices.Concat(calls, now[service]) {
				if !readable || !slices.Contains(calls, call) || !slices.Contains(now[service], call) {
					name := goTypeName([]string{service})
					out[name] = append(out[name], goTypeName([]string{call.Name}))
				}
			}
		}
	}
	return out
}

// listsRPCs picks the tests that may see the methods of the types generated for
// the services of a changed proto file, or of one that embeds them, where those
// are others by now.
func (s *selection) listsRPCs(of *protoChange) (reached bool) {
	var types, methods []string
	for service, rpcs := range s.regrown(of) {
		for _, kind := range serviceTypes {
			types = append(types, service+kind, "Unimplemented"+service+kind)
		}
		methods = append(methods, rpcs...)
	}
	if len(types) == 0 {
		return false
	}
	slices.Sort(types)
	slices.Sort(methods)
	methods = slices.Compact(methods)
	// Beside the messages, or where connect's generator puts them.
	for dir, pkg := range map[string]string{of.dir: of.pkg, path.Join(of.dir, of.pkg+"connect"): of.pkg + "connect"} {
		reached = s.usersWhoList(dir, pkg, types, methods, of.file+" (another method for each rpc that did, for a test that may list the methods of a type or render a template that names one)") || reached
	}
	return reached
}

// asks says how an expression asks a value, or a type, for a generated interface
// of a service that has other rpcs now: by an assertion, a case of a switch, a
// type's argument as in reflect.TypeFor[T](), or a nil of its pointer, by which
// reflect.TypeOf gets it. Any name that holds the service's counts, for each
// generator has a name of its own for the interface.
func (h *inHand) asks(node ast.Node) string {
	var of []ast.Expr
	switch x := node.(type) {
	case *ast.TypeAssertExpr:
		of = []ast.Expr{x.Type}
	case *ast.TypeSwitchStmt:
		for _, clause := range x.Body.List {
			of = append(of, clause.(*ast.CaseClause).List...)
		}
	case *ast.IndexExpr:
		of = []ast.Expr{x.Index}
	case *ast.IndexListExpr:
		of = x.Indices
	case *ast.CallExpr:
		if to, ok := x.Fun.(*ast.ParenExpr); ok && len(x.Args) == 1 {
			of = []ast.Expr{to.X}
		}
	}
	for _, e := range of {
		if pointer, ok := e.(*ast.StarExpr); ok {
			e = pointer.X
		}
		name := ""
		switch x := e.(type) {
		case *ast.Ident:
			name = x.Name
		case *ast.SelectorExpr:
			name = x.Sel.Name
		}
		if slices.ContainsFunc(h.services, func(service string) bool { return strings.Contains(name, service) }) {
			return "asks for " + name
		}
	}
	return ""
}
