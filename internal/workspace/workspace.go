// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

// Package workspace reads the use lines of a Go workspace file (go.work):
// the module directories the selector plans and runs the tests of.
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
