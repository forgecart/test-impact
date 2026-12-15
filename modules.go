// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"maps"
	"slices"
	"strings"
)

// PackageDir returns the directory under the root of the workspace's
// package at importPath, or the path under the root of the file at
// "<import path>/<file>", and false for a path of no package of the
// workspace. A path under the path of a module of ModulePaths is that
// module's, the innermost one's where modules nest; any other is the rest
// of the path after ModulePrefix.
func (c *Config) PackageDir(importPath string) (string, bool) {
	dir, module := "", ""
	for d, p := range c.ModulePaths {
		if len(p) > len(module) && under(importPath, p) {
			dir, module = d, p
		}
	}
	if module != "" {
		return dir + importPath[len(module):], true
	}
	if rest, ok := strings.CutPrefix(importPath, c.ModulePrefix); ok {
		return rest, true
	}
	return "", false
}

// ImportPath returns the import path of the workspace's package in dir, a
// directory under the root: the path of the module of ModulePaths whose
// directory holds dir, the innermost one where modules nest, and the rest
// of dir; else ModulePrefix and dir.
func (c *Config) ImportPath(dir string) string {
	module, path := "", ""
	for d, p := range c.ModulePaths {
		if len(d) > len(module) && under(dir, d) {
			module, path = d, p
		}
	}
	if module != "" {
		return path + dir[len(module):]
	}
	return c.ModulePrefix + dir
}

// CoverPackages returns the patterns of go test's -coverpkg that take every
// package of the workspace, separated by commas: those under ModulePrefix,
// and those of each module of ModulePaths whose path is not under it.
func (c *Config) CoverPackages() string {
	patterns := []string{c.ModulePrefix + "..."}
	for _, dir := range slices.Sorted(maps.Keys(c.ModulePaths)) {
		if p := c.ModulePaths[dir]; !strings.HasPrefix(p, c.ModulePrefix) {
			patterns = append(patterns, p+"/...")
		}
	}
	return strings.Join(patterns, ",")
}

// under reports whether the slash-separated path is root or lies below it.
func under(path, root string) bool {
	return strings.HasPrefix(path, root) && (len(path) == len(root) || path[len(root)] == '/')
}
