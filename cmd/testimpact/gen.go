// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/protofile"
)

// The generated packages are not in the tree when the matrix is made (code
// generation runs in each job), so go list cannot say what they import.
// Their imports are read from what they are generated from instead, which
// costs no code generation in the job Plan:
//
//   - a package of proto code (protoc-gen-go: the go_package of proto
//     files) imports the packages of the proto files those files import;
//   - its service package, "<package>/<name>connect" (protoc-gen-connect-go),
//     imports the package and what the package imports: its calls name the
//     messages of either;
//   - a package of typed queries, the "out" of a sqlc file of the config's
//     generated.sqlc.configs, imports the packages its overrides name
//     (go_type);
//   - a package the config names under generated.proto.importsEvery (a
//     contract compiled from every proto file, say) imports every package
//     of proto code.
//
// The imports outside the workspace do not matter here: no change of the
// repository reaches them but a go.mod or go.sum, judged on its own. The
// sqlc configs are files every Go job reads (nx.jobInputs): a change to one
// keeps every job, so the answer is never asked of a tree where one changed.
// A changed proto file is judged by the packages generated from it
// (reach.protoReach), and for that every proto file is read whole or not at
// all (internal/protofile): one that cannot be read, or that says something
// these rules do not know, is a problem of the answer (generated.problem),
// and a changed proto file then keeps every job. A generated package none
// of these rules produces stays unknown, and a module that imports it keeps
// its job. Without generated.proto.root no proto file is read, and without
// sqlc no sqlc file.

// generated is what the generated packages are made of.
type generated struct {
	// imports are the packages of the workspace each generated package
	// imports, by directory.
	imports map[string][]string
	// protoPackage is the package of the workspace each proto file's code
	// goes to, by the file; it holds no file whose code goes elsewhere.
	protoPackage map[string]string
	// problem says why it is not known which generated code hangs on which
	// proto file; "" where it is.
	problem string
}

// readGenerated reads what the generated packages of the tree under test
// import, from the proto files and the sqlc files. A file it cannot read
// leaves the packages it would have answered for unknown.
func readGenerated(src *trees) generated {
	gen := generated{imports: map[string][]string{}, protoPackage: map[string]string{}}
	cfg := src.cfg
	if root := cfg.Generated.Proto.Root; root != "" {
		gen.readProto(src, root)
	}
	if sqlc := cfg.Generated.Sqlc; sqlc != nil && sqlc.Configs != "" {
		readSqlc(src, sqlc.Configs, gen.imports)
	}
	return gen
}

// protoCode reads the package of the workspace the code of a proto file goes
// to, and the files it imports; why says what it could not tell of them. dir
// is "" for a file whose code goes outside the workspace.
func protoCode(cfg *testimpact.Config, body []byte) (dir string, imports []string, why string) {
	file, ok := protofile.Parse(body)
	if !ok {
		return "", nil, "does not parse"
	}
	importPath, _, _ := strings.Cut(file.GoPackage, ";")
	if importPath == "" {
		return "", nil, "names no go_package"
	}
	dir, ok = cfg.PackageDir(importPath)
	if !ok {
		dir = ""
	}
	return dir, file.Imports, ""
}

// readProto reads what the packages of proto code import, from the proto
// files under root, into gen; and that the packages the config's
// generated.proto.importsEvery names import every one of them.
func (g *generated) readProto(src *trees, root string) {
	cfg := src.cfg
	problem := func(file, what string) {
		if g.problem == "" {
			g.problem = file + " " + what
		}
	}
	// Proto files import each other by their paths under the root. byBase are
	// all of them by their last element, fixtures too.
	files := src.allFiles(root)
	byBase := map[string][]string{}
	for _, file := range files {
		byBase[path.Base(file)] = append(byBase[path.Base(file)], file)
	}
	// The proto code: each file's package and the files it imports.
	packageOf := map[string]string{}
	imports := map[string][]string{}
	for _, file := range files {
		if !cfg.ProtoSource(file) {
			continue
		}
		dir, imported, why := protoCode(cfg, src.New(file))
		if why != "" {
			problem(file, why)
			continue
		}
		for _, name := range imported {
			same := byBase[path.Base(name)]
			if at := root + "/" + name; slices.Contains(same, at) && cfg.ProtoSource(at) {
				continue
			}
			// A file outside the root (google/protobuf/...) is code outside
			// the workspace. One that seems to lie under it, in a directory
			// the name does not say or as a fixture, is a file whose package
			// would be missed.
			for _, other := range same {
				if strings.HasSuffix(other, "/"+name) {
					problem(file, "imports "+name+", which "+other+" may be")
				}
			}
		}
		if dir == "" {
			continue
		}
		g.protoPackage[file] = dir
		packageOf[strings.TrimPrefix(file, root+"/")] = dir
		imports[dir] = append(imports[dir], imported...)
	}
	gen := g.imports
	every := []string{}
	for _, dir := range packageOf {
		if !contains(every, dir) {
			every = append(every, dir)
		}
	}
	for _, dir := range packageOf {
		inner := []string{}
		for _, name := range imports[dir] {
			// A proto file outside the root (google/protobuf/...) is code
			// outside the workspace.
			if other, ok := packageOf[name]; ok && other != dir && !contains(inner, other) {
				inner = append(inner, other)
			}
		}
		sort.Strings(inner)
		gen[dir] = inner
	}
	sort.Strings(every)
	for _, dir := range cfg.Generated.Proto.ImportsEvery {
		gen[dir] = every
	}
}

// readSqlc reads what the packages of typed queries import, from the sqlc
// files of the directory configs, into gen.
func readSqlc(src *trees, configs string, gen map[string][]string) {
	// The typed queries: each sqlc file's out directories and the
	// workspace's packages its overrides name.
	for _, file := range src.allFiles(configs) {
		if path.Dir(file) != configs || !strings.HasSuffix(file, ".yaml") {
			continue
		}
		var config struct {
			SQL []struct {
				Gen struct {
					Go struct {
						Out       string `yaml:"out"`
						Overrides []struct {
							GoType any `yaml:"go_type"`
						} `yaml:"overrides"`
					} `yaml:"go"`
				} `yaml:"gen"`
			} `yaml:"sql"`
		}
		if err := yaml.Unmarshal(src.New(file), &config); err != nil {
			continue
		}
		for _, entry := range config.SQL {
			if entry.Gen.Go.Out == "" {
				continue
			}
			dir := path.Clean(path.Join(path.Dir(file), entry.Gen.Go.Out))
			inner := []string{}
			for _, override := range entry.Gen.Go.Overrides {
				if imported, ok := goTypeImport(override.GoType); ok {
					if d, inWorkspace := src.cfg.PackageDir(imported); inWorkspace && d != dir && !contains(inner, d) {
						inner = append(inner, d)
					}
				}
			}
			sort.Strings(inner)
			gen[dir] = inner
		}
	}
}

// goTypeImport returns the import path of an override's go_type: the
// "import" of its long form, or the path before the type's name of its
// short form ("<import path>.<Type>").
func goTypeImport(goType any) (string, bool) {
	switch value := goType.(type) {
	case string:
		at := strings.LastIndex(value, ".")
		if at <= strings.LastIndex(value, "/") {
			return "", false
		}
		return value[:at], true
	case map[string]any:
		imported, ok := value["import"].(string)
		return imported, ok && imported != ""
	}
	return "", false
}

// importsOf returns what the generated package in dir imports, and false
// for a package no rule answers for.
func (g generated) importsOf(dir string) ([]string, bool) {
	if imports, ok := g.imports[dir]; ok {
		return imports, true
	}
	// The service package of a proto package: "<package>/<name>connect".
	parent, name := path.Split(dir)
	parent = strings.TrimSuffix(parent, "/")
	if imports, ok := g.imports[parent]; ok && strings.HasSuffix(name, "connect") {
		return append([]string{parent}, imports...), true
	}
	return nil, false
}

// List lists every file of the tree under test (testimpact.ListSource),
// once: the commit's with -head, otherwise the working tree's files that
// git tracks or does not ignore.
func (t *trees) List() ([]string, bool) {
	if t.every != nil {
		return t.every, true
	}
	listings := [][]string{{"ls-files", "-z"}, {"ls-files", "--others", "--exclude-standard", "-z"}}
	if t.head != "" {
		listings = [][]string{{"ls-tree", "-r", "--name-only", "-z", t.head}}
	}
	files := []string{}
	for _, args := range listings {
		out, err := t.git.output(args...)
		if err != nil {
			return nil, false
		}
		files = append(files, splitZero(out)...)
	}
	t.every = files
	return files, true
}

// allFiles lists every file in or under dir of the tree under test.
func (t *trees) allFiles(dir string) []string {
	if t.head != "" {
		out, err := t.git.output("ls-tree", "-r", "--name-only", "-z", t.head, dir+"/")
		if err != nil {
			return nil
		}
		return splitZero(out)
	}
	var files []string
	_ = filepath.WalkDir(filepath.Join(t.root, filepath.FromSlash(dir)), func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			rel, _ := filepath.Rel(t.root, file)
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	return files
}
