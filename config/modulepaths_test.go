// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package config_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/config"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// offPrefixTree is a workspace of three modules, of which sdk/go has an
// import path off the prefix of the others, and a module nested in sdk/go
// that go.work does not use.
var offPrefixTree = map[string]string{
	"go.work":         "go 1.27\n\nuse (\n\t./svc/a\n\t./sdk/go\n\t./web/e2e\n)\n",
	"svc/a/go.mod":    "module example.com/shop/svc/a\n\ngo 1.27\n",
	"sdk/go/go.mod":   "module example.com/sdk\n\ngo 1.27\n",
	"web/e2e/go.mod":  "module example.com/shop/web/e2e\n\ngo 1.27\n",
	"sdk/go/x/go.mod": "module example.com/sdk/x\n\ngo 1.27\n",
}

// read returns the files of a tree as Resolve reads them, nil for one it
// does not have.
func read(files map[string]string) func(string) []byte {
	return func(file string) []byte {
		body, ok := files[file]
		if !ok {
			return nil
		}
		return []byte(body)
	}
}

// module.paths is read into the config by directory; a key that is no
// directory or a value that is no import path is refused, naming the key.
func TestModulePathsAreReadByDirectory(t *testing.T) {
	t.Parallel()
	cfg, err := config.Parse([]byte("version: 1\nmodule:\n  paths:\n    sdk/go: example.com/sdk\n    libs/x: example.com/x/v2\n"), "x.yaml")
	if want := map[string]string{"sdk/go": "example.com/sdk", "libs/x": "example.com/x/v2"}; err != nil || !maps.Equal(cfg.ModulePaths, want) || cfg.ModulePrefix != "" {
		t.Errorf("parsed %q (prefix %q), %v; want %q and no prefix", cfg.ModulePaths, cfg.ModulePrefix, err, want)
	}
	if cfg, err := config.Parse([]byte("version: 1\nmodule: {prefix: example.com/shop/}\n"), "x.yaml"); err != nil || cfg.ModulePaths != nil {
		t.Errorf("a config without module.paths has %q, %v; want none", cfg.ModulePaths, err)
	}
	for _, c := range []struct{ name, file, says string }{
		{"a directory with a closing slash", "version: 1\nmodule: {paths: {sdk/go/: example.com/sdk}}\n", "module.paths.sdk/go/ is \"sdk/go/\""},
		{"an absolute directory", "version: 1\nmodule: {paths: {/sdk: example.com/sdk}}\n", "module.paths./sdk"},
		{"a directory with ..", "version: 1\nmodule: {paths: {sdk/../go: example.com/sdk}}\n", "module.paths.sdk/../go"},
		{"an empty path", "version: 1\nmodule: {paths: {sdk/go: \"\"}}\n", "module.paths.sdk/go is not the module's import path"},
		{"a path with a closing slash", "version: 1\nmodule: {paths: {sdk/go: example.com/sdk/}}\n", "trailing slash"},
		{"a path with a space", "version: 1\nmodule: {paths: {sdk/go: example.com/s dk}}\n", "module.paths.sdk/go is not the module's import path"},
		{"a number for a path", "version: 1\nmodule: {paths: {sdk/go: 1}}\n", "a text is wanted here, not !!int"},
		{"a list for the paths", "version: 1\nmodule: {paths: [sdk/go]}\n", "module.paths"},
		{"a directory twice", "version: 1\nmodule:\n  paths:\n    sdk/go: example.com/sdk\n    sdk/go: example.com/sdk\n", "line 5"},
	} {
		_, err := config.Parse([]byte(c.file), "x.yaml")
		if !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want %s saying %q", c.name, err, entry.CodeUsage, c.says)
		}
	}
}

// Resolve holds each module module.paths names to its go.mod and the other
// modules to the prefix, derived from them or given; it then holds every
// module of go.work by directory.
func TestResolveHoldsModulePathsToTheWorkspace(t *testing.T) {
	t.Parallel()
	every := map[string]string{"svc/a": "example.com/shop/svc/a", "sdk/go": "example.com/sdk", "web/e2e": "example.com/shop/web/e2e"}
	for _, c := range []struct {
		name   string
		prefix string
		paths  map[string]string
	}{
		{"the prefix derived from the other modules", "", map[string]string{"sdk/go": "example.com/sdk"}},
		{"the prefix given", "example.com/shop/", map[string]string{"sdk/go": "example.com/sdk"}},
		{"a module of the prefix named too", "", map[string]string{"sdk/go": "example.com/sdk", "svc/a": "example.com/shop/svc/a"}},
		{"every module named, the prefix given", "example.com/shop/", maps.Clone(every)},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cfg := testimpact.Config{ModulePrefix: c.prefix, ModulePaths: c.paths}
			given := maps.Clone(c.paths)
			if err := config.Resolve(&cfg, read(offPrefixTree)); err != nil {
				t.Fatalf("Resolve: %v", err)
			}
			if cfg.ModulePrefix != "example.com/shop/" || !maps.Equal(cfg.ModulePaths, every) {
				t.Errorf("resolved the prefix %q and the paths %q; want example.com/shop/ and %q", cfg.ModulePrefix, cfg.ModulePaths, every)
			}
			if !maps.Equal(c.paths, given) {
				t.Errorf("Resolve changed the map the config held: %q, was %q", c.paths, given)
			}
			// Resolved again, it stays as it is.
			again := cfg
			if err := config.Resolve(&again, read(offPrefixTree)); err != nil || again.ModulePrefix != cfg.ModulePrefix || !maps.Equal(again.ModulePaths, every) {
				t.Errorf("resolved again: %q, %q, %v; want it unchanged", again.ModulePrefix, again.ModulePaths, err)
			}
		})
	}
	// A config without module.paths resolves as before: the prefix alone.
	plain := testimpact.Config{}
	without := maps.Clone(offPrefixTree)
	without["go.work"] = "go 1.27\n\nuse (\n\t./svc/a\n\t./web/e2e\n)\n"
	if err := config.Resolve(&plain, read(without)); err != nil || plain.ModulePrefix != "example.com/shop/" || plain.ModulePaths != nil {
		t.Errorf("a config without module.paths resolved to %q, %q, %v; want example.com/shop/ and no paths", plain.ModulePrefix, plain.ModulePaths, err)
	}

	for _, c := range []struct {
		name   string
		prefix string
		paths  map[string]string
		says   string
	}{
		{"the off-prefix module not named, the prefix derived", "", nil, "no module prefix fits every module: example.com/shop/svc/a at svc/a takes \"example.com/shop/\", example.com/sdk at sdk/go does not; set module.prefix in the config, or give sdk/go its path under module.paths"},
		{"the off-prefix module not named, the prefix given", "example.com/shop/", nil, "the module at sdk/go is example.com/sdk, not example.com/shop/sdk/go"},
		{"a directory that is no module", "", map[string]string{"sdk": "example.com/sdk"}, "module.paths names sdk, which is no module of go.work: it uses svc/a, sdk/go, web/e2e"},
		{"a module nested in a module but not in go.work", "", map[string]string{"sdk/go": "example.com/sdk", "sdk/go/x": "example.com/sdk/x"}, "module.paths names sdk/go/x, which is no module of go.work"},
		{"a path that is not the go.mod's", "", map[string]string{"sdk/go": "example.com/sdk/v2"}, "module.paths gives the module at sdk/go the path example.com/sdk/v2, and its go.mod names example.com/sdk"},
		{"the path of the prefix for the off-prefix module", "", map[string]string{"sdk/go": "example.com/shop/sdk/go"}, "and its go.mod names example.com/sdk"},
		{"every module named, no prefix", "", map[string]string{"svc/a": "example.com/shop/svc/a", "sdk/go": "example.com/sdk", "web/e2e": "example.com/shop/web/e2e"}, "names every module of go.work, so no module prefix can be derived; set module.prefix"},
		{"a module the given prefix does not fit beside them", "example.com/other/", map[string]string{"sdk/go": "example.com/sdk"}, "the config's module.prefix is \"example.com/other/\""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cfg := testimpact.Config{ModulePrefix: c.prefix, ModulePaths: c.paths}
			err := config.Resolve(&cfg, read(offPrefixTree))
			if !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), c.says) {
				t.Errorf("%v, want %s saying %q", err, entry.CodeUsage, c.says)
			}
		})
	}
}
