// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"go.yaml.in/yaml/v4"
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
// repository reaches them but a go.mod or go.sum, judged on its own. Every
// file those imports are read from (generated.proto.root, the sqlc
// configs) is one every Go job reads (nx.jobInputs): a change to it keeps
// every job, so the answer is never asked of a tree where it changed. A
// generated package none of these rules produces stays unknown, and a
// module that imports it keeps its job. Without generated.proto.root no
// proto file is read, and without sqlc no sqlc file.

var (
	protoImport    = regexp.MustCompile(`(?m)^\s*import\s+(?:public\s+|weak\s+)?"([^"]+)"\s*;`)
	protoGoPackage = regexp.MustCompile(`(?m)^\s*option\s+go_package\s*=\s*"([^";]+)`)
)

// generated is what the generated packages import, by directory: inside the
// workspace, as directories.
type generated map[string][]string

// readGenerated reads what the generated packages of the tree under test
// import, from the proto files and the sqlc files. A file it cannot read
// leaves the packages it would have answered for unknown.
func readGenerated(src *trees) generated {
	gen := generated{}
	cfg := src.cfg
	if root := cfg.Generated.Proto.Root; root != "" {
		readProto(src, root, gen)
	}
	if sqlc := cfg.Generated.Sqlc; sqlc != nil && sqlc.Configs != "" {
		readSqlc(src, sqlc.Configs, gen)
	}
	return gen
}

// readProto reads what the packages of proto code import, from the proto
// files under root, into gen; and that the packages the config's
// generated.proto.importsEvery names import every one of them.
func readProto(src *trees, root string, gen generated) {
	cfg := src.cfg
	// The proto code: each file's package and the files it imports.
	packageOf := map[string]string{}
	imports := map[string][]string{}
	for _, file := range src.allFiles(root) {
		if !strings.HasPrefix(file, root+"/") || !strings.HasSuffix(file, ".proto") {
			continue
		}
		body := string(src.New(file))
		match := protoGoPackage.FindStringSubmatch(body)
		if match == nil {
			continue
		}
		dir, ok := strings.CutPrefix(match[1], cfg.ModulePrefix)
		if !ok {
			continue
		}
		name := strings.TrimPrefix(file, root+"/")
		packageOf[name] = dir
		for _, imported := range protoImport.FindAllStringSubmatch(body, -1) {
			imports[dir] = append(imports[dir], imported[1])
		}
	}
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
func readSqlc(src *trees, configs string, gen generated) {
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
					if d, inWorkspace := strings.CutPrefix(imported, src.cfg.ModulePrefix); inWorkspace && d != dir && !contains(inner, d) {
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
	if imports, ok := g[dir]; ok {
		return imports, true
	}
	// The service package of a proto package: "<package>/<name>connect".
	parent, name := path.Split(dir)
	parent = strings.TrimSuffix(parent, "/")
	if imports, ok := g[parent]; ok && strings.HasSuffix(name, "connect") {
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
