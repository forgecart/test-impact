// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/forgecart/test-impact"
)

// outsidePackage is a package outside the workspace as "go list -json" prints
// it for one build of the tests.
type outsidePackage struct {
	ImportPath string
	Dir        string
	// The files the package is built from, by what the go command does with
	// them.
	GoFiles, CgoFiles, CFiles, CXXFiles, MFiles, HFiles, FFiles, SFiles, SwigFiles, SwigCXXFiles, SysoFiles []string
	// Deps are all packages it imports, directly or through others.
	Deps []string
	// Incomplete is set where the package or one of Deps cannot be told.
	Incomplete bool
}

// outsideLinks is an answer of Outside.
type outsideLinks struct {
	linked []string
	ok     bool
}

// Outside is testimpact.OutsideSource. The go command answers, from the tree's
// module files alone (goInModules) and without the network (offline): the
// toolchain holds the source of the standard library, and the module cache that
// of another module, or it is not at hand. A package of the workspace is not,
// for its source is not among the module files. Nor is any where the workspace
// holds copies of the other modules (go work vendor), which may differ.
//
// Each build the tests may be run in is asked for: that of every pass
// (Config.Variants), with the race detector and without it, and both with cgo
// and without it where the config does not say (testimpact.ConstraintsGate).
//
// A plan asks for the same package many times over: the answer for one is kept
// until more are listed. The caller leaves the list as it is.
func (t *trees) Outside(importPaths ...string) ([]string, bool) {
	if len(importPaths) != 1 {
		return t.linkOutside(importPaths)
	}
	of, kept := t.links[importPaths[0]]
	if !kept {
		of.linked, of.ok = t.linkOutside(importPaths)
		if t.links == nil {
			t.links = map[string]outsideLinks{}
		}
		t.links[importPaths[0]] = of
	}
	return of.linked, of.ok
}

// linkOutside is Outside, worked out from what is listed. Every build is listed
// before the answer says that a package is not at hand in one: a plan asks for all
// that a binary links in one call (testimpact.OutsideSource), and then for each
// package by itself, which would take the go command for every package of a build
// that was not listed.
func (t *trees) linkOutside(importPaths []string) ([]string, bool) {
	cgo := []string{"0", "1"}
	if t.cfg.Build.Constraints == testimpact.ConstraintsGate {
		cgo = cgo[:1]
		if t.cfg.Build.Cgo {
			cgo = []string{"1"}
		}
	}
	at := 0
	for _, variant := range append([]testimpact.Variant{{}}, t.cfg.Variants...) {
		for _, race := range [][]string{nil, {"race"}} {
			for _, on := range cgo {
				if at == len(t.outside) {
					t.outside = append(t.outside, map[string]*outsidePackage{})
				}
				t.listOutside(t.outside[at], on, slices.Concat(t.cfg.Build.Tags, variant.Tags, race), importPaths)
				at++
			}
		}
	}
	linked := map[string]bool{}
	for _, listed := range t.outside {
		for _, importPath := range importPaths {
			if listed[importPath].Incomplete {
				return nil, false
			}
			linked[importPath] = true
			for _, imported := range listed[importPath].Deps {
				linked[imported] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(linked)), true
}

// listOutside adds the packages of the import paths, and all they import, to
// what is listed for one build, with cgo or without it and with these tags.
// One that the go command says nothing of is there as one that cannot be told.
func (t *trees) listOutside(listed map[string]*outsidePackage, cgo string, tags, importPaths []string) {
	missing := slices.DeleteFunc(slices.Clone(importPaths), func(importPath string) bool { return listed[importPath] != nil })
	if len(missing) == 0 {
		return
	}
	clear(t.links)
	defer func() {
		for _, importPath := range missing {
			if listed[importPath] == nil {
				listed[importPath] = &outsidePackage{Incomplete: true}
			}
		}
	}()
	files, err := moduleFilesOf(t.git, t, false)
	if err != nil || t.New("vendor/modules.txt") != nil {
		return
	}
	out, err := goInModules(t.git.ctx, t.git.programs, files, append(slices.Clone(offline), "CGO_ENABLED="+cgo), append([]string{
		"list", "-e", "-deps", "-tags=" + strings.Join(tags, ","),
		"-json=ImportPath,Dir,GoFiles,CgoFiles,CFiles,CXXFiles,MFiles,HFiles,FFiles,SFiles,SwigFiles,SwigCXXFiles,SysoFiles,Deps,Incomplete", "--",
	}, missing...)...)
	if err != nil {
		return
	}
	for decoder := json.NewDecoder(bytes.NewReader(out)); decoder.More(); {
		var p outsidePackage
		if err := decoder.Decode(&p); err != nil {
			return
		}
		listed[p.ImportPath] = &p
	}
}

// outsideFiles lists the files that a package outside the workspace is built
// from, in any build of the tests, under its directory, "/" and its import
// path.
func (t *trees) outsideFiles(dir string) []string {
	names := map[string]bool{}
	for _, listed := range t.outside {
		if p := listed[dir[1:]]; p != nil {
			for _, name := range slices.Concat(p.GoFiles, p.CgoFiles, p.CFiles, p.CXXFiles, p.MFiles, p.HFiles, p.FFiles, p.SFiles, p.SwigFiles, p.SwigCXXFiles, p.SysoFiles) {
				names[dir+"/"+name] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(names))
}

// outsideFile reads a file of a package outside the workspace (outsideFiles).
func (t *trees) outsideFile(file string) []byte {
	for _, listed := range t.outside {
		if p := listed[path.Dir(file)[1:]]; p != nil && p.Dir != "" {
			data, err := os.ReadFile(filepath.Join(p.Dir, path.Base(file)))
			if err != nil {
				return nil
			}
			return data
		}
	}
	return nil
}
