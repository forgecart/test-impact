// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGoflagNamedFindsAFlagByItsName(t *testing.T) {
	t.Parallel()
	for goflags, want := range map[string]bool{
		"":                              false,
		"-overlay=/o.json":              true,
		"--overlay=/o.json":             true,
		"-count=1 -overlay=/o.json":     true,
		"-overlays=/o.json":             false,
		"overlay":                       false,
		"-tags=overlay -modfile=x.mod":  false,
		"-trimpath -overlay=/o.json -x": true,
	} {
		if got := goflagNamed(goflags, "overlay"); got != want {
			t.Errorf("goflagNamed(%q, overlay) = %t, want %t", goflags, got, want)
		}
	}
}

// A recording builds each test binary with the test file that tells a
// child of the binary started with an environment of its own the test's
// coverage directory, through go's -overlay, for a package whose name the
// listing gave; where GOFLAGS holds an -overlay of its own, which the
// build's would override, it builds the binary as it is.
func TestRecordAddsItsCoverageTestFileUnlessGOFLAGSHoldsAnOverlay(t *testing.T) {
	t.Parallel()
	for goflags, want := range map[string]bool{"": true, "-count=1": true, "-overlay=/elsewhere.json": false} {
		t.Run(goflags, func(t *testing.T) {
			t.Parallel()
			r := newClone(t)
			r.commits = []string{firstCommit}
			r.env = map[string]string{"GOFLAGS": goflags}
			r.write("e2e/lib/lib.go", routeLibrary)
			r.write("e2e/host/host_test.go", "package host\n\nfunc TestMint(t *testing.T) {}\n")
			r.tracked = "e2e/lib/lib.go\x00e2e/host/host_test.go\x00"
			r.listed = `{"ImportPath": "` + fixturePrefix + `e2e/host", "Name": "host", "Dir": "` + filepath.Join(r.root, "e2e", "host") + `", "TestGoFiles": ["host_test.go"]}
`
			r.binary = map[string]testRun{"TestMint": {profile: fixturePrefix + "e2e/lib/lib.go:4.2,4.11 1 1\n", prints: "=== RUN   TestMint\n--- PASS: TestMint (0.00s)\nPASS\n"}}
			var stdout bytes.Buffer
			if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-out", filepath.Join(t.TempDir(), "map.json.gz")); err != nil {
				t.Fatalf("record: %v\n%s", err, stdout.String())
			}
			for _, call := range r.calls {
				if !strings.HasPrefix(call, "go test -c ") {
					continue
				}
				if got := strings.Contains(call, " -overlay="); got != want {
					t.Errorf("with GOFLAGS=%q the binary was built by %q; an -overlay of its own: %t, want %t", goflags, call, got, want)
				}
				return
			}
			t.Fatalf("no test binary was built: %q", r.calls)
		})
	}
}

// coverRecording records, one lane at a time, the one package of a clone
// at root whose tests are names, with home as the HOME of the recorder's
// environment, and returns the clone.
func coverRecording(t *testing.T, root, home string, names ...string) *clone {
	t.Helper()
	r := newClone(t)
	r.root = root
	r.commits = []string{firstCommit}
	r.env = map[string]string{"HOME": home}
	r.write("e2e/lib/lib.go", routeLibrary)
	tests := "package host\n"
	r.binary = map[string]testRun{}
	for _, name := range names {
		tests += "\nfunc " + name + "(t *testing.T) {}\n"
		r.binary[name] = testRun{profile: fixturePrefix + "e2e/lib/lib.go:4.2,4.11 1 1\n", prints: "=== RUN   " + name + "\n--- PASS: " + name + " (0.00s)\nPASS\n"}
	}
	r.write("e2e/host/host_test.go", tests)
	r.tracked = "e2e/lib/lib.go\x00e2e/host/host_test.go\x00"
	r.listed = `{"ImportPath": "` + fixturePrefix + `e2e/host", "Name": "host", "Dir": "` + filepath.Join(r.root, "e2e", "host") + `", "TestGoFiles": ["host_test.go"]}
`
	var stdout bytes.Buffer
	if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-jobs", "1", "-out", filepath.Join(t.TempDir(), "map.json.gz")); err != nil {
		t.Fatalf("record: %v\n%s", err, stdout.String())
	}
	return r
}

// overlayOf returns the -overlay flag of the build of the test binary.
func overlayOf(t *testing.T, r *clone) string {
	t.Helper()
	for _, call := range r.calls {
		if !strings.HasPrefix(call, "go test -c ") {
			continue
		}
		for field := range strings.FieldsSeq(call) {
			if overlay, ok := strings.CutPrefix(field, "-overlay="); ok {
				return overlay
			}
		}
	}
	t.Fatalf("no test binary was built with an overlay: %q", r.calls)
	return ""
}

// go's build cache keys a test binary's package by the text of its files:
// the test file a recording adds through -overlay, and the overlay, are the
// same in every recording, written in the user's cache directory, and name
// no directory of the recording.
func TestTheCoverageTestFileIsTheSameInEveryRecording(t *testing.T) {
	t.Parallel()
	root, home := t.TempDir(), t.TempDir()
	first, second := coverRecording(t, root, home, "TestMint"), coverRecording(t, root, home, "TestMint")
	overlay := overlayOf(t, first)
	if again := overlayOf(t, second); again != overlay {
		t.Errorf("the second recording's overlay is %s, the first's %s: want one", again, overlay)
	}
	if dir := filepath.Join(home, ".cache", "testimpact", coverInitDirName); filepath.Dir(overlay) != dir {
		t.Errorf("the overlay is %s, want it in %s", overlay, dir)
	}
	data, err := os.ReadFile(overlay)
	if err != nil {
		t.Fatalf("read the overlay: %v", err)
	}
	var replace struct{ Replace map[string]string }
	if err := json.Unmarshal(data, &replace); err != nil {
		t.Fatalf("read the overlay: %v", err)
	}
	source := replace.Replace[filepath.Join(first.root, "e2e", "host", coverInitFile)]
	text, err := os.ReadFile(source)
	if err != nil {
		t.Fatalf("read the test file %q of the overlay %s: %v", source, data, err)
	}
	if got, want := string(text), coverInitSource("host"); got != want {
		t.Errorf("the test file is\n%s\nwant\n%s", got, want)
	}
	if strings.Contains(string(text), os.TempDir()) || !strings.Contains(string(text), coverDirVar) {
		t.Errorf("the test file names a directory, or not %s:\n%s", coverDirVar, text)
	}
}

// Without a cache directory of the user's, the files go to the recording's
// scratch directory.
func TestCoverInitHomeIsTheUsersCacheDirectory(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"XDG_CACHE_HOME": "/c", "HOME": "/h"}, "/c/testimpact/" + coverInitDirName},
		{map[string]string{"XDG_CACHE_HOME": "c", "HOME": "/h"}, "/h/.cache/testimpact/" + coverInitDirName},
		{map[string]string{"HOME": "h"}, ""},
		{nil, ""},
	} {
		want := c.want
		if want != "" {
			want = filepath.FromSlash(want)
		}
		if got := coverInitHome(func(name string) string { return c.env[name] }); got != want {
			t.Errorf("with %v: %q, want %q", c.env, got, want)
		}
	}
}

// Each test's processes are told a coverage directory of the test's own,
// even on the lane of the test before it: what a process of a test writes
// after the test ended reaches no later test. coverDirVar names the same
// directory, for the children the test starts with an environment of their
// own.
func TestEachTestHasACoverageDirectoryOfItsOwn(t *testing.T) {
	t.Parallel()
	r := coverRecording(t, t.TempDir(), t.TempDir(), "TestMint", "TestStep")
	seen := map[string]bool{}
	for _, run := range r.runs {
		var cover, named string
		for _, pair := range run.env {
			if dir, ok := strings.CutPrefix(pair, "GOCOVERDIR="); ok {
				cover = dir
			}
			if dir, ok := strings.CutPrefix(pair, coverDirVar+"="); ok {
				named = dir
			}
		}
		if cover == "" || named != cover {
			t.Errorf("%s: GOCOVERDIR=%q, %s=%q: want one directory", run.test, cover, coverDirVar, named)
		}
		if seen[cover] {
			t.Errorf("%s: GOCOVERDIR=%q, a directory of a test before it", run.test, cover)
		}
		seen[cover] = true
	}
	if len(r.runs) != 2 {
		t.Errorf("%d test processes, want 2", len(r.runs))
	}
}
