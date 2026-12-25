// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"cmp"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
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
//     has the methods of one, by the name that the generated code has for it or by
//     one that the workspace gives it (otherNames). What serves the service by hand
//     is no such value any more (inHand.asks). One that asks by the address of a
//     variable, as errors.As does, is not seen.
//   - It lists the methods of a type that embeds the one that answers. For that
//     type the method came as one does that is written there, and the tests see it
//     that would see such a one (listsRPCs, usersWhoList).
//   - It asks a value for a method of that name, by an interface written by hand or
//     by reflection. An interface can have that very method only where the rpc takes
//     and returns messages that were there: one that came with it no code names yet.
//     So the name counts for such an rpc alone, beside one that is looked up as a
//     text (askedByName).
//
// A binary that such a type keeps from being built is found apart (protoserved.go).

// grownCall is an rpc that came, went, or takes or returns something else, by its
// method. known is set where each of its messages may have been there before, in the
// file or in another one.
type grownCall struct {
	method string
	known  bool
}

// regrown returns the services of a changed proto file that have other rpcs than
// they had, by their names in Go, each with those that came, went, or take or
// return something else; every service with all of them where a version of the file
// cannot be read.
func (s *selection) regrown(of *protoChange) map[string][]grownCall {
	var versions []protofile.File
	came, readable := map[string]bool{}, true
	for at, src := range slices.Concat([][]byte{s.judged(of.file)}, s.former(of.file)) {
		f, ok := protofile.Parse(src)
		versions, readable = append(versions, f), readable && (ok || src == nil)
		for _, d := range f.Declared() {
			came[d.Path[len(d.Path)-1]] = at == 0
		}
	}
	out := map[string][]grownCall{}
	add := func(service string, calls []protofile.Call) {
		if len(calls) == 0 && readable {
			return
		}
		service = goTypeName([]string{service})
		of := out[service]
		for _, call := range calls {
			of = append(of, grownCall{goTypeName([]string{call.Name}), !readable || !came[call.Request] && !came[call.Response]})
		}
		out[service] = of
	}
	now := versions[0].Calls()
	for at, f := range versions {
		for service, calls := range f.Calls() {
			switch {
			case !readable:
				add(service, calls)
			case at > 0:
				add(service, slices.DeleteFunc(slices.Concat(calls, now[service]), func(call protofile.Call) bool {
					return slices.Contains(calls, call) && slices.Contains(now[service], call)
				}))
			}
		}
	}
	return out
}

// listsRPCs picks the tests that may see the methods of the types generated for
// the services of a changed proto file, or of one that embeds them, where those
// are others by now: every one that uses such a type where something that was there
// asks for one of the methods by its name.
func (s *selection) listsRPCs(of *protoChange) (reached bool) {
	var types, methods []string
	why, grown := "", s.regrown(of)
	services := slices.Sorted(maps.Keys(grown))
	for _, service := range services {
		for _, kind := range serviceTypes {
			types = append(types, service+kind, "Unimplemented"+service+kind)
		}
		for _, call := range grown[service] {
			methods, why = append(methods, call.method), cmp.Or(why, s.askedByName(call))
		}
	}
	if len(types) == 0 {
		return false
	}
	// Code that a build left in the tree is asked for nothing, as where there is
	// none.
	tree, spread, left := s.protoSources().tree, s.spread, s.left
	s.spread, s.left = map[string]bool{}, func(file string) bool { return !tree[file] }
	defer func() { s.spread, s.left = spread, left }()
	origin := of.file + " (another method for each rpc that did, for a test that may list the methods of a type or render a template that names one)"
	// They stand beside the messages, or where connect's generator puts them. One of
	// a generator with other names is told by the methods that the map has of it.
	for _, at := range [][2]string{{of.dir, of.pkg}, {path.Join(of.dir, of.pkg+"connect"), of.pkg + "connect"}} {
		named := slices.Clone(types)
		for _, f := range s.ix.byDir[at[0]] {
			_, fn := splitKey(s.in.Map.Funcs[f])
			receiver, _, method := strings.Cut(fn, ".")
			if method && !slices.Contains(named, receiver) && slices.ContainsFunc(services, func(service string) bool { return strings.Contains(receiver, service) }) {
				named = append(named, receiver)
			}
		}
		if why != "" {
			reached = s.users(at[0], at[1], named, nil, origin+": "+why) || reached
		} else {
			reached = s.usersWhoList(at[0], at[1], named, methods, origin) || reached
		}
	}
	return reached
}

// askedByName says what may ask for the method of an rpc by its name, "" where
// nothing does.
func (s *selection) askedByName(call grownCall) string {
	if call.known {
		return cmp.Or(s.askedOutside().names[folded(call.method)], s.askedFor(call.method))
	}
	if file := s.lookedUp()[call.method]; file != "" {
		return file + " looks a method of that name up"
	}
	return ""
}

// asks says how an expression asks a value, or a type, for a generated interface
// of a service that has other rpcs now: by an assertion, a case of a switch, a
// type's argument as in reflect.TypeFor[T](), or a pointer to it, by which
// reflect.TypeOf gets it: a nil, or a new one.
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
		} else if by, ok := x.Fun.(*ast.Ident); ok && by.Name == "new" {
			of = x.Args
		}
	}
	for _, e := range of {
		if name := h.interfaceIn(e); name != "" {
			return "asks for " + name
		}
	}
	return ""
}

// interfaceIn returns the name in the text of a type that may be a generated
// interface of a service that has other rpcs now, "" where there is none. Any that
// holds the service's may be, for each generator has a name of its own for it, but
// for the constants that connect's and gRPC's have for the names of services and
// rpcs.
func (h *inHand) interfaceIn(of ast.Expr) (name string) {
	if of == nil {
		return ""
	}
	ast.Inspect(of, func(node ast.Node) bool {
		if x, ok := node.(*ast.Ident); ok && name == "" {
			constant := strings.HasSuffix(x.Name, "Name") || strings.HasSuffix(x.Name, "Procedure")
			if h.renamed[x.Name] || !constant && slices.ContainsFunc(h.services, func(service string) bool { return strings.Contains(x.Name, service) }) {
				name = x.Name
			}
		}
		return name == ""
	})
	return name
}

// otherNames finds the types of the workspace that are such an interface under a
// name of their own: declared as one, or an interface that embeds one.
func (s *selection) otherNames(h *inHand) {
	h.renamed = map[string]bool{}
	for more := len(h.services) > 0; more; {
		more = false
		for dir := range s.in.Map.Packages {
			for _, file := range s.treeFiles(dir) {
				src := s.in.Source.New(file)
				if !mentionsAny(src, h.services...) && !mentionsAny(src, slices.Collect(maps.Keys(h.renamed))...) {
					continue
				}
				parsed, _ := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution)
				ast.Inspect(parsed, func(node ast.Node) bool {
					spec, ok := node.(*ast.TypeSpec)
					if !ok || h.interfaceIn(spec.Name) != "" {
						return true
					}
					of := []ast.Expr{spec.Type}
					switch t := spec.Type.(type) {
					case *ast.Ident, *ast.SelectorExpr:
					case *ast.InterfaceType:
						of = nil
						for _, field := range t.Methods.List {
							if len(field.Names) == 0 {
								of = append(of, field.Type)
							}
						}
					default:
						return true
					}
					if slices.ContainsFunc(of, func(e ast.Expr) bool { return h.interfaceIn(e) != "" }) {
						h.renamed[spec.Name.Name], more = true, true
					}
					return true
				})
			}
		}
	}
}
