// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// A file of generated code that is opened is seen as one of its directory: git does
// not track the file, and no plan knows it by name.
func TestWhatIsOpenedOfGeneratedCodeIsSeenAsAFileOfItsDirectory(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	tracked := []string{"libs/desk/desk.go", "libs/kept/gen/kept.go"}
	files := append(slices.Clone(tracked),
		// What a build wrote.
		"gen/desk/v1/desk.pb.go", "libs/desk/gen/api.json", "libs/desk/gen.txt", "libs/desk/out/api.json", "libs/kept/gen/more.go", "libs/kept/gen/sub/more.go", "web/gen/api.json")
	for _, file := range files {
		at := filepath.Join(root, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
			t.Fatalf("make a directory: %v", err)
		}
		if err := os.WriteFile(at, nil, 0o600); err != nil {
			t.Fatalf("write a file: %v", err)
		}
	}
	for name, c := range map[string]struct {
		generated []string
		want      []string
	}{
		"generated code stands in gen": {[]string{"gen"}, []string{"libs/desk/desk.go", "libs/kept/gen/kept.go", "gen/desk/v1/*", "libs/desk/gen/*", "libs/kept/gen/*", "libs/kept/gen/sub/*"}},
		"no directory is named":        {nil, tracked},
	} {
		watch, err := newWatcher(root, tracked, c.generated)
		if err != nil {
			t.Fatalf("%s: watch the directory: %v", name, err)
		}
		for _, file := range files {
			if _, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file))); err != nil {
				t.Fatalf("read a file: %v", err)
			}
		}
		var opened []string
		watch.drain(func(file string) { opened = append(opened, file) }, func() { t.Errorf("%s: notices were lost", name) })
		watch.close()
		if !slices.Equal(opened, c.want) {
			t.Errorf("%s: opened %q, want %q", name, opened, c.want)
		}
	}
}
