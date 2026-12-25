// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/forgecart/test-impact/internal/protofile"
)

// What the code generated from a changed proto file imports (madeCode). It
// follows from the file, of which a plan has the version of each tree:
//
//   - the package of the messages imports the package of each file that an import
//     line names, used or not, but for one of the same Go package. So it imports
//     what the map says, without the lines that went and with those that came;
//   - the package of the services, below it, imports that of the messages for an
//     rpc that takes or returns one of the file, and those of the import lines
//     for the rpcs that do so with one of theirs. The package of the messages
//     waits for all of these. So what the services say changes nothing as long
//     as one of their rpcs names a message of the file itself;
//   - a package of proto.importsEvery imports the package of every proto file,
//     which only a file that came or went, or another go_package, changes.
//
// None of it is told where the code of the messages may import otherwise
// (protofile.ImportsMoved), where a recorded function shows that a generator
// nobody knows wrote code for the file, and where a line that came or went names
// a file that is not there to say its package. What a file hands on (import
// public), or a go_package that is another now, may change what the code of the
// files that import it does, and then no generated package is told.

// movedProto is a proto file that has the code generated from it import other
// packages than at the map's commit.
type movedProto struct {
	file, why string
	moved     protofile.Moved
}

// wellKnown are the packages that protobuf's Go module has for the proto files
// that come with the compiler, by the files' names.
var wellKnown = map[string]string{
	"google/protobuf/any.proto":             "google.golang.org/protobuf/types/known/anypb",
	"google/protobuf/api.proto":             "google.golang.org/protobuf/types/known/apipb",
	"google/protobuf/compiler/plugin.proto": "google.golang.org/protobuf/types/pluginpb",
	"google/protobuf/descriptor.proto":      "google.golang.org/protobuf/types/descriptorpb",
	"google/protobuf/duration.proto":        "google.golang.org/protobuf/types/known/durationpb",
	"google/protobuf/empty.proto":           "google.golang.org/protobuf/types/known/emptypb",
	"google/protobuf/field_mask.proto":      "google.golang.org/protobuf/types/known/fieldmaskpb",
	"google/protobuf/go_features.proto":     "google.golang.org/protobuf/types/gofeaturespb",
	"google/protobuf/source_context.proto":  "google.golang.org/protobuf/types/known/sourcecontextpb",
	"google/protobuf/struct.proto":          "google.golang.org/protobuf/types/known/structpb",
	"google/protobuf/timestamp.proto":       "google.golang.org/protobuf/types/known/timestamppb",
	"google/protobuf/type.proto":            "google.golang.org/protobuf/types/known/typepb",
	"google/protobuf/wrappers.proto":        "google.golang.org/protobuf/types/known/wrapperspb",
}

// changedProto notes in r what a changed proto file has the code generated from
// it import otherwise in a tree.
func (s *selection) changedProto(r *changedSources, file, why string, old bool) {
	cfg := s.in.Config
	versions := [][]byte{s.in.Source.Old(file), s.reader(old)(file)}
	var read []protofile.File
	var dirs []string
	public := false
	for _, src := range versions {
		if src == nil {
			continue
		}
		f, parses := protofile.Parse(src)
		dir, _, ok := goPackage(src, cfg)
		if !parses || !ok {
			r.every = why
			return
		}
		read, dirs, public = append(read, f), append(dirs, dir), public || f.Public()
	}
	if dirs = sortedSet(dirs); public || len(dirs) != 1 {
		r.every = why
		return
	}
	dir := dirs[0]
	if len(read) < 2 || s.byAnother(dir, file) {
		for _, dir := range append(slices.Clone(cfg.Generated.Proto.ImportsEvery), dir) {
			r.below[dir] = why
		}
		return
	}
	moved, ok := protofile.ImportsMoved(read[0], read[1])
	switch {
	case !ok:
		r.below[dir] = why
	case !moved.None():
		r.protos[dir] = append(r.protos[dir], movedProto{file: file, why: why, moved: moved})
	}
}

// byAnother reports whether a recorded function shows that a generator nobody
// knows wrote code for a proto file, whose Go code goes to dir.
func (s *selection) byAnother(dir, file string) bool {
	for name := range s.ix.byFile {
		if by, ok := s.generatedFrom(name, dir, file); ok && by == anotherGenerator {
			return true
		}
	}
	return false
}

// madeOfProtos puts into made what the changed proto files have the generated
// package in dir import otherwise in a tree.
func (s *selection) madeOfProtos(made *madeCode, dir string, old bool, r *changedSources) {
	if slices.Contains(s.in.Config.Generated.Proto.ImportsEvery, dir) {
		return
	}
	for at := dir; at != "." && at != "/"; at = path.Dir(at) {
		for _, p := range r.protos[at] {
			// A package with proto files of its own holds no services of another,
			// nor is there code of the services of a file that has none.
			if at != dir && (!p.moved.Serves || s.protoTree(old).goesTo(dir)) {
				continue
			}
			if made.why = s.madeOfProto(made, at, dir, old, p); made.why != "" {
				return
			}
			made.sources = append(made.sources, p.file)
		}
	}
}

// madeOfProto does so for one of them, whose messages' code goes to at, and says
// why it cannot be told what the package imports, "" where it can.
func (s *selection) madeOfProto(made *madeCode, at, dir string, old bool, p movedProto) string {
	cfg := s.in.Config
	tree, own := s.protoTree(old), cfg.ImportPath(at)
	switch {
	case at == dir && len(p.moved.Came) == 0 && len(p.moved.Went) == 0:
		return ""
	case at != dir && !p.moved.Own:
		return p.why + ", and its services may import the package of its messages or not"
	case tree.unlisted:
		return p.why + ", and the files of the tree cannot be listed"
	}
	var came, went, maybe []string
	for _, name := range p.moved.Came {
		importPath, ok := tree.packageOf(cfg, name)
		if !ok {
			return p.why + ", and nothing says which package " + name + " is"
		}
		if importPath != own {
			came = append(came, importPath)
		}
	}
	names, packages := tree.linesOf(cfg, at)
	for _, name := range p.moved.Went {
		if names[name] {
			// Another file of the package has the line.
			continue
		}
		importPath, ok := tree.packageOf(cfg, name)
		if !ok {
			return p.why + ", and nothing says which package " + name + " was"
		}
		if importPath != own && !packages[importPath] {
			went = append(went, importPath)
		}
	}
	if at != dir {
		// The package of the messages waits for those of all lines, so that one
		// which nothing in the tree tells the package of needs no look.
		came, maybe = nil, []string{own}
		for _, name := range tree.files[p.file].imports {
			if importPath, ok := tree.packageOf(cfg, name); ok {
				maybe = append(maybe, importPath)
			}
		}
	}
	for i, b := range made.builds {
		surely := sortedSet(slices.Concat(without(b.surely, went), came))
		made.builds[i] = madeBuild{surely: surely, maybe: without(sortedSet(slices.Concat(b.maybe, maybe)), surely)}
	}
	return ""
}

// protoTree are the proto files of a tree that code is generated from, by their
// paths. unlisted is set where the files of the tree cannot be listed.
type protoTree struct {
	files    map[string]readProto
	unlisted bool
}

// readProto is what the rules here ask of one of them: the directory and the
// import path of the package its code goes to, "" for one outside the workspace
// and for none, and the files it imports, by the names it gives them.
type readProto struct {
	dir, importPath string
	imports         []string
}

// protoTree returns the protoTree of the tree before the change where old is
// set, and of the one under test where it is not. A file that is the same in
// both is read once.
func (s *selection) protoTree(old bool) *protoTree {
	key := s.treeName(old)
	if tree, ok := s.start.protos[key]; ok {
		return tree
	}
	tree := &protoTree{files: map[string]readProto{}}
	s.start.protos[key] = tree
	var files []string
	if old {
		is := s.protoTree(false)
		tree.files, tree.unlisted = maps.Clone(is.files), is.unlisted
	} else {
		lister, ok := s.in.Source.(ListSource)
		if ok {
			files, ok = lister.List()
		}
		tree.unlisted = !ok
	}
	for _, c := range slices.Concat(s.in.Changes, s.in.Since) {
		files = append(files, c.Path)
	}
	for _, file := range files {
		if !s.in.Config.ProtoSource(file) {
			continue
		}
		delete(tree.files, file)
		src := s.reader(old)(file)
		if src == nil {
			continue
		}
		// One that does not parse says no package, and no file it imports.
		f, _ := protofile.Parse(src)
		dir, _, _ := goPackage(src, s.in.Config)
		importPath, _, _ := strings.Cut(f.GoPackage, ";")
		tree.files[file] = readProto{dir: dir, importPath: importPath, imports: f.Imports}
	}
	return tree
}

// goesTo reports whether the code of a proto file goes to dir.
func (t *protoTree) goesTo(dir string) bool {
	for _, f := range t.files {
		if f.dir == dir {
			return true
		}
	}
	return false
}

// linesOf returns what the proto files import whose code goes to dir: the files,
// by the names they give them, and the import paths of those that say one.
func (t *protoTree) linesOf(cfg *Config, dir string) (names, packages map[string]bool) {
	names, packages = map[string]bool{}, map[string]bool{}
	for _, f := range t.files {
		if f.dir != dir {
			continue
		}
		for _, name := range f.imports {
			names[name] = true
			if importPath, ok := t.packageOf(cfg, name); ok {
				packages[importPath] = true
			}
		}
	}
	return names, packages
}

// packageOf returns the import path of the package that holds the code of the
// proto file which an import line names: the one that the file's go_package says,
// or that of protobuf's Go module for one that comes with the compiler. ok is
// false where the tree does not show which file that is, or that file says none.
func (t *protoTree) packageOf(cfg *Config, name string) (importPath string, ok bool) {
	f, held := t.files[cfg.Generated.Proto.Root+"/"+name]
	if !held {
		// A file is imported by its path from one of the directories the generator
		// was given.
		var like []readProto
		for file, other := range t.files {
			if strings.HasSuffix("/"+file, "/"+name) {
				like = append(like, other)
			}
		}
		switch len(like) {
		case 0:
			importPath, ok = wellKnown[name]
			return importPath, ok
		case 1:
			f = like[0]
		}
	}
	return f.importPath, f.importPath != ""
}
