// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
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

// A recording builds each test binary with the test files that tell a child
// of the binary where to write its counters, through go's -overlay, for a
// package whose name the listing gave; where GOFLAGS holds an -overlay of its
// own, which the build's would override, it builds the binary as it is.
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
// the test files a recording adds through -overlay, and the overlay, are the
// same in every recording, written in the user's cache directory, and name
// no directory of the recording.
func TestTheCoverageTestFilesAreTheSameInEveryRecording(t *testing.T) {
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
	if len(replace.Replace) != 2 {
		t.Errorf("the overlay adds the files %v, want two", replace.Replace)
	}
	for name, want := range map[string]string{coverFirstFile: coverFirstSource("host"), coverLastFile: coverLastSource("host")} {
		source := replace.Replace[filepath.Join(first.root, "e2e", "host", name)]
		text, err := os.ReadFile(source)
		if err != nil {
			t.Fatalf("read the test file %q of the overlay %s: %v", source, data, err)
		}
		if got := string(text); got != want {
			t.Errorf("the test file %s is\n%s\nwant\n%s", name, got, want)
		}
		if strings.Contains(string(text), os.TempDir()) || !strings.Contains(string(text), coverDirVar) {
			t.Errorf("the test file %s names a directory, or not %s:\n%s", name, coverDirVar, text)
		}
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

// The processes of a test's binary are told by what they left in the test's
// coverage directory: each that started has left a mark, but the test's own,
// which the link names, and each that left counters is told by its id. Where
// one is without, what it executed is not known.
func TestTheProcessesOfABinaryThatLeftNoCountersAreCounted(t *testing.T) {
	t.Parallel()
	const own = "covcounters.h.7.90"
	for name, c := range map[string]struct {
		left          map[string]string
		started, lost int
		files         []string
	}{
		"none but the test's own": {
			left:  map[string]string{coverTest: "7", "covmeta.h": "", own: ""},
			files: []string{own, "covmeta.h"},
		},
		"one that ended by itself, one that exited, one after the test's own": {
			left: map[string]string{
				coverTest: "7", "covmeta.h": "", own: "", "child.8.a/": "", "child.9.a/": "", "child.10.a/": "",
				"counters.8.b/covmeta.h": "", "counters.8.b/covcounters.h.8.50": "", "counters.9.b/": "", "counters.10.b/": "",
				"covcounters.h.9.60": "", "covcounters.h.10.95": "",
			},
			started: 3, files: []string{"counters.8.b/covcounters.h.8.50", "counters.8.b/covmeta.h", "covcounters.h.10.95", own, "covcounters.h.9.60", "covmeta.h"},
		},
		"one that was killed": {
			left:    map[string]string{coverTest: "7", "covmeta.h": "", own: "", "child.8.a/": "", "counters.8.b/": ""},
			started: 1, lost: 1, files: []string{own, "covmeta.h"},
		},
		"one that was killed as it wrote its counters": {
			left:    map[string]string{coverTest: "7", "covmeta.h": "", own: "", "child.8.a/": "", "counters.8.b/covmeta.h": "", "counters.8.b/tmp.covcounters.h.8.50": ""},
			started: 1, lost: 1, files: []string{"counters.8.b/covmeta.h", own, "covmeta.h"},
		},
		"two of one id, one after the other, one of them killed": {
			left:    map[string]string{coverTest: "7", "covmeta.h": "", own: "", "child.8.a/": "", "child.8.c/": "", "covcounters.h.8.50": ""},
			started: 2, lost: 1, files: []string{own, "covcounters.h.8.50", "covmeta.h"},
		},
		"the test's own once more, which put the binary in its own place": {
			left:    map[string]string{coverTest: "7", "covmeta.h": "", own: "", "child.7.a/": ""},
			started: 1, lost: 1, files: []string{own, "covmeta.h"},
		},
		"another program built with coverage": {
			left:    map[string]string{coverTest: "7", "covmeta.h": "", own: "", "covmeta.x": "", "covcounters.x.11.70": "", "child.8.a/": "", "covcounters.h.8.50": ""},
			started: 1, files: []string{own, "covcounters.h.8.50", "covmeta.h"},
		},
		"one that put another program built with coverage in its place": {
			left:    map[string]string{coverTest: "7", "covmeta.h": "", own: "", "covmeta.x": "", "covcounters.x.8.70": "", "child.8.a/": ""},
			started: 1, lost: 2,
		},
		"none that left any": {
			left:    map[string]string{coverTest: "7", "child.8.a/": "", "counters.8.b/": ""},
			started: 1, lost: 2,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			leave(t, dir, c.left)
			got := processesIn(dir)
			var files []string
			for _, file := range got.files {
				rel, err := filepath.Rel(dir, file)
				if err != nil {
					t.Fatalf("the file %s: %v", file, err)
				}
				files = append(files, filepath.ToSlash(rel))
			}
			slices.Sort(files)
			slices.Sort(c.files)
			if got.started != c.started || got.lost != c.lost || !slices.Equal(files, c.files) {
				t.Errorf("started %d, lost %d, files %q; want %d, %d, %q", got.started, got.lost, files, c.started, c.lost, c.files)
			}
		})
	}
	if got := processesIn(filepath.Join(t.TempDir(), "absent")); got.started != 0 || got.lost != 0 || got.files != nil {
		t.Errorf("without the directory: %+v, want nothing", got)
	}
}

// The profile of a test that started a process of its binary is made anew
// from the counters of both, by a go command started outside the repository:
// a file of it that it opened would count as the running tests'. Where go
// tool covdata cannot read them the recording says so, the record holds what
// the test's own profile says, and it is not whole.
func TestTheProfileOfATestWithChildrenIsMadeOfTheCountersOfAll(t *testing.T) {
	t.Parallel()
	block := func(at, times string) string { return fixturePrefix + "e2e/lib/lib.go:" + at + " 1 " + times + "\n" }
	own, child := block("3.14,3.25", "1")+block("5.14,5.25", "0"), block("3.14,3.25", "0")+block("5.14,5.25", "1")
	for _, fails := range []bool{false, true} {
		t.Run(map[bool]string{false: "read", true: "not read"}[fails], func(t *testing.T) {
			t.Parallel()
			r := newClone(t)
			r.commits = []string{firstCommit}
			r.write("e2e/lib/lib.go", "package lib\n\nfunc A() int { return 1 }\n\nfunc B() int { return 2 }\n")
			r.write("e2e/host/host_test.go", "package host\n\nfunc TestParent(t *testing.T) {}\n")
			r.tracked = "e2e/lib/lib.go\x00e2e/host/host_test.go\x00"
			r.listed = `{"ImportPath": "` + fixturePrefix + `e2e/host", "Name": "host", "Dir": "` + filepath.Join(r.root, "e2e", "host") + `", "TestGoFiles": ["host_test.go"]}
`
			r.binary = map[string]testRun{"TestParent": {
				profile: own, prints: "--- PASS: TestParent (0.00s)\nPASS\n",
				left: map[string]string{coverTest: "7", "covmeta.h": "", "covcounters.h.7.9": own, "child.8.a/": "", "counters.8.b/covmeta.h": "", "counters.8.b/covcounters.h.8.5": child},
			}}
			r.covdataFails = fails
			var stdout, stderr bytes.Buffer
			r.stderr = &stderr
			out := filepath.Join(t.TempDir(), "map.json.gz")
			if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-out", out); err != nil {
				t.Fatalf("record: %v\n%s\n%s", err, stdout.String(), stderr.String())
			}
			m, problem := readMap(out)
			if m == nil || len(m.Tests) != 1 {
				t.Fatalf("the map: %+v, %q, want one test", m, problem)
			}
			var executed []string
			for _, at := range m.Tests[0].Executed {
				executed = append(executed, m.Funcs[at])
			}
			want := []string{"e2e/lib/lib.go#A", "e2e/lib/lib.go#B"}
			if fails {
				want = want[:1]
			}
			if !slices.Equal(executed, want) || !m.Tests[0].Passed || m.Tests[0].ChildLost != fails {
				t.Errorf("TestParent executed %q, passed %t, lacks a child %t; want %q, true, %t", executed, m.Tests[0].Passed, m.Tests[0].ChildLost, want, fails)
			}
			const lost, unread = ", 1 of the processes of its binary left no coverage: its record is not whole, and it is always selected", "testimpact: e2e/host TestParent: the coverage of 1 processes of its binary that it started could not be read: "
			if got := strings.Contains(stdout.String(), lost); got != fails {
				t.Errorf("the recording says\n%s\nwith %q: %t, want %t", stdout.String(), lost, got, fails)
			}
			if got := strings.Contains(stderr.String(), unread) && strings.Contains(stderr.String(), "covdata: no applicable files"); got != fails {
				t.Errorf("the recording says of the coverage\n%s\nwith %q and go's own words: %t, want %t", stderr.String(), unread, got, fails)
			}
			if fails {
				return
			}
			if len(r.covdata) != 1 || len(r.covdata[0]) != 1 || strings.HasPrefix(r.covdata[0][0], r.root) {
				t.Errorf("go tool covdata read %q, want one directory outside the repository %s", r.covdata, r.root)
			}
		})
	}
}

// A test that started no process of its binary keeps the profile that its own
// process wrote: go tool covdata does not run for it. One whose process left
// no counters, since it was killed, lacks no child. Where neither the test's
// process nor its child left anything, all that is known is that one is
// lacking.
func TestATestWithoutChildrenKeepsTheProfileItsProcessWrote(t *testing.T) {
	t.Parallel()
	r := newClone(t)
	r.commits = []string{firstCommit}
	r.write("e2e/lib/lib.go", "package lib\n\nfunc A() int { return 1 }\n")
	r.write("e2e/host/host_test.go", "package host\n\nfunc TestKilled(t *testing.T) {}\n\nfunc TestNothing(t *testing.T) {}\n\nfunc TestOwn(t *testing.T) {}\n")
	r.tracked = "e2e/lib/lib.go\x00e2e/host/host_test.go\x00"
	r.listed = `{"ImportPath": "` + fixturePrefix + `e2e/host", "Name": "host", "Dir": "` + filepath.Join(r.root, "e2e", "host") + `", "TestGoFiles": ["host_test.go"]}
`
	own := fixturePrefix + "e2e/lib/lib.go:3.14,3.25 1 1\n"
	r.binary = map[string]testRun{
		"TestKilled":  {noProfile: true, fails: true, killed: true, left: map[string]string{coverTest: "6"}},
		"TestNothing": {noProfile: true, prints: "PASS\n", left: map[string]string{coverTest: "7", "child.8.a/": ""}},
		"TestOwn":     {profile: own, prints: "--- PASS: TestOwn (0.00s)\nPASS\n", left: map[string]string{coverTest: "9", "covmeta.h": "", "covcounters.h.9.5": own}},
	}
	var stdout, stderr bytes.Buffer
	r.stderr = &stderr
	out := filepath.Join(t.TempDir(), "map.json.gz")
	if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-out", out); err == nil {
		t.Errorf("record says nothing of TestKilled, which failed:\n%s\n%s", stdout.String(), stderr.String())
	}
	m, problem := readMap(out)
	if m == nil {
		t.Fatalf("the map: %s", problem)
	}
	type record struct {
		passed, lacking bool
		executed        int
	}
	got := map[string]record{}
	for _, test := range m.Tests {
		got[test.Name] = record{test.Passed, test.ChildLost, len(test.Executed)}
	}
	if want := map[string]record{"TestKilled": {}, "TestNothing": {passed: true, lacking: true}, "TestOwn": {passed: true, executed: 1}}; !maps.Equal(got, want) {
		t.Errorf("recorded %+v, want %+v", got, want)
	}
	if len(r.covdata) != 0 {
		t.Errorf("go tool covdata read %q, want that it did not run", r.covdata)
	}
}
