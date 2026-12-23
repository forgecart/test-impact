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
// read returns a file of the tree, nil for one it does not have, and is asked
// for none outside it. Where go.work or the go.mod of a module that is built
// itself does not parse, or the tree has no such go.mod, nothing says which
// modules those are: the answer is true for every directory.
func Decides(read func(file string) []byte, modules ...string) func(dir string) bool {
	every := func(string) bool { return true }
	work, err := modfile.ParseWork("go.work", read("go.work"), nil)
	if err != nil {
		return every
	}
	decides := map[string]bool{}
	replaced := func(from string, replaces []*modfile.Replace) {
		for _, r := range replaces {
			if modfile.IsDirectoryPath(r.New.Path) {
				decides[path.Join(from, filepath.ToSlash(r.New.Path))] = true
			}
		}
	}
	replaced(".", work.Replace)
	for _, use := range work.Use {
		modules = append(modules, use.Path)
	}
	for _, module := range modules {
		dir := path.Clean(filepath.ToSlash(module))
		if !filepath.IsLocal(dir) {
			return every
		}
		file := path.Join(dir, "go.mod")
		data := read(file)
		mod, err := modfile.Parse(file, data, nil)
		if data == nil || err != nil {
			return every
		}
		decides[dir] = true
		replaced(dir, mod.Replace)
	}
	return func(dir string) bool { return decides[dir] }
}
