// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// servedLib is the code of the served program that the specs executed.
const servedLib = "package lib\n\nfunc Used() int { return 1 }\n\nfunc Other() int { return 2 }\n"

// servedProgram is a clone whose browser specs ran against the test binary
// of apps/server/run, as a browser test's server may be a test binary that
// its setup builds with go test -c, and the map testimpact import made of
// the two specs' profiles. go list answers, from apps/server/run, what that binary
// links.
func servedProgram(t *testing.T) (r *clone, mapFile, testsFile string) {
	t.Helper()
	r = newClone(t)
	r.commits = []string{firstCommit}
	r.write("apps/server/lib/lib.go", servedLib)
	r.blobs[firstCommit+":apps/server/lib/lib.go"] = servedLib
	prefix := fixturePrefix
	dir := func(d string) string { return filepath.Join(r.root, filepath.FromSlash(d)) }
	r.listed = `{"ImportPath": "context", "Dir": "/goroot/src/context"}
{"ImportPath": "` + prefix + `apps/server/lib", "Dir": "` + dir("apps/server/lib") + `"}
{"ImportPath": "` + prefix + `apps/server", "Dir": "` + dir("apps/server") + `", "Imports": ["context", "` + prefix + `apps/server/lib"]}
{"ImportPath": "` + prefix + `apps/server/run", "Dir": "` + dir("apps/server/run") + `", "XTestImports": ["os", "testing", "` + prefix + `apps/server"]}
{"ImportPath": "` + prefix + `apps/server/run_test [` + prefix + `apps/server/run.test]", "Dir": "` + dir("apps/server/run") + `", "Imports": ["os", "testing", "` + prefix + `apps/server"]}
{"ImportPath": "` + prefix + `apps/server/run.test", "Dir": "` + dir("apps/server/run") + `", "Deps": ["context", "os", "testing", "` + prefix + `apps/server", "` + prefix + `apps/server/lib", "` + prefix + `apps/server/run", "` + prefix + `apps/server/run_test [` + prefix + `apps/server/run.test]"]}
`
	work := t.TempDir()
	profile := func(name string, used, other int) string {
		file := filepath.Join(work, name)
		text := fmt.Sprintf("mode: set\n%[1]s3.17,3.28 1 %[2]d\n%[1]s5.18,5.29 1 %[3]d\n", prefix+"apps/server/lib/lib.go:", used, other)
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatalf("write the profile: %v", err)
		}
		return file
	}
	manifest := filepath.Join(work, "profiles.json")
	data, err := json.Marshal([]imported{
		{Package: "apps/web/e2e", Name: "basket.spec.ts", Profile: profile("basket", 1, 0), Passed: true},
		{Package: "apps/web/e2e", Name: "inbox.spec.ts", Profile: profile("inbox", 0, 1), Passed: true},
	})
	if err != nil {
		t.Fatalf("write the profiles: %v", err)
	}
	if err := os.WriteFile(manifest, data, 0o600); err != nil {
		t.Fatalf("write the profiles: %v", err)
	}
	mapFile = filepath.Join(work, "web.json.gz")
	if err := r.do(io.Discard, "import", "-root", r.root, "-module", "apps/web", "-serves", "apps/server/run", "-profiles", manifest, "-out", mapFile); err != nil {
		t.Fatalf("import: %v", err)
	}
	testsFile = filepath.Join(work, "tests.json")
	if err := os.WriteFile(testsFile, []byte(`{"apps/web/e2e": ["basket.spec.ts", "inbox.spec.ts"]}`), 0o600); err != nil {
		t.Fatalf("write the tests: %v", err)
	}
	return r, mapFile, testsFile
}

// The map of the browser specs keeps what their served program links, as
// go list says of the program's test binary at the map's commit: the same
// list a map of Go tests keeps of each test binary.
func TestImportKeepsWhatTheServedProgramLinks(t *testing.T) {
	t.Parallel()
	_, mapFile, _ := servedProgram(t)
	m, problem := readMap(mapFile)
	if m == nil {
		t.Fatalf("the map: %s", problem)
	}
	var got []string
	for _, at := range m.Linked["apps/web/e2e"] {
		got = append(got, m.Paths[at])
	}
	prefix := fixturePrefix
	want := []string{"context", prefix + "apps/server", prefix + "apps/server/lib", prefix + "apps/server/run", prefix + "apps/server/run_test", "os", "testing"}
	if !slices.Equal(got, want) {
		t.Errorf("the specs' binary links %q, want %q: what go list says the served program's test binary links", got, want)
	}
}

// A file of the served program that imports a package for the first time
// reaches the specs only where their program does not link it yet: pull
// request 2821 let libs/conductor/api/keysclient/slotprobe.go import
// context, which every serve command links already, and all 135 specs ran.
// A package the program does not link still reaches every spec, and so
// does any import on a map made before the maps kept the list.
func TestAFirstImportReachesTheSpecsOnlyWhereTheirProgramDoesNotLinkItYet(t *testing.T) {
	t.Parallel()
	every := []string{"basket.spec.ts", "inbox.spec.ts"}
	cases := []struct {
		name     string
		imported string
		// unlisted strips the list from the map, as every map published
		// before the maps kept it.
		unlisted bool
		want     []string
	}{
		{name: "a package of the standard library the program links already", imported: "context"},
		{name: "a package outside the workspace the program does not link", imported: "example.com/driver", want: every},
		{name: "a package of the workspace the program does not link", imported: fixturePrefix + "apps/other", want: every},
		{name: "a package the program links, on a map without the list", imported: "context", unlisted: true, want: every},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r, mapFile, testsFile := servedProgram(t)
			if c.unlisted {
				m, problem := readMap(mapFile)
				if m == nil {
					t.Fatalf("the map: %s", problem)
				}
				m.Paths, m.Linked = nil, nil
				mapFile = r.writeMap("unlisted.json.gz", m)
			}
			r.write("apps/server/lib/probe.go", "package lib\n\nimport \""+c.imported+"\"\n\nfunc Probe() {}\n")
			r.untracked = "apps/server/lib/probe.go\x00"
			p, _ := r.plan("-module", "apps/web", "-map", mapFile, "-tests", testsFile)
			if got := names(p.Picks); !slices.Equal(got, c.want) {
				t.Errorf("a new file of the program imports %s: plan = %s %q, want %q", c.imported, p.Mode, got, c.want)
			}
		})
	}
}
