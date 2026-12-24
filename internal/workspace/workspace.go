// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

// Package workspace reads the use lines of a Go workspace file (go.work):
// the module directories the selector plans and runs the tests of. And it
// says which modules of a repository decide what those are built from.
package workspace

import (
	"os"
	"path"
	"path/filepath"
	"slices"

	"golang.org/x/mod/modfile"

	"github.com/forgecart/test-impact/internal/fail"
)

// Failure codes of this package.
const (
	CodeRead      fail.Code = "workspace.read"
	CodeWorkspace fail.Code = "workspace.parse"
)

// Uses returns the module directories that go.work under root lists, relative
// to root, with forward slashes and in sorted order.
func Uses(root string) ([]string, error) {
	work, err := readWork(root)
	if err != nil {
		return nil, err
	}
	uses := make([]string, 0, len(work.Use))
	for _, use := range work.Use {
		uses = append(uses, path.Clean(filepath.ToSlash(use.Path)))
	}
	slices.Sort(uses)
	return uses, nil
}

func readWork(root string) (*modfile.WorkFile, error) {
	file := filepath.Join(root, "go.work")
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fail.Wrap(err, CodeRead, "read go.work")
	}
	work, err := modfile.ParseWork(file, data, nil)
	if err != nil {
		return nil, fail.Wrap(err, CodeWorkspace, "parse go.work")
	}
	return work, nil
}

// Decides returns a function that reports whether the go.mod and go.sum in a
// directory decide what the packages of a tree are built from. Those of a
// module that is built itself do: each one that go.work uses, and those given,
// each of which is built alone where the workspace is off or there is none. And
// so do those of a module that a replace puts in the place of another by its
// directory, in go.work or in the go.mod of a module that is built itself: the
// go command reads the replaces of no other. A module that merely lies in the
// repository, such as one that pins a tool, decides nothing.
//
// read returns a file of the tree as git holds it, nil for one it does not
// have, and is asked for none outside it. Where go.work does not parse, or the
// tree has no go.mod that parses where one of those modules should lie, nothing
// says which modules those are: the answer is true for every directory. So it
// is where a replace names an absolute path, one that leaves the tree, or one
// over a symbolic link, which may lead to a module of the tree all the same.
func Decides(read func(file string) []byte, modules ...string) func(dir string) bool {
	built, known := Built(read, modules...)
	return func(dir string) bool {
		_, decides := built[dir]
		return decides || !known
	}
}

// Built returns the directories of the modules that Decides names, each with
// the paths of the modules that a replace puts it in the place of: the go
// command finds its packages below such a path, whatever its own go.mod says.
// known is false where nothing says which modules those are.
func Built(read func(file string) []byte, modules ...string) (built map[string][]string, known bool) {
	built = map[string][]string{}
	work, err := modfile.ParseWork("go.work", read("go.work"), nil)
	if err != nil {
		return built, false
	}
	known = true
	// module returns the go.mod of a module that decides, in the place of
	// others, nil where it cannot be read.
	module := func(dir string, of ...string) *modfile.File {
		if filepath.IsLocal(dir) {
			file := path.Join(dir, "go.mod")
			data := read(file)
			if mod, err := modfile.Parse(file, data, nil); data != nil && err == nil {
				built[dir] = append(built[dir], of...)
				return mod
			}
		}
		known = false
		return nil
	}
	replaced := func(from string, replaces []*modfile.Replace) {
		for _, r := range replaces {
			switch to := filepath.ToSlash(r.New.Path); {
			case path.IsAbs(to):
				known = false
			case modfile.IsDirectoryPath(to):
				module(path.Join(from, to), r.Old.Path)
			}
		}
	}
	replaced(".", work.Replace)
	for _, use := range work.Use {
		modules = append(modules, use.Path)
	}
	for _, dir := range modules {
		dir = path.Clean(filepath.ToSlash(dir))
		if mod := module(dir); mod != nil {
			replaced(dir, mod.Replace)
		}
	}
	return built, known
}
