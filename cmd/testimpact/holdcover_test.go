// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// holdCoverVar is the variable by which heldPackages' holders are told
// where to write their coverage, where the config names it.
const holdCoverVar = "EXAMPLE_TEST_HOLDER_COVERAGE"

// withHolderCoverage gives heldPackages' config a hold that names
// holdCoverVar.
func withHolderCoverage(t *testing.T, r *clone) {
	t.Helper()
	text := strings.Replace(heldConfigText, `linePrefix: "`+holdPrefix+`"}`, `linePrefix: "`+holdPrefix+`", coverVar: `+holdCoverVar+`}`, 1)
	if text == heldConfigText {
		t.Fatalf("the config names no coverVar")
	}
	if err := os.WriteFile(r.config, []byte(text), 0o600); err != nil {
		t.Fatalf("write the config: %v", err)
	}
}

// heldBy returns what the map at file says each package's holder executed,
// by package, each function by its key.
func heldBy(t *testing.T, file string) map[string][]string {
	t.Helper()
	m, problem := readMap(file)
	if m == nil {
		t.Fatalf("the map: %s", problem)
	}
	out := map[string][]string{}
	for _, h := range m.Holders {
		if h.Version != testimpact.HolderVersion {
			t.Errorf("the holder of %s is of version %d, want %d", h.Package, h.Version, testimpact.HolderVersion)
		}
		keys := []string{}
		for _, at := range h.Executed {
			keys = append(keys, m.Funcs[at])
		}
		out[h.Package] = keys
	}
	return out
}

// recordHeldMap records heldPackages' tests as recordHeld does, and returns
// the map's file.
func recordHeldMap(t *testing.T, r *clone) (string, string) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "map.json.gz")
	var stdout strings.Builder
	if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-plan", heldPlan(t), "-out", out); err != nil {
		t.Fatalf("record: %v\n%s", err, stdout.String())
	}
	return out, stdout.String()
}

// Where the hold names a coverVar, each holder is told a directory of its
// own by it, empty, and what it wrote there as its last act, folded with
// what the processes it started wrote into its GOCOVERDIR, is kept in the
// map as what the package's holder executed: no test's record holds it.
// The test binaries are built with atomic counters, the only ones
// runtime/coverage writes. A holder that wrote nothing there gives no
// record, and neither does one whose coverage go tool covdata cannot read;
// without a coverVar no holder is told one, the binaries are built as
// before and the map keeps none.
func TestAHoldersCoverageIsKeptWhereTheHoldNamesItsVariable(t *testing.T) {
	t.Parallel()
	lib := fixturePrefix + "e2e/lib/lib.go:"
	t.Run("kept", func(t *testing.T) {
		t.Parallel()
		host, other := holdsFine(hostHandover), holdsFine(otherHandover)
		host.covers = lib + "3.14,3.25 1 1\n" + lib + "5.14,5.25 1 0\n" + lib + "7.14,7.25 1 0\n"
		host.children = lib + "7.14,7.25 1 1\n"
		other.covers = lib + "3.14,3.25 1 0\n" + lib + "5.14,5.25 1 1\n" + lib + "7.14,7.25 1 0\n"
		r := heldPackages(t, map[string]holderRun{"e2e/host": host, "e2e/other": other})
		withHolderCoverage(t, r)
		file, stdout := recordHeldMap(t, r)
		got := heldBy(t, file)
		want := map[string][]string{"e2e/host": {"e2e/lib/lib.go#A", "e2e/lib/lib.go#C"}, "e2e/other": {"e2e/lib/lib.go#B"}}
		for pkg, keys := range want {
			if !slices.Equal(got[pkg], keys) {
				t.Errorf("the holder of %s executed %q, want %q: what it wrote at its end and what its children wrote", pkg, got[pkg], keys)
			}
		}
		dirs := map[string]bool{}
		for _, call := range r.holders.calls {
			dir := valueOf(call.env, holdCoverVar)
			if dir == "" || dir == valueOf(call.env, "GOCOVERDIR") {
				t.Errorf("a holder was told %s=%q beside GOCOVERDIR=%q, want a directory of its own", holdCoverVar, dir, valueOf(call.env, "GOCOVERDIR"))
			}
			dirs[dir] = true
		}
		if len(r.covdata) != 2 || len(r.covdata[0]) != 2 {
			t.Errorf("go tool covdata read %q, want each holder's two directories", r.covdata)
		}
		if got := builtWith(r); !slices.Equal(got, []string{"-covermode=atomic", "-covermode=atomic"}) {
			t.Errorf("the test binaries were built with %q, want atomic counters", got)
		}
		tests := recordedBy(t, file)
		if len(tests) != 3 {
			t.Errorf("the map holds the tests %v, want TestA, TestB and TestC alone: a holder is no test", tests)
		}
		for _, line := range []string{"testimpact: e2e/host: its holder executed 2 functions\n", "testimpact: 3 tests of e2e recorded"} {
			if !strings.Contains(stdout, line) {
				t.Errorf("printed %q, want %q in it", stdout, line)
			}
		}
	})
	t.Run("a holder that wrote nothing at its end", func(t *testing.T) {
		t.Parallel()
		host, other := holdsFine(hostHandover), holdsFine(otherHandover)
		// What its children wrote is not the holder's whole run.
		host.children = lib + "3.14,3.25 1 1\n"
		other.covers = lib + "7.14,7.25 1 1\n"
		r := heldPackages(t, map[string]holderRun{"e2e/host": host, "e2e/other": other})
		withHolderCoverage(t, r)
		file, stdout := recordHeldMap(t, r)
		if got := heldBy(t, file); len(got) != 1 || !slices.Equal(got["e2e/other"], []string{"e2e/lib/lib.go#C"}) {
			t.Errorf("the map's holders = %q, want e2e/other's alone", got)
		}
		if line := "testimpact: e2e/host: its holder wrote no coverage into the directory " + holdCoverVar + " named; the map keeps nothing of what its holder executed\n"; !strings.Contains(stdout, line) {
			t.Errorf("printed %q, want %q in it", stdout, line)
		}
	})
	// The holder's own process, 7, and the children that it started.
	atEnd := map[string]string{"covmeta.h": "", "covcounters.h.7.9": lib + "3.14,3.25 1 1\n" + lib + "5.14,5.25 1 0\n" + lib + "7.14,7.25 1 0\n"}
	returned := lib + "3.14,3.25 1 0\n" + lib + "5.14,5.25 1 1\n" + lib + "7.14,7.25 1 0\n"
	exited := lib + "3.14,3.25 1 0\n" + lib + "5.14,5.25 1 0\n" + lib + "7.14,7.25 1 1\n"
	t.Run("a holder whose children left theirs each", func(t *testing.T) {
		t.Parallel()
		host := holdsFine(hostHandover)
		host.leftAtEnd = atEnd
		host.left = map[string]string{
			coverTest: "7", "child.8.a/": "", "child.9.a/": "", "counters.8.b/covmeta.h": "", "counters.8.b/covcounters.h.8.5": returned, "counters.9.b/": "",
			"covmeta.h": "", "covcounters.h.9.6": exited,
		}
		r := heldPackages(t, map[string]holderRun{"e2e/host": host, "e2e/other": holdsFine(otherHandover)})
		withHolderCoverage(t, r)
		file, stdout := recordHeldMap(t, r)
		if got, want := heldBy(t, file)["e2e/host"], []string{"e2e/lib/lib.go#A", "e2e/lib/lib.go#B", "e2e/lib/lib.go#C"}; !slices.Equal(got, want) {
			t.Errorf("the holder of e2e/host executed %q, want %q: what it, the child that returned and the one that exited did\n%s", got, want, stdout)
		}
		// Whole: another program that the holder started wrote there too.
		for _, call := range r.holders.calls {
			if dir := valueOf(call.env, "GOCOVERDIR"); call.dir == filepath.Join(r.root, "e2e", "host") && !slices.Equal(r.covdata[0], []string{dir}) {
				t.Errorf("go tool covdata read %q, want the holder's GOCOVERDIR %q", r.covdata[0], dir)
			}
		}
	})
	t.Run("a holder one of whose children left none", func(t *testing.T) {
		t.Parallel()
		host := holdsFine(hostHandover)
		host.leftAtEnd = atEnd
		host.left = map[string]string{coverTest: "7", "child.8.a/": "", "child.9.a/": "", "counters.8.b/covmeta.h": "", "counters.8.b/covcounters.h.8.5": returned, "counters.9.b/": ""}
		r := heldPackages(t, map[string]holderRun{"e2e/host": host, "e2e/other": holdsFine(otherHandover)})
		withHolderCoverage(t, r)
		file, stdout := recordHeldMap(t, r)
		if got := heldBy(t, file); len(got) != 0 {
			t.Errorf("the map's holders = %q, want none: what one of the processes executed is not known", got)
		}
		if line := "testimpact: e2e/host: 1 of the processes of its holder's binary left no coverage; the map keeps nothing of what its holder executed\n"; !strings.Contains(stdout, line) {
			t.Errorf("printed %q, want %q in it", stdout, line)
		}
	})
	t.Run("coverage go tool covdata cannot read", func(t *testing.T) {
		t.Parallel()
		host := holdsFine(hostHandover)
		host.covers = lib + "3.14,3.25 1 1\n"
		r := heldPackages(t, map[string]holderRun{"e2e/host": host, "e2e/other": holdsFine(otherHandover)})
		withHolderCoverage(t, r)
		r.covdataFails = true
		file, stdout := recordHeldMap(t, r)
		if got := heldBy(t, file); len(got) != 0 {
			t.Errorf("the map's holders = %q, want none", got)
		}
		if line := "testimpact: e2e/host: go tool covdata could not read its holder's coverage: covdata: no applicable files; the map keeps nothing"; !strings.Contains(stdout, line) {
			t.Errorf("printed %q, want %q in it", stdout, line)
		}
		if tests := recordedBy(t, file); !tests["TestA"].Passed || !tests["TestC"].Passed {
			t.Errorf("the tests = %+v, want them recorded as ever", tests)
		}
	})
	t.Run("no coverVar", func(t *testing.T) {
		t.Parallel()
		host := holdsFine(hostHandover)
		host.covers = lib + "3.14,3.25 1 1\n"
		r := heldPackages(t, map[string]holderRun{"e2e/host": host, "e2e/other": holdsFine(otherHandover)})
		file, _ := recordHeldMap(t, r)
		if got := heldBy(t, file); len(got) != 0 {
			t.Errorf("the map's holders = %q, want none without a coverVar", got)
		}
		if len(r.covdata) != 0 {
			t.Errorf("go tool covdata ran on %q, want never", r.covdata)
		}
		if got := builtWith(r); !slices.Equal(got, []string{"-covermode=set", "-covermode=set"}) {
			t.Errorf("the test binaries were built with %q, want set, as before", got)
		}
		for _, call := range r.holders.calls {
			if valueOf(call.env, holdCoverVar) != "" {
				t.Errorf("a holder was told %q, want no coverage directory", call.env)
			}
		}
	})
}

// builtWith returns the -covermode of each test binary the command built.
func builtWith(r *clone) []string {
	var modes []string
	for _, call := range r.calls {
		if !strings.HasPrefix(call, "go test -c ") {
			continue
		}
		for _, arg := range strings.Fields(call) {
			if strings.HasPrefix(arg, "-covermode=") {
				modes = append(modes, arg)
			}
		}
	}
	return modes
}
