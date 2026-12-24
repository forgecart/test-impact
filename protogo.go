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
	"strconv"
	"strings"
)

// What the Go code generated from a proto file is called.
//
// The code itself is not read: where a job makes it, no tree holds it. Its
// functions, its types, its constants and its variables are told by their
// names, which the generators make of those the proto file declares: that of
// messages and enums (protoc-gen-go), and those of services, Connect's and
// gRPC's (protoc-gen-connect-go, protoc-gen-go-grpc). What they give no such
// name to is another generator's work and may hold anything of the file.

// generator is which generator wrote a Go file.
type generator int

const (
	anotherGenerator generator = iota
	messageGenerator
	serviceGenerator
)

// grpcFile is the end of the name of the file that gRPC's own generator
// writes the services of a proto file to.
const grpcFile = "_grpc.pb.go"

// registration reports whether a function of a generated file is one that
// every process runs, as it registers what the file declares. The one that
// hands out the raw descriptor of the file is none.
func registration(fn string) bool {
	return fn == "init" || fn == VarsFunc || strings.HasPrefix(fn, "file_") && !strings.HasSuffix(fn, "_rawDescGZIP")
}

// generatedFrom reports whether a Go file is named as one that a generator
// writes for a proto file, whose code goes to dir or below, and by which: after
// the file, and after no other one whose name is longer (orders_v2.pb.go is not
// of orders.proto where there is an orders_v2.proto).
func (s *selection) generatedFrom(name, dir, file string) (by generator, ok bool) {
	if !strings.HasPrefix(name, dir+"/") {
		return 0, false
	}
	base := path.Base(name)
	of := strings.TrimSuffix(path.Base(file), ".proto")
	rest, ok := strings.CutPrefix(base, of)
	if !ok || !strings.HasPrefix(rest, ".") && !strings.HasPrefix(rest, "_") {
		return 0, false
	}
	for at := len(of) + 1; at < len(base); at++ {
		if (base[at] == '.' || base[at] == '_') && s.protoSources().names[base[:at]] {
			return 0, false
		}
	}
	switch rest {
	case ".pb.go":
		return messageGenerator, true
	case connectFile, grpcFile:
		return serviceGenerator, true
	}
	return anotherGenerator, true
}

// goNames are the names that the declarations of a proto file have in the Go
// code generated from it.
type goNames struct {
	// types are the messages and the enums, by the name of their type, and
	// rpcs the services, each with the names of its rpcs, in small letters:
	// the generators write a service's name with a small first letter too.
	types map[string]goType
	rpcs  map[string]map[string]bool
	// services are those that changed.
	services map[string]bool
}

// goType is a message, or an enum, and whether it is one of those that changed
// or that hold one.
type goType struct{ enum, held bool }

func goNamesOf(of *protoChange, file string) goNames {
	names := goNames{types: map[string]goType{}, rpcs: map[string]map[string]bool{}, services: map[string]bool{}}
	for _, f := range of.files[file] {
		for _, d := range f.Declared() {
			held := of.held[file][d.Name()]
			switch d.Kind {
			case "service":
				// One whose rpcs differ from version to version changed, and
				// all of its code with it.
				service := strings.ToLower(goTypeName(d.Path))
				names.rpcs[service] = map[string]bool{}
				names.services[service] = file == of.file && of.change.Changed[d.Name()]
			case "rpc":
				names.rpcs[strings.ToLower(goTypeName(d.Path[:1]))][strings.ToLower(goTypeName(d.Path[1:]))] = held
			default:
				names.types[goTypeName(d.Path)] = goType{enum: d.Kind == "enum", held: held}
			}
		}
	}
	return names
}

// changed reports whether a function of a generated file is one of what
// changed, or may be: of a message or an enum that did or that holds one, of an
// rpc that takes or returns one, or of a service that changed; a method that
// hands out the raw descriptor of the whole file; or one that belongs to
// nothing the file declares, as the function they have that from does.
func (n goNames) changed(by generator, fn string) bool {
	recv, method, isMethod := strings.Cut(fn, ".")
	known := false
	// The type itself, or one made for it: the wrapper of a oneof's field, a
	// builder, whose names the generator starts with the message's.
	for name := strings.TrimPrefix(recv, "case_"); name != "" && isMethod; name = beforeUnderscore(name) {
		t, ok := n.types[name]
		switch {
		case ok && name == recv:
			return t.held || t.enum && method == "EnumDescriptor" || !t.enum && method == "Descriptor"
		case t.held:
			return true
		}
		known = known || ok
	}
	if by == messageGenerator {
		return !known
	}
	fn = strings.ToLower(fn)
	for service, rpcs := range n.rpcs {
		if !strings.Contains(fn, service) {
			continue
		}
		known = true
		for rpc, held := range rpcs {
			// What another generator writes for a service may say something of
			// each of its rpcs.
			if held && (by == anotherGenerator || strings.Contains(strings.Replace(fn, service, "", 1), rpc)) {
				return true
			}
		}
		if n.services[service] {
			return true
		}
	}
	return !known
}

// beforeUnderscore is a name up to its last "_"; "" for one that has none.
func beforeUnderscore(name string) string {
	return name[:max(strings.LastIndexByte(name, '_'), 0)]
}

// goTypeName is the name protoc-gen-go gives the type of a message or an enum,
// by its path: each word starts with a capital, and a "_" stands between the
// names of messages within one another (protogen's GoCamelCase).
func goTypeName(at []string) string {
	name := strings.Join(at, ".")
	small := func(i int) bool { return i < len(name) && 'a' <= name[i] && name[i] <= 'z' }
	var out []byte
	for i := 0; i < len(name); i++ {
		switch c := name[i]; {
		case c == '_' && (i == 0 || name[i-1] == '.'):
			out = append(out, 'X')
		case (c == '.' || c == '_') && small(i+1):
		case c == '.':
			out = append(out, '_')
		case small(i):
			out = append(out, c-'a'+'A')
			for ; small(i + 1); i++ {
				out = append(out, name[i+1])
			}
		default:
			out = append(out, c)
			for ; small(i+1) && (c < '0' || c > '9'); i++ {
				out = append(out, name[i+1])
			}
		}
	}
	return string(out)
}

// generatedUses are names that code of the workspace takes from a package of
// generated code, in dir, whose clause says pkg.
type generatedUses struct {
	dir, pkg string
	names    []string
}

// dataUses returns, for each package of the code generated for what changed,
// the names that code of the workspace takes from it and that may stand for
// something else now, or whose meaning nobody knows. A constant or a variable
// is read without executing anything of the generated code, so no record says
// who did, as one does of a function.
func (s *selection) dataUses(of *protoChange) []generatedUses {
	return once(s, "names of generated code", Change{Path: of.file}, func() []generatedUses { return s.readDataUses(of) })
}

func (s *selection) readDataUses(of *protoChange) []generatedUses {
	p := s.protoSources()
	// A package a landing changed may import one that it did not at the map's
	// commit.
	landed := map[string]bool{}
	for _, c := range s.in.Since {
		if strings.HasSuffix(c.Path, ".go") {
			landed[path.Dir(c.Path)] = true
		}
	}
	var out []generatedUses
	for _, dir := range slices.Sorted(maps.Keys(s.in.Map.Packages)) {
		same, pkg := s.namesIn(of, dir)
		if same == nil {
			continue
		}
		used := map[string]bool{}
		know := func(name string) {
			if _, known := same[name]; !known {
				same[name] = true
			}
		}
		for file, funcs := range s.ix.byFile {
			for _, at := range funcs {
				if path.Dir(file) == dir {
					_, fn := splitKey(s.in.Map.Funcs[at])
					name, _, _ := strings.Cut(fn, ".")
					know(name)
				}
			}
		}
		for _, file := range s.in.Source.GoFiles(dir) {
			if !p.tree[file] {
				continue
			}
			// What the tree holds of the package is judged as any Go file.
			src := s.in.Source.New(file)
			parsed, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution)
			if err != nil {
				continue
			}
			for _, decl := range parsed.Decls {
				for _, name := range declaredKeys(decl) {
					know(name)
				}
			}
			namesAfter(src, "", func(name string) {
				if is, known := same[name]; known && !is {
					used[name] = true
				}
			})
		}
		for _, user := range slices.Concat(s.ix.importers[dir], sortedKeys(landed)) {
			for _, file := range slices.Concat(s.in.Source.GoFiles(user), s.in.Source.TestFiles(user)) {
				if !p.tree[file] {
					continue
				}
				takenFrom(s.in.Source.New(file), s.in.Config.ImportPath(dir), pkg, func(name string) {
					if !same[name] && !strings.HasPrefix(name, "File_") && !strings.HasPrefix(name, "E_") {
						used[name] = true
					}
				})
			}
		}
		if len(used) > 0 {
			out = append(out, generatedUses{dir, pkg, slices.Sorted(maps.Keys(used))})
		}
	}
	return out
}

// namesIn returns the names that the generators give, in the package of
// generated code in dir, to what its proto files declare, each with whether it
// stands for the same before the change and after it, and the name in the
// package's clause; nil for a package that holds nothing generated for what
// changed. Not the same are the values of a changed enum that differ and the
// maps of their names, and the default and the number of a field in a message
// that changed or holds what did. A type counts as the same: whoever names one
// is found by that (routes.meets).
func (s *selection) namesIn(of *protoChange, dir string) (names map[string]bool, pkg string) {
	made := map[string]bool{".": true}
	for _, at := range of.dirs {
		made[at] = true
	}
	// The code of services goes to a directory below that of messages.
	at := dir
	for !made[at] {
		at = path.Dir(at)
	}
	if of.holds[at] == "" {
		return nil, ""
	}
	if pkg = path.Base(dir); at == dir {
		pkg = of.holds[dir]
	}
	names = map[string]bool{}
	note := func(same bool, all ...string) {
		for _, name := range all {
			was, had := names[name]
			names[name] = same && (was || !had)
		}
	}
	for file, versions := range of.every {
		if of.dirs[file] != at {
			continue
		}
		for _, f := range versions {
			for _, d := range f.Declared() {
				name, held := goTypeName(d.Path), of.held[file][d.Name()]
				switch d.Kind {
				case "message":
					note(true, name, name+"_builder")
					for _, member := range d.Members() {
						member = name + "_" + goTypeName([]string{member})
						// One that another name has too gets a "_".
						note(true, member, member+"_", member+"_not_set_case")
						note(!held, member+"_case", "Default_"+member)
					}
				case "enum":
					note(true, name)
					note(!held, name+"_name", name+"_value")
					// The name of a value starts with that of the message the
					// enum stands in, or else with the enum's.
					if len(d.Path) > 1 {
						name = goTypeName(d.Path[:len(d.Path)-1])
					}
					for _, value := range d.Members() {
						note(file != of.file || !slices.Contains(of.change.Members[d.Name()], value), name+"_"+value)
					}
				case "service":
					note(true, name+"Name", d.Path[0]+"Name", name+"_ServiceDesc", "Unsafe"+name+"Server")
					for _, kind := range serviceTypes {
						note(true, name+kind, "New"+name+kind, "Register"+name+kind, "Unimplemented"+name+kind)
					}
				case "rpc":
					// Connect's names, of both its versions, and gRPC's.
					service, rpc := goTypeName(d.Path[:1]), goTypeName(d.Path[1:])
					note(true, service+rpc+"Procedure", service+rpc+"ClientStream", service+rpc+"ServerStream")
					note(true, service+"_"+rpc+"_FullMethodName", service+"_"+rpc+"Client", service+"_"+rpc+"Server")
				}
			}
		}
	}
	return names, pkg
}

// takenFrom hands on the exported names that a Go file takes from the package
// of importPath, whose clause says pkg: every one the file holds where it
// imports the package with a ".".
func takenFrom(src []byte, importPath, pkg string, take func(name string)) {
	if !bytes.Contains(src, []byte(importPath)) {
		return
	}
	file, err := parser.ParseFile(token.NewFileSet(), "", src, parser.ImportsOnly)
	if err != nil {
		return
	}
	for _, spec := range file.Imports {
		if at, err := strconv.Unquote(spec.Path.Value); err != nil || at != importPath {
			continue
		}
		switch {
		case spec.Name == nil:
			namesAfter(src, pkg+".", take)
		case spec.Name.Name == ".":
			namesAfter(src, "", take)
		default:
			namesAfter(src, spec.Name.Name+".", take)
		}
	}
}

// namesAfter hands on the exported names in a text that stand after another
// one, each of them where that is "".
func namesAfter(src []byte, before string, take func(name string)) {
	for at := 0; at < len(src); at++ {
		next := bytes.Index(src[at:], []byte(before))
		if next < 0 {
			return
		}
		at += next + len(before)
		start := at
		for at < len(src) && wordBytes[src[at]] {
			at++
		}
		if name := string(src[start:at]); ast.IsExported(name) {
			take(name)
		}
	}
}
