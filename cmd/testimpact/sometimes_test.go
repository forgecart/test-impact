// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// merge -forget-sometimes drops the marks of the listed functions from the
// map it writes, here one carried by a plan of no test, and keeps every
// other mark.
func TestMergeForgetsTheListedMarksOfSometimes(t *testing.T) {
	t.Parallel()
	r, before := twoTests(t)
	before.Sometimes = []int{slices.Index(before.Funcs, "libs/p/p.go#F"), slices.Index(before.Funcs, "libs/p/p.go#G")}
	previous := r.writeMap("before", before)
	r.changed = ""
	r.commits = append([]string{secondCommit}, r.commits...)
	r.history = []string{firstCommit, secondCommit}
	_, plan := r.plan("-module", "e2e", "-map", previous, "-shards", "12")
	dir := t.TempDir()
	list := filepath.Join(dir, "forget.txt")
	if err := os.WriteFile(list, []byte("libs/p/p.go#F\n\nlibs/p/p.go#Absent\n"), 0o600); err != nil {
		t.Fatalf("write the list: %v", err)
	}
	out := filepath.Join(dir, "map.json.gz")
	var stdout bytes.Buffer
	if err := r.do(&stdout, "merge", "-root", r.root, "-previous", previous, "-plan", plan, "-forget-sometimes", list, "-out", out); err != nil {
		t.Fatalf("merge: %v", err)
	}
	if want := "testimpact: e2e: 1 of 2 listed functions no longer marked as executed only sometimes\n"; !strings.Contains(stdout.String(), want) {
		t.Errorf("printed %q, want the line %q", stdout.String(), want)
	}
	m, problem := readMap(out)
	if m == nil {
		t.Fatalf("the map: %s", problem)
	}
	var marked []string
	for _, at := range m.Sometimes {
		marked = append(marked, m.Funcs[at])
	}
	if want := []string{"libs/p/p.go#G"}; !slices.Equal(marked, want) {
		t.Errorf("marked %q, want %q", marked, want)
	}

	// A line that names no function is refused, and no map is written.
	if err := os.WriteFile(list, []byte("libs/p/p.go F\n"), 0o600); err != nil {
		t.Fatalf("write the list: %v", err)
	}
	refused := filepath.Join(dir, "refused.json.gz")
	if err := r.do(io.Discard, "merge", "-root", r.root, "-previous", previous, "-plan", plan, "-forget-sometimes", list, "-out", refused); !fail.Has(err, entry.CodeUsage) {
		t.Errorf("merge with a line that is no function: %v, want %s", err, entry.CodeUsage)
	}
	if _, err := os.Stat(refused); err == nil {
		t.Errorf("a map was written after the refusal")
	}
}

// A recording says at which coverage version it recorded its tests, which
// Carry holds against the map before's.
func TestARecordingSaysItsCoverVersion(t *testing.T) {
	t.Parallel()
	r := newClone(t)
	r.commits = []string{firstCommit}
	r.write("e2e/lib/lib.go", routeLibrary)
	r.write("e2e/host/host_test.go", "package host\n\nfunc TestMint(t *testing.T) {}\n")
	r.tracked = "e2e/lib/lib.go\x00e2e/host/host_test.go\x00"
	r.listed = `{"ImportPath": "` + fixturePrefix + `e2e/host", "Name": "host", "Dir": "` + filepath.Join(r.root, "e2e", "host") + `", "TestGoFiles": ["host_test.go"]}
`
	r.binary = map[string]testRun{"TestMint": {profile: fixturePrefix + "e2e/lib/lib.go:4.2,4.11 1 1\n", prints: "=== RUN   TestMint\n--- PASS: TestMint (0.00s)\nPASS\n"}}
	out := filepath.Join(t.TempDir(), "shard.json.gz")
	var stdout bytes.Buffer
	if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-out", out); err != nil {
		t.Fatalf("record: %v\n%s", err, stdout.String())
	}
	if m, problem := readMap(out); m == nil || m.CoverVersion != testimpact.CoverVersion {
		t.Errorf("the shard: %+v, %q, want the coverage version %d", m, problem, testimpact.CoverVersion)
	}
}

// A recording says which packages of the workspace a package from outside
// imports, of those that a test binary links: one that a program alone links
// says nothing to a test.
func TestARecordingSaysWhichPackagesCodeFromOutsideImports(t *testing.T) {
	t.Parallel()
	r := newClone(t)
	r.commits = []string{firstCommit}
	r.write("e2e/lib/lib.go", routeLibrary)
	r.write("e2e/host/host_test.go", "package host\n\nfunc TestMint(t *testing.T) {}\n")
	r.tracked = "e2e/lib/lib.go\x00e2e/host/host_test.go\x00"
	host := `{"ImportPath": "` + fixturePrefix + `e2e/host", "Name": "host", "Dir": "` + filepath.Join(r.root, "e2e", "host") + `", "Imports": ["` + fixturePrefix + `libs/own"], "TestGoFiles": ["host_test.go"]}
{"ImportPath": "example.org/none", "Name": "none", "Dir": "/mod/none", "Imports": ["fmt"]}
`
	plugs := `{"ImportPath": "example.org/plug [` + fixturePrefix + `e2e/host.test]", "Name": "plug", "Dir": "/mod/plug", "Imports": ["fmt", "` + fixturePrefix + `libs/show", "` + fixturePrefix + `libs/box [` + fixturePrefix + `e2e/host.test]"]}
{"ImportPath": "example.org/more", "Name": "more", "Dir": "/mod/more", "Imports": ["` + fixturePrefix + `libs/box"]}
{"ImportPath": "example.org/far", "Name": "far", "Dir": "/mod/far", "Imports": ["` + fixturePrefix + `libs/far"]}
{"ImportPath": "` + fixturePrefix + `e2e/host.test", "Name": "main", "Dir": "/tmp", "Deps": ["example.org/more", "example.org/plug [` + fixturePrefix + `e2e/host.test]", "fmt", "` + fixturePrefix + `libs/box"]}
`
	r.binary = map[string]testRun{"TestMint": {profile: fixturePrefix + "e2e/lib/lib.go:4.2,4.11 1 1\n", prints: "=== RUN   TestMint\n--- PASS: TestMint (0.00s)\nPASS\n"}}
	for name, c := range map[string]struct {
		listed string
		want   []string
	}{
		"nobody": {host, []string{}},
		"two":    {host + plugs, []string{"libs/box", "libs/show"}},
	} {
		r.listed = c.listed
		out := filepath.Join(t.TempDir(), "shard.json.gz")
		var stdout bytes.Buffer
		if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-out", out); err != nil {
			t.Fatalf("%s: record: %v\n%s", name, err, stdout.String())
		}
		if m, problem := readMap(out); m == nil || m.Outside == nil || !slices.Equal(m.Outside, c.want) {
			t.Errorf("%s: the shard: %+v, %q, want one that names %q", name, m, problem, c.want)
		}
	}
}
