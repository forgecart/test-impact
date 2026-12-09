// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// routeLibrary is a function with a branch and a switch, and routeBlocks its
// blocks as go test -covermode=set names them (go 1.27): the if's
// condition, its body, the statements down to the switch, and each case.
const routeLibrary = `package lib

func Route(kind string, n int) string {
	if n < 0 {
		return "refused"
	}
	out := "none"
	switch kind {
	case "mint":
		out = "mint"
	default:
		out = "step"
	}
	return out
}
`

var routeBlocks = []string{"4.2,4.11", "5.3,6.1", "7.2,8.14", "10.3,10.15", "12.3,12.15", "14.2,14.12"}

// A recording keeps, for each test, the blocks it executed of each
// function; a plan of a change judged from its base (the gate's) reads
// them, and the plan of the recording after a landing (no base) records
// every test that executed the changed function, as before.
func TestRecordKeepsEachTestsBlocksAndOnlyAPlanFromABaseReadsThem(t *testing.T) {
	t.Parallel()
	r := newClone(t)
	r.commits = []string{firstCommit, "trunk"}
	r.ancestors = []string{firstCommit + " trunk"}
	const tests = "package host\n\nfunc TestMint(t *testing.T) {}\n\nfunc TestRefused(t *testing.T) {}\n"
	r.write("e2e/lib/lib.go", routeLibrary)
	r.write("e2e/host/host_test.go", tests)
	r.tracked = "e2e/lib/lib.go\x00e2e/host/host_test.go\x00"
	prefix := fixturePrefix
	r.listed = `{"ImportPath": "` + prefix + `e2e/lib", "Dir": "` + filepath.Join(r.root, "e2e", "lib") + `"}
{"ImportPath": "` + prefix + `e2e/host [` + prefix + `e2e/host.test]", "Dir": "` + filepath.Join(r.root, "e2e", "host") + `",
 "TestImports": ["` + prefix + `e2e/lib", "testing"], "TestGoFiles": ["host_test.go"]}
{"ImportPath": "` + prefix + `e2e/host.test", "Dir": "` + filepath.Join(r.root, "e2e", "host") + `"}
`
	profile := func(run string) string {
		var text strings.Builder
		for i, block := range routeBlocks {
			text.WriteString(prefix + "e2e/lib/lib.go:" + block + " 1 " + run[i:i+1] + "\n")
		}
		return text.String()
	}
	r.binary = map[string]testRun{
		// Route("mint", 0) and Route("x", -1).
		"TestMint":    {profile: profile("101101"), prints: "=== RUN   TestMint\n--- PASS: TestMint (0.00s)\nPASS\n"},
		"TestRefused": {profile: profile("110000"), prints: "=== RUN   TestRefused\n--- PASS: TestRefused (0.00s)\nPASS\n"},
	}
	out := filepath.Join(t.TempDir(), "map.json.gz")
	var stdout bytes.Buffer
	if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-out", out); err != nil {
		t.Fatalf("record: %v\n%s", err, stdout.String())
	}
	m, problem := readMap(out)
	if m == nil {
		t.Fatalf("the map: %s", problem)
	}
	route := slices.Index(m.Funcs, "e2e/lib/lib.go#Route")
	if m.Format != testimpact.Format || route < 0 || len(m.Blocks) != len(m.Funcs) || m.Blocks[route] == nil {
		t.Fatalf("the map has format %d and the blocks of %d functions, want format %d with the blocks of Route", m.Format, len(m.Blocks), testimpact.Format)
	}
	// Six blocks, and two tests that executed different ones of them.
	if got, want := len(m.Blocks[route].At), 12; got != want {
		t.Errorf("Route has %d numbers of blocks, want %d", got, want)
	}
	if got, want := m.Blocks[route].Seen, []string{"2d", "03"}; !slices.Equal(got, want) {
		t.Errorf("the sets of Route = %q, want %q", got, want)
	}

	// The case "mint" changes, which TestRefused never reached.
	r.blobs[firstCommit+":e2e/lib/lib.go"] = routeLibrary
	r.blobs[firstCommit+":e2e/host/host_test.go"] = tests
	r.write("e2e/lib/lib.go", strings.Replace(routeLibrary, `out = "mint"`, `out = "minted"`, 1))
	r.changed = "M\x00e2e/lib/lib.go\x00"
	p, _ := r.plan("-module", "e2e", "-map", out, "-trunk", "trunk", "-base", firstCommit)
	if p.Mode != testimpact.ModePicked || !slices.Equal(names(p.Picks), []string{"TestMint"}) {
		t.Errorf("the plan from a base = %s %q, want TestMint alone: the change is in a block TestRefused did not execute", p.Mode, names(p.Picks))
	}
	if want := "e2e/lib/lib.go Route changed in 1 of its 6 blocks: 1 of the 2 tests that executed it executed one of those, or the map does not say which blocks they executed"; !slices.Equal(p.Notes, []string{want}) {
		t.Errorf("notes = %q, want %q", p.Notes, want)
	}
	p, _ = r.plan("-module", "e2e", "-map", out, "-trunk", "trunk")
	if p.Mode != testimpact.ModePicked || !slices.Equal(names(p.Picks), []string{"TestMint", "TestRefused"}) {
		t.Errorf("the plan without a base = %s %q, want both tests: each executed the changed function, and a recording records both", p.Mode, names(p.Picks))
	}
}
