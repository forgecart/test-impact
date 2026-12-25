// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forgecart/test-impact"
)

// linkingClone is a clone of three test packages, e2e/far and e2e/host,
// whose binaries link e2e/lib, and e2e/other, whose does not, and the map of
// its first commit: TestFar took 5 ms, TestUses 9 ms and TestOther 1 ms. In
// the working tree a function of e2e/lib that no test executes calls the new
// package e2e/size, which does nothing at start: the change reaches no test,
// and two binaries link e2e/size for the first time.
func linkingClone(t *testing.T) (*clone, *testimpact.Map) {
	t.Helper()
	c := newClone(t)
	c.commits = []string{secondCommit, firstCommit, "trunk"}
	c.ancestors = []string{firstCommit + " trunk", secondCommit + " trunk", firstCommit + " " + secondCommit}
	c.history = []string{firstCommit, secondCommit}
	const lib = "package lib\n\nfunc Used() int { return 1 }\n"
	for file, body := range map[string]string{
		"e2e/lib/lib.go":        lib,
		"e2e/lib/later.go":      "package lib\n\nfunc Later() int { return 2 }\n",
		"e2e/far/far_test.go":   "package far\n\nimport \"testing\"\n\nfunc TestFar(t *testing.T) {}\n",
		"e2e/host/host_test.go": "package host\n\nimport \"testing\"\n\nfunc TestUses(t *testing.T) {}\n",
		"e2e/other/o_test.go":   "package other\n\nimport \"testing\"\n\nfunc TestOther(t *testing.T) {}\n",
	} {
		c.blobs[firstCommit+":"+file] = body
		c.write(file, body)
	}
	c.write("e2e/lib/later.go", "package lib\n\nimport \""+fixturePrefix+"e2e/size\"\n\nfunc Later() int { return size.Two }\n")
	c.write("e2e/size/size.go", "package size\n\nconst Two = 2\n")
	c.changed = "M\x00e2e/lib/later.go\x00A\x00e2e/size/size.go\x00"
	c.tracked = "e2e/far/far_test.go\x00e2e/host/host_test.go\x00e2e/lib/later.go\x00e2e/lib/lib.go\x00e2e/other/o_test.go\x00e2e/size/size.go\x00"
	m := testimpact.Build(firstCommit, "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/far", Name: "TestFar", Passed: true, Millis: 5}, Funcs: []string{"e2e/lib/lib.go#Used"}},
		{Test: testimpact.Test{Package: "e2e/host", Name: "TestUses", Passed: true, Millis: 9}, Funcs: []string{"e2e/lib/lib.go#Used"}},
		{Test: testimpact.Test{Package: "e2e/other", Name: "TestOther", Passed: true, Millis: 1}},
	}, map[string]testimpact.Package{"e2e/far": {Imports: []string{"e2e/lib"}}, "e2e/host": {Imports: []string{"e2e/lib"}}, "e2e/lib": {}, "e2e/other": {}})
	m.SetLinked(map[string][]string{"e2e/far": {fixturePrefix + "e2e/lib"}, "e2e/host": {fixturePrefix + "e2e/lib"}, "e2e/other": {"testing"}})
	m.FullCommit, m.FullAt = firstCommit, theDay.Add(-time.Hour).Format(time.RFC3339)
	return c, m
}

// Only the plan of a recording that carries the tests it does not pick asks
// what the next map must hold of them. The gate's does not, nor does that of
// a recording of every test, which keeps what the gate's rules pick for its
// failures to be held against.
func TestOnlyAPlanThatCarriesTestsAsksWhatTheNextMapMustHoldOfThem(t *testing.T) {
	t.Parallel()
	c, m := linkingClone(t)
	old := *m
	old.FullAt = theDay.Add(-8 * 24 * time.Hour).Format(time.RFC3339)
	recent, stale := c.writeMap("recent", m), c.writeMap("stale", &old)
	for _, plan := range []struct {
		name string
		args []string
		mode string
		// picks are the plan's, or those of the plan that one of every test
		// takes the place of; relinked the packages whose binaries link
		// e2e/size anew.
		picks, relinked []string
	}{
		{"a recording", []string{"-map", recent}, testimpact.ModePicked, []string{"e2e/far TestFar"}, []string{"e2e/far", "e2e/host"}},
		{"a recording, the last one of every test not long ago", []string{"-map", recent, "-full-after", "168h", "-shards", "4"}, testimpact.ModePicked, []string{"e2e/far TestFar"}, []string{"e2e/far", "e2e/host"}},
		{"the gate", []string{"-map", recent, "-base", firstCommit}, testimpact.ModeEmpty, nil, nil},
		{"a recording of every test", []string{"-map", recent, "-every"}, testimpact.ModeFull, nil, nil},
		{"a recording, the last one of every test too long ago", []string{"-map", stale, "-full-after", "168h"}, testimpact.ModeFull, nil, nil},
	} {
		p, _ := c.plan(append([]string{"-module", "e2e", "-trunk", "trunk"}, plan.args...)...)
		var picks []string
		for _, pick := range p.Picks {
			picks = append(picks, pick.Package+" "+pick.Name)
		}
		if p.Instead != nil {
			picks = p.Instead.Picks
		}
		if p.Mode != plan.mode || (p.Instead != nil) != (plan.mode == testimpact.ModeFull) || !slices.Equal(picks, plan.picks) {
			t.Errorf("%s: the plan is %s in place of %+v, picks %q, want %s with %q", plan.name, p.Mode, p.Instead, picks, plan.mode, plan.picks)
		}
		if !slices.Equal(p.Relinked, plan.relinked) {
			t.Errorf("%s: the binaries that link a package anew are %q, want %q", plan.name, p.Relinked, plan.relinked)
		}
	}
	// A module's first recording has no map to ask when every test was last
	// recorded.
	if p, _ := c.plan("-module", "e2e", "-trunk", "trunk", "-full-after", "168h"); p.Mode != testimpact.ModeFull || p.Instead != nil {
		t.Errorf("a recording without a map: the plan is %s in place of %+v, want every test in place of none", p.Mode, p.Instead)
	}
}

// The recording of one test lists what every binary of the module links. So
// the landing's map knows that a binary none of whose tests was recorded
// links the new package too, and what that later does at start reaches its
// tests.
func TestARecordingOfOneTestTellsTheMapWhatEveryBinaryLinks(t *testing.T) {
	t.Parallel()
	c, before := linkingClone(t)
	previous, dir := c.writeMap("before", before), t.TempDir()
	_, plan := c.plan("-module", "e2e", "-map", previous, "-trunk", "trunk", "-shards", "4")
	pkg := func(importPath, more string) string {
		return `{"ImportPath": "` + fixturePrefix + importPath + `", "Dir": "` + filepath.Join(c.root, filepath.FromSlash(strings.TrimSuffix(importPath, ".test"))) + `"` + more + "}\n"
	}
	links := `, "Deps": ["testing", "` + fixturePrefix + `e2e/lib", "` + fixturePrefix + `e2e/size"]`
	c.listed = pkg("e2e/size", "") + pkg("e2e/lib", `, "Imports": ["`+fixturePrefix+`e2e/size"]`) +
		pkg("e2e/far", `, "TestImports": ["`+fixturePrefix+`e2e/lib", "testing"], "TestGoFiles": ["far_test.go"]`) + pkg("e2e/far.test", links) +
		pkg("e2e/host", `, "TestImports": ["`+fixturePrefix+`e2e/lib", "testing"], "TestGoFiles": ["host_test.go"]`) + pkg("e2e/host.test", links) +
		pkg("e2e/other", `, "TestImports": ["testing"], "TestGoFiles": ["o_test.go"]`) + pkg("e2e/other.test", `, "Deps": ["testing"]`)
	c.binary = map[string]testRun{"TestFar": {
		profile: fixturePrefix + "e2e/lib/lib.go:3.17,3.28 1 1\n", prints: "=== RUN   TestFar\n--- PASS: TestFar (0.00s)\nPASS\n",
	}}
	shard, out := filepath.Join(dir, "shard.json.gz"), filepath.Join(dir, "map.json.gz")
	if err := c.do(io.Discard, "record", "-root", c.root, "-module", "e2e", "-plan", plan, "-shard", "0/1", "-out", shard); err != nil {
		t.Fatalf("record: %v", err)
	}
	if m, problem := readMap(shard); m == nil || len(m.Tests) != 1 {
		t.Fatalf("the shard holds %+v (%s), want TestFar alone", m, problem)
	}
	if err := c.do(io.Discard, "merge", "-root", c.root, "-previous", previous, "-plan", plan, "-out", out, shard); err != nil {
		t.Fatalf("merge: %v", err)
	}
	if m, problem := readMap(out); m == nil || len(m.Tests) != 3 {
		t.Fatalf("the map holds %+v (%s), want TestFar and the two carried tests", m, problem)
	}
	if got, want := c.gateOfAStart(t, out), []string{"TestFar", "TestUses"}; !slices.Equal(got, want) {
		t.Errorf("the gate of a change to what the package does at start picks %q, want %q", got, want)
	}
}

// gateOfAStart are the tests the gate picks on the map in file when e2e/size
// does something at start from now on: linkingClone's landing is the base.
func (c *clone) gateOfAStart(t *testing.T, file string) []string {
	t.Helper()
	for _, landed := range strings.Split(strings.TrimSuffix(c.tracked, "\x00"), "\x00") {
		data, err := os.ReadFile(filepath.Join(c.root, filepath.FromSlash(landed)))
		if err != nil {
			t.Fatalf("read %s: %v", landed, err)
		}
		c.blobs[secondCommit+":"+landed] = string(data)
	}
	c.write("e2e/size/size.go", "package size\n\nconst Two = 2\n\nfunc init() { println() }\n")
	c.changed = "M\x00e2e/size/size.go\x00"
	p, _ := c.plan("-module", "e2e", "-map", file, "-trunk", "trunk", "-base", secondCommit)
	return names(p.Picks)
}

// The recording of a plan that picks one test for what the binaries link may
// be lost. The map then says of no binary that links a package anew that it
// links no more than before: it holds none of their tests, which are
// therefore always selected. The tests of the others are carried.
func TestMergeWithoutAShardCarriesNoTestWhoseBinaryLinksAPackageAnew(t *testing.T) {
	t.Parallel()
	c, before := linkingClone(t)
	previous, out := c.writeMap("before", before), filepath.Join(t.TempDir(), "map.json.gz")
	_, plan := c.plan("-module", "e2e", "-map", previous, "-trunk", "trunk")
	if err := c.do(io.Discard, "merge", "-root", c.root, "-previous", previous, "-plan", plan, "-out", out); err != nil {
		t.Fatalf("merge: %v", err)
	}
	m, problem := readMap(out)
	if m == nil || m.Commit != secondCommit || len(m.Tests) != 1 || m.Tests[0].Name != "TestOther" {
		t.Fatalf("the map = %+v (%s), want TestOther alone, at %s", m, problem, secondCommit)
	}
	if got, want := c.gateOfAStart(t, out), []string{"TestFar", "TestUses"}; !slices.Equal(got, want) {
		t.Errorf("the gate of a change to what the package does at start picks %q, want %q", got, want)
	}
}

// A shard may hold tests and not say what the binaries link. It says no more
// of the packages linked anew than a lost one does: their tests are left out
// of the map, but for the one it holds.
func TestMergeOfAShardThatListsNoLinksCarriesNoTestWhoseBinaryLinksAPackageAnew(t *testing.T) {
	t.Parallel()
	c, before := linkingClone(t)
	previous, out := c.writeMap("before", before), filepath.Join(t.TempDir(), "map.json.gz")
	_, plan := c.plan("-module", "e2e", "-map", previous, "-trunk", "trunk")
	shard := c.writeMap("shard", testimpact.Build(secondCommit, "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/far", Name: "TestFar", Passed: true, Millis: 5}, Funcs: []string{"e2e/lib/lib.go#Used"}},
	}, nil))
	if err := c.do(io.Discard, "merge", "-root", c.root, "-previous", previous, "-plan", plan, "-out", out, shard); err != nil {
		t.Fatalf("merge: %v", err)
	}
	m, problem := readMap(out)
	if m == nil {
		t.Fatalf("no map: %s", problem)
	}
	var held []string
	for _, test := range m.Tests {
		held = append(held, test.Name)
	}
	if want := []string{"TestFar", "TestOther"}; !slices.Equal(held, want) {
		t.Errorf("the map holds %q, want %q: TestUses runs until a recording says what its binary links", held, want)
	}
}

// Without a plan the shards are of every test, and the map before gives only
// what it says of those tests.
func TestMergeOfEveryTestTakesTheMapBeforeWithoutAPlan(t *testing.T) {
	t.Parallel()
	c, before := linkingClone(t)
	shard := c.writeMap("shard", testimpact.Build(secondCommit, "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/far", Name: "TestFar", Passed: true}},
	}, nil))
	out := filepath.Join(t.TempDir(), "map.json.gz")
	if err := c.do(io.Discard, "merge", "-root", c.root, "-previous", c.writeMap("before", before), "-out", out, shard); err != nil {
		t.Fatalf("merge: %v", err)
	}
	m, problem := readMap(out)
	if m == nil || len(m.Tests) != 1 || m.Tests[0].Name != "TestFar" || len(m.Tests[0].Executed) != 1 || m.FullCommit != secondCommit {
		t.Errorf("the map = %+v (%s), want TestFar alone with what it executed before, every test recorded at %s", m, problem, secondCommit)
	}
}
