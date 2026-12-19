// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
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
