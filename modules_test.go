// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// offPrefix is the config of a workspace whose module sdk/go has an import
// path off the prefix of the others, as config.Resolve leaves it: every
// module of go.work in ModulePaths. sdk/go/plugins nests in sdk/go by its
// directory and by its path; sdk/go/examples nests in it by its directory
// alone, and has the prefix's path.
func offPrefix() *testimpact.Config {
	return &testimpact.Config{
		ModulePrefix: "example.com/repo/",
		ModulePaths: map[string]string{
			"e2e":             "example.com/repo/e2e",
			"libs/a":          "example.com/repo/libs/a",
			"sdk/go":          "example.com/sdk",
			"sdk/go/plugins":  "example.com/sdk/plugins",
			"sdk/go/examples": "example.com/repo/sdk/go/examples",
		},
	}
}

// An import path turns into the directory of its package by the innermost
// module whose path it lies under, and a directory into the import path by
// the innermost module that holds it; a config of the prefix alone turns
// both by the prefix, as before.
func TestPackageDirAndImportPathFollowTheModules(t *testing.T) {
	t.Parallel()
	prefixOnly := &testimpact.Config{ModulePrefix: "example.com/repo/"}
	for _, c := range []struct {
		name       string
		cfg        *testimpact.Config
		importPath string
		dir        string
		inside     bool
	}{
		{"the off-prefix module itself", offPrefix(), "example.com/sdk", "sdk/go", true},
		{"a package of the off-prefix module", offPrefix(), "example.com/sdk/client", "sdk/go/client", true},
		{"a module nested by directory and path", offPrefix(), "example.com/sdk/plugins/auth", "sdk/go/plugins/auth", true},
		{"a package beside the nested module", offPrefix(), "example.com/sdk/pluginsx", "sdk/go/pluginsx", true},
		{"a module of the prefix nested in its directory", offPrefix(), "example.com/repo/sdk/go/examples/hello", "sdk/go/examples/hello", true},
		{"a module of the prefix", offPrefix(), "example.com/repo/libs/a/x", "libs/a/x", true},
		{"a path that only starts with the module's text", offPrefix(), "example.com/sdkx/y", "", false},
		{"a package outside the workspace", offPrefix(), "golang.org/x/mod/modfile", "", false},
		{"the prefix alone", prefixOnly, "example.com/repo/libs/a/x", "libs/a/x", true},
		{"the prefix alone, a package outside", prefixOnly, "example.com/sdk/client", "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir, inside := c.cfg.PackageDir(c.importPath)
			if dir != c.dir || inside != c.inside {
				t.Errorf("PackageDir(%q) = %q, %v; want %q, %v", c.importPath, dir, inside, c.dir, c.inside)
			}
			if !c.inside {
				return
			}
			if back := c.cfg.ImportPath(c.dir); back != c.importPath {
				t.Errorf("ImportPath(%q) = %q, want %q", c.dir, back, c.importPath)
			}
		})
	}
	// A file is named by its package's import path and its name.
	if file, ok := offPrefix().PackageDir("example.com/sdk/client/client.go"); !ok || file != "sdk/go/client/client.go" {
		t.Errorf("PackageDir of a file = %q, %v; want sdk/go/client/client.go, true", file, ok)
	}
	// A directory beside the off-prefix module's is the prefix's.
	if got := offPrefix().ImportPath("sdk/gox"); got != "example.com/repo/sdk/gox" {
		t.Errorf("ImportPath(sdk/gox) = %q, want example.com/repo/sdk/gox", got)
	}
}

// Coverage is taken of the prefix's packages and of each module whose path
// lies outside the prefix.
func TestCoverPackagesTakeEveryModule(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		cfg  *testimpact.Config
		want string
	}{
		{"the prefix alone", &testimpact.Config{ModulePrefix: "example.com/repo/"}, "example.com/repo/..."},
		{"a module off the prefix", offPrefix(), "example.com/repo/...,example.com/sdk/...,example.com/sdk/plugins/..."},
	} {
		if got := c.cfg.CoverPackages(); got != c.want {
			t.Errorf("%s: CoverPackages = %q, want %q", c.name, got, c.want)
		}
	}
}

// The blocks of a coverage profile and the failures of a log are the
// workspace's by the config's modules.
func TestProfilesAndLogsReadTheOffPrefixModule(t *testing.T) {
	t.Parallel()
	const profile = "mode: set\n" +
		"example.com/sdk/client/client.go:3.20,3.36 1 1\n" +
		"example.com/repo/libs/a/a.go:3.17,3.28 1 0\n" +
		"example.com/other/o.go:1.1,2.2 1 1\n"
	var files []string
	if err := testimpact.ReadProfile(strings.NewReader(profile), offPrefix(), func(b testimpact.Block) { files = append(files, b.File) }); err != nil {
		t.Fatalf("ReadProfile: %v", err)
	}
	if want := []string{"sdk/go/client/client.go", "libs/a/a.go"}; !slices.Equal(files, want) {
		t.Errorf("the blocks' files = %q, want %q", files, want)
	}
	const log = "--- FAIL: TestDial (0.00s)\nFAIL\nFAIL\texample.com/sdk/client\t0.010s\nok  \texample.com/repo/libs/a\t0.010s\n"
	if got, want := offPrefix().Failures([]byte(log)), []testimpact.Failure{{Package: "sdk/go/client", Name: "TestDial"}}; !slices.Equal(got, want) {
		t.Errorf("Failures = %+v, want %+v", got, want)
	}
}
