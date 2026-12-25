// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/forgecart/test-impact/internal/protofile"
)

// Which binaries a new rpc may keep from being built.
//
// A generated interface has a method for each rpc of its service. A type written by
// hand is one of its values, to serve the service or to stand in for it in a test,
// as long as it has them all. When an rpc comes, or takes or returns another
// message, that type lacks a method until somebody writes it, and nothing compiles
// that takes the type for the interface. No recording says which code does. But
// such a type has a method for each rpc that was there, so it is found by these: it
// is a type of the workspace that had them all, by itself or with what it embeds,
// and lacks one by now. One that embeds a type or an interface generated for the
// service has every method from that, but for an rpc that it has a method of its own
// for: that one hides the other, and has the messages that the rpc had.
//
// The binaries that hold such a type are those that link its package, and that of
// its package for one of a test file. A test of each shows whether it is built
// (compileProtos).

// handServers are the types of the workspace that may lack a method of a service of
// a changed proto file by now, by the directory of their package. every is set where
// nobody can tell: a version of the file that was cannot be read, or a service had
// no rpc, whose interface any type was a value of.
type handServers struct {
	every bool
	types map[string][]*methodSet
}

// serversOf finds them, once for all the levels of a plan.
func (s *selection) serversOf(of *protoChange) handServers {
	return once(s, "servers of a proto file", Change{Path: of.file}, func() handServers { return s.readServers(of) })
}

func (s *selection) readServers(of *protoChange) handServers {
	is, readable := protofile.File{}, true
	if src := s.judged(of.file); src != nil {
		is, readable = protofile.Parse(src)
	}
	now := is.Calls()
	// had are the rpcs that the services had which have others now.
	had, messages := map[string][]protofile.Call{}, map[string]bool{}
	for _, src := range s.former(of.file) {
		was, ok := protofile.Parse(src)
		if src != nil && !ok {
			return handServers{every: true}
		}
		for service, calls := range was.Calls() {
			switch {
			case readable && !came(calls, now[service]):
			case len(calls) == 0:
				return handServers{every: true}
			default:
				had[service] = append(had[service], calls...)
			}
		}
		for _, d := range was.Declared() {
			messages[d.Path[len(d.Path)-1]] = d.Kind == "message"
		}
	}
	if len(had) == 0 {
		return handServers{}
	}
	// A type with all the methods names a message of the file in one, unless the
	// rpcs of a service take and return those of other files alone.
	needs := []byte(s.in.Config.ImportPath(of.dir))
	for _, calls := range had {
		if !slices.ContainsFunc(calls, func(call protofile.Call) bool { return messages[call.Request] || messages[call.Response] }) {
			needs = nil
		}
	}
	servers := map[string][]*methodSet{}
	for dir := range s.in.Map.Packages {
		for _, t := range s.methodsLike(dir, had, needs) {
			for service, calls := range had {
				lacks := func(call protofile.Call) bool { return !t.serves(service, call) }
				served := !slices.ContainsFunc(calls, lacks) || t.embeds && slices.ContainsFunc(calls, func(call protofile.Call) bool { return !lacks(call) })
				wants := func(call protofile.Call) bool {
					_, own := t.methods[goTypeName([]string{call.Name})]
					// That the rpc takes the messages of that name of another
					// package now, or a stream of them, their names do not show.
					unlike := func(was protofile.Call) bool {
						return was.Name == call.Name && was.Request == call.Request && was.Response == call.Response && was.Ends != call.Ends
					}
					return lacks(call) && !t.generated[service] || own && (lacks(call) || slices.ContainsFunc(calls, unlike))
				}
				if served && (!readable || slices.ContainsFunc(now[service], wants)) {
					servers[dir] = append(servers[dir], t)
					break
				}
			}
		}
	}
	return handServers{types: servers}
}

// came reports whether some rpcs have one that the others do not.
func came(others, some []protofile.Call) bool {
	return slices.ContainsFunc(some, func(call protofile.Call) bool { return !slices.Contains(others, call) })
}

// methodSet is a type of a package with the methods that are declared for it, each
// with the names that its signature is written with.
type methodSet struct {
	name, file string
	methods    map[string]map[string]bool
	// embeds is set where it embeds anything, and generated holds the services
	// whose name something has that it embeds.
	embeds    bool
	generated map[string]bool
}

// serves reports whether the type has the method of an rpc: one of its name that
// takes its request and returns its response, or the stream that gRPC's generator
// names after the service.
func (t *methodSet) serves(service string, call protofile.Call) bool {
	names, ok := t.methods[goTypeName([]string{call.Name})]
	has := func(is func(name string) bool) bool {
		return ok && slices.ContainsFunc(slices.Collect(maps.Keys(names)), is)
	}
	message := func(of string) bool {
		of = goTypeName([]string{of})
		return has(func(name string) bool { return name == of || strings.HasSuffix(name, "_"+of) })
	}
	return message(call.Request) && message(call.Response) || has(func(name string) bool { return strings.HasPrefix(name, goTypeName([]string{service})+"_") })
}

// methodsLike returns the types that the files of the package in dir declare, those
// of its tests among them, where one of the files has the name of one of the rpcs of
// the services beside what it needs to name their messages.
func (s *selection) methodsLike(dir string, had map[string][]protofile.Call, needs []byte) []*methodSet {
	var calls []string
	for _, rpcs := range had {
		for _, call := range rpcs {
			calls = append(calls, goTypeName([]string{call.Name})+"(")
		}
	}
	files, texts, named := s.treeFiles(dir), map[string][]byte{}, false
	for _, file := range files {
		texts[file] = s.in.Source.New(file)
		named = named || bytes.Contains(texts[file], needs) && mentionsAny(texts[file], calls...)
	}
	if !named {
		return nil
	}
	types := map[string]*methodSet{}
	for _, name := range files {
		file, err := parser.ParseFile(token.NewFileSet(), "", texts[name], parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		// Tests may stand in a package of their own beside this one.
		of := func(typ string) *methodSet {
			key := file.Name.Name + "." + typ
			if types[key] == nil {
				types[key] = &methodSet{name: typ, file: name, methods: map[string]map[string]bool{}, generated: map[string]bool{}}
			}
			return types[key]
		}
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv != nil && len(d.Recv.List) == 1 {
					of(typeName(d.Recv.List[0].Type)).methods[d.Name.Name] = written(d.Type)
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if spec, ok := spec.(*ast.TypeSpec); ok {
						of(spec.Name.Name).declared(spec, name, had)
					}
				}
			}
		}
	}
	return slices.Collect(maps.Values(types))
}

// treeFiles returns the Go files of the package in dir that the tree under test
// holds, its test files among them, without those that a build left there: the plan
// is the same behind a build.
func (s *selection) treeFiles(dir string) []string {
	return slices.DeleteFunc(slices.Concat(s.in.Source.GoFiles(dir), s.in.Source.TestFiles(dir)), func(file string) bool { return !s.protoSources().tree[file] })
}

// declared notes what the type's declaration says: the file it stands in, what a
// struct type embeds, and the methods of an interface type.
func (t *methodSet) declared(spec *ast.TypeSpec, file string, had map[string][]protofile.Call) {
	t.file = file
	var embedded []*ast.Field
	switch of := spec.Type.(type) {
	case *ast.StructType:
		embedded = of.Fields.List
	case *ast.InterfaceType:
		embedded = of.Methods.List
		for _, field := range of.Methods.List {
			for _, name := range field.Names {
				t.methods[name.Name] = written(field.Type)
			}
		}
	}
	for _, field := range embedded {
		if len(field.Names) > 0 {
			continue
		}
		t.embeds = true
		for name := range written(field.Type) {
			for service := range had {
				if strings.Contains(name, goTypeName([]string{service})) {
					t.generated[service] = true
				}
			}
		}
	}
}

// written returns the names that a type is written with.
func written(of ast.Node) map[string]bool {
	names := map[string]bool{}
	namesIn(of, names)
	return names
}

// interfacesOf returns the packages that hold the generated interfaces of the
// services of a proto file: the one that connect's generator writes under the
// package of the messages, where the map has it, and that package itself, where the
// map does not or shows code of another generator in it, such as gRPC's.
func (s *selection) interfacesOf(of *protoChange) []string {
	under := path.Join(of.dir, of.pkg+"connect")
	if _, ok := s.in.Map.Packages[under]; !ok {
		return []string{of.dir}
	}
	if slices.ContainsFunc(s.ix.byDir[of.dir], func(at int) bool {
		file, _ := splitKey(s.in.Map.Funcs[at])
		return !s.protoSources().generates(file)
	}) {
		return []string{of.dir, under}
	}
	return []string{under}
}

// unserved returns the tests of the binaries that a type written by hand may keep
// from being built since a proto file changed (serversOf), by the package of the
// binary, each with why.
func (s *selection) unserved(of *protoChange) (tests map[string][]int, why map[string]string) {
	tests, why = map[string][]int{}, map[string]string{}
	add := func(at int, reason string) {
		name := s.in.Map.Tests[at].Package
		tests[name], why[name] = append(tests[name], at), reason+", and no other test of the binary runs"
	}
	servers := s.serversOf(of)
	for _, under := range s.interfacesOf(of) {
		linked := map[int]bool{}
		for _, at := range s.ix.linkers[under] {
			if linked[at] = true; servers.every {
				add(at, "its binary links the package "+under+", and a type written by hand that serves a service of "+of.file+", whose rpcs changed, or stands in for it may not compile")
			}
		}
		for dir, types := range servers.types {
			for _, t := range types {
				holders := s.ix.linkers[dir]
				if strings.HasSuffix(t.file, "_test.go") {
					holders = s.testsIn(dir)
				}
				for _, at := range holders {
					if linked[at] {
						add(at, "its binary holds the type "+t.name+" of "+t.file+", which has a method for each rpc that a service of "+of.file+" had, and lacks one that it needs by now")
					}
				}
			}
		}
	}
	return tests, why
}
