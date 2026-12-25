// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"maps"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"golang.org/x/mod/sumdb/dirhash"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/fail"
)

// resolveLikeGo stands in for "go list -m all" in a directory of module
// files, as the tests need it: every go.mod is a module of the workspace,
// and of each other module the highest version any of them requires is the
// one built with. A go.mod that says "unfetched" makes it fail where args turn
// the network off, as a module cache without the module does, and one that says
// "unresolvable" makes it fail in any case.
func resolveLikeGo(dir string, args []string) ([]byte, error) {
	if _, err := os.Stat(filepath.Join(dir, "go.work")); err != nil {
		return nil, fail.New(codeProgram, "go: no go.work")
	}
	mains, versions := map[string]bool{}, map[string]string{}
	err := filepath.WalkDir(dir, func(file string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || entry.Name() != "go.mod" {
			return err
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		switch off, lost := slices.Contains(args, "GOPROXY=off"), strings.Contains(string(data), "unresolvable"); {
		case off && (lost || strings.Contains(string(data), "unfetched")):
			return fail.New(codeProgram, "env: go: module lookup disabled by GOPROXY=off")
		case lost:
			return fail.New(codeProgram, "env: go: example.com/unresolvable@v0.1.0: reading https://proxy.example.com/example.com/unresolvable/@v/v0.1.0.info: 404 Not Found")
		}
		for line := range strings.Lines(string(data)) {
			fields := strings.Fields(line)
			if len(fields) > 0 && fields[0] == "require" {
				fields = fields[1:]
			}
			switch {
			case len(fields) == 2 && fields[0] == "module":
				mains[fields[1]] = true
			case len(fields) >= 2 && strings.HasPrefix(fields[1], "v") && fields[0] != "go" && fields[0] != "replace":
				versions[fields[0]] = max(versions[fields[0]], fields[1])
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var lines []string
	for module := range mains {
		lines = append(lines, module+"\t\t\ttrue")
	}
	for module, version := range versions {
		if !mains[module] {
			lines = append(lines, module+"\t"+version+"\t\tfalse")
		}
	}
	sort.Strings(lines)
	return []byte(strings.Join(lines, "\n") + "\n"), nil
}

// The module files of a workspace of three modules. libs/n does not
// require libs/m; both require the driver, libs/n the higher version.
const (
	workFile = "go 1.27\n\nuse (\n\t./e2e\n\t./libs/m\n\t./libs/n\n)\n"
	modOfM   = "module example.com/repo/libs/m\n\ngo 1.27\n\nrequire example.com/driver v1.0.0\n\nrequire example.com/extra v0.2.0\n"
	modOfN   = "module example.com/repo/libs/n\n\ngo 1.27\n\nrequire example.com/driver v1.1.0\n"
)

// buildClone is a clone at the map's commit, with a map of libs/n: TestN's
// binary links the driver, TestPlain's does not.
func buildClone(t *testing.T) (*clone, string) {
	t.Helper()
	c := newClone(t)
	c.commits = []string{firstCommit, "trunk"}
	c.ancestors = []string{firstCommit + " trunk"}
	files := map[string]string{
		"go.work":              workFile,
		"libs/m/go.mod":        modOfM,
		"libs/n/go.mod":        modOfN,
		"libs/n/go.sum":        "example.com/driver v1.1.0 h1:abc=\n",
		"libs/n/x/x_test.go":   "package x\n\nfunc TestN(t *testing.T) {}\n",
		"libs/n/y/y_test.go":   "package y\n\nfunc TestPlain(t *testing.T) {}\n",
		"e2e/go.mod":           "module example.com/repo/e2e\n\ngo 1.27\n",
		"libs/m/testdata/keep": "",
		// A pinned tool: a module outside the workspace file.
		"tools/pins/sqlc/go.mod": "module example.com/repo/tools/pins/sqlc\n\ngo 1.27\n\nrequire example.com/sqlc v1.30.0\n",
		"tools/pins/sqlc/go.sum": "example.com/sqlc v1.30.0 h1:abc=\n",
	}
	var tracked []string
	for file, body := range files {
		c.blobs[firstCommit+":"+file] = body
		c.write(file, body)
		tracked = append(tracked, file)
	}
	sort.Strings(tracked)
	c.tracked = strings.Join(tracked, "\x00") + "\x00"
	m := testimpact.Build(firstCommit, "libs/n", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "libs/n/x", Name: "TestN", Passed: true}},
		{Test: testimpact.Test{Package: "libs/n/y", Name: "TestPlain", Passed: true}},
	}, map[string]testimpact.Package{"libs/n/x": {}, "libs/n/y": {}})
	m.SetLinked(map[string][]string{"libs/n/x": {"example.com/driver/pq"}, "libs/n/y": {"example.com/other", "example.com/extra/sub"}})
	return c, c.writeMap("map", m)
}

func TestPlanJudgesModuleFilesByTheResolvedBuildList(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		// edit changes the tree under test and returns git's answer about
		// what changed.
		edit func(c *clone) string
		mode string
		want []string
		why  string
	}{
		{
			// The trap: libs/n does not require libs/m, and the workspace
			// builds every module with the highest version asked for.
			"another module's go.mod raises a version this module's binary links",
			func(c *clone) string {
				c.write("libs/m/go.mod", strings.Replace(modOfM, "v1.0.0", "v1.3.0", 1))
				return "M\x00libs/m/go.mod\x00"
			},
			testimpact.ModePicked,
			[]string{"TestN"},
			"its binary links the module example.com/driver, and its version went from v1.1.0 to v1.3.0",
		},
		{
			"a raise that stays under the version the workspace builds with",
			func(c *clone) string {
				c.write("libs/m/go.mod", strings.Replace(modOfM, "v1.0.0", "v1.0.5", 1))
				return "M\x00libs/m/go.mod\x00"
			},
			testimpact.ModeEmpty, nil, "",
		},
		{
			"a require of a module of the workspace, with its replace",
			func(c *clone) string {
				c.write("libs/m/go.mod", modOfM+"\nrequire example.com/repo/libs/n v0.0.0\n\nreplace example.com/repo/libs/n => ../n\n")
				return "M\x00libs/m/go.mod\x00"
			},
			testimpact.ModeEmpty, nil, "",
		},
		{
			"sums alone",
			func(c *clone) string {
				c.write("libs/n/go.sum", "example.com/driver v1.1.0 h1:abc=\nexample.com/driver v1.1.0/go.mod h1:def=\n")
				c.write("libs/m/go.sum", "example.com/driver v1.0.0 h1:ghi=\n")
				c.untracked = "libs/m/go.sum\x00"
				return "M\x00libs/n/go.sum\x00"
			},
			testimpact.ModeEmpty, nil, "",
		},
		{
			"a new module in the build",
			func(c *clone) string {
				c.write("libs/m/go.mod", modOfM+"\nrequire example.com/other v0.4.0\n")
				return "M\x00libs/m/go.mod\x00"
			},
			testimpact.ModePicked,
			[]string{"TestPlain"},
			"its binary links the module example.com/other, and it is new at v0.4.0",
		},
		{
			"the go line",
			func(c *clone) string {
				c.write("libs/m/go.mod", strings.Replace(modOfM, "go 1.27", "go 1.28", 1))
				return "M\x00libs/m/go.mod\x00"
			},
			testimpact.ModeFull, nil, "libs/m/go.mod changed: more than its requirements",
		},
		{
			"a toolchain line",
			func(c *clone) string {
				c.write("libs/m/go.mod", strings.Replace(modOfM, "go 1.27\n", "go 1.27\n\ntoolchain go1.27.3\n", 1))
				return "M\x00libs/m/go.mod\x00"
			},
			testimpact.ModeFull, nil, "libs/m/go.mod changed: more than its requirements",
		},
		{
			"a replace of a module outside the workspace",
			func(c *clone) string {
				c.write("libs/m/go.mod", modOfM+"\nreplace example.com/driver => example.com/fork v1.0.0\n")
				return "M\x00libs/m/go.mod\x00"
			},
			testimpact.ModeFull, nil, "libs/m/go.mod changed: more than its requirements",
		},
		{
			"a replace by a directory that is no module of the workspace",
			func(c *clone) string {
				c.write("libs/m/go.mod", modOfM+"\nreplace example.com/driver => ../../third/driver\n")
				return "M\x00libs/m/go.mod\x00"
			},
			testimpact.ModeFull, nil, "libs/m/go.mod changed: more than its requirements",
		},
		{
			"versions that neither the module cache nor the job's proxy has",
			func(c *clone) string {
				c.write("libs/m/go.mod", modOfM+"\nrequire example.com/unresolvable v0.1.0\n")
				return "M\x00libs/m/go.mod\x00"
			},
			testimpact.ModeFull, nil, "libs/m/go.mod changed: the versions of the tree under test could not be resolved without the network (go: module lookup disabled by GOPROXY=off), nor with the job's own GOPROXY (go: example.com/unresolvable@v0.1.0: reading https://proxy.example.com/example.com/unresolvable/@v/v0.1.0.info: 404 Not Found)",
		},
		{
			"versions before the change that neither has",
			func(c *clone) string {
				c.blobs[firstCommit+":libs/m/go.mod"] = modOfM + "\nrequire example.com/unresolvable v0.1.0\n"
				return "M\x00libs/m/go.mod\x00"
			},
			testimpact.ModeFull, nil, "libs/m/go.mod changed: the versions before the change could not be resolved without the network (go: module lookup disabled by GOPROXY=off), nor with the job's own GOPROXY (go: example.com/unresolvable@v0.1.0: reading ",
		},
		{
			"a new module that this machine has not fetched, and that no binary links",
			func(c *clone) string {
				c.write("libs/m/go.mod", modOfM+"\nrequire example.com/unfetched v0.1.0\n")
				return "M\x00libs/m/go.mod\x00"
			},
			testimpact.ModeEmpty, nil, "",
		},
		{
			"such a module, and a version raised that this module's binary links",
			func(c *clone) string {
				c.write("libs/m/go.mod", strings.Replace(modOfM, "v1.0.0", "v1.3.0", 1)+"\nrequire example.com/unfetched v0.1.0\n")
				return "M\x00libs/m/go.mod\x00"
			},
			testimpact.ModePicked,
			[]string{"TestN"},
			"its binary links the module example.com/driver, and its version went from v1.1.0 to v1.3.0",
		},
		{
			// The go command would say what the branch is today, for both trees.
			"such a module, beside one that the workspace requires by a branch",
			func(c *clone) string {
				branch := modOfN + "\nrequire example.com/extra trunk\n"
				c.blobs[firstCommit+":libs/n/go.mod"] = branch
				c.write("libs/n/go.mod", branch)
				c.write("libs/m/go.mod", modOfM+"\nrequire example.com/unfetched v0.1.0\n")
				return "M\x00libs/m/go.mod\x00"
			},
			testimpact.ModeFull, nil, "libs/m/go.mod changed: the versions of the tree under test could not be resolved without the network (go: module lookup disabled by GOPROXY=off), and the job's own GOPROXY is not asked: libs/n/go.mod does not parse, or names in place of a version what may be another by now, such as a branch",
		},
		{
			"a machine that has fetched nothing yet",
			func(c *clone) string {
				unfetched := modOfN + "\nrequire example.com/unfetched v0.1.0\n"
				c.blobs[firstCommit+":libs/n/go.mod"] = unfetched
				c.write("libs/n/go.mod", unfetched)
				c.write("libs/m/go.mod", strings.Replace(modOfM, "\nrequire example.com/extra v0.2.0\n", "", 1))
				return "M\x00libs/m/go.mod\x00"
			},
			testimpact.ModePicked,
			[]string{"TestPlain"},
			"its binary links the module example.com/extra, and it is gone, v0.2.0 before",
		},
		{
			"a new module",
			func(c *clone) string {
				c.write("libs/new/go.mod", "module example.com/repo/libs/new\n\ngo 1.27\n")
				c.untracked = "libs/new/go.mod\x00"
				return ""
			},
			testimpact.ModeFull, nil, "libs/new/go.mod changed: a go.mod was added or removed",
		},
		{
			"a module that leaves the build",
			func(c *clone) string {
				c.write("libs/m/go.mod", strings.Replace(modOfM, "\nrequire example.com/extra v0.2.0\n", "", 1))
				return "M\x00libs/m/go.mod\x00"
			},
			testimpact.ModePicked,
			[]string{"TestPlain"},
			"its binary links the module example.com/extra, and it is gone, v0.2.0 before",
		},
		{
			"a version that moved together with a proto file",
			func(c *clone) string {
				c.write("libs/m/go.mod", strings.Replace(modOfM, "v1.0.0", "v1.3.0", 1))
				c.write("proto/example/rules/v1/step.proto", "syntax = \"proto3\";\n")
				c.untracked = "proto/example/rules/v1/step.proto\x00"
				return "M\x00libs/m/go.mod\x00"
			},
			testimpact.ModeFull, nil, "proto/example/rules/v1/step.proto changed together with a version the workspace is built from",
		},
		{
			"a replace of a module outside the workspace by a directory of the workspace",
			func(c *clone) string {
				c.write("libs/m/go.mod", modOfM+"\nreplace example.com/driver => ../n\n")
				return "M\x00libs/m/go.mod\x00"
			},
			testimpact.ModeFull, nil, "libs/m/go.mod changed: more than its requirements",
		},
		{
			"a godebug line",
			func(c *clone) string {
				c.write("libs/m/go.mod", modOfM+"\ngodebug asynctimerchan=1\n")
				return "M\x00libs/m/go.mod\x00"
			},
			testimpact.ModeFull, nil, "libs/m/go.mod changed: more than its requirements",
		},
		{
			"a retract line",
			func(c *clone) string {
				c.write("libs/m/go.mod", modOfM+"\nretract v0.0.1\n")
				return "M\x00libs/m/go.mod\x00"
			},
			testimpact.ModeFull, nil, "libs/m/go.mod changed: more than its requirements",
		},
		{
			"a comment alone",
			func(c *clone) string {
				c.write("libs/m/go.mod", "// The module m.\n"+modOfM)
				return "M\x00libs/m/go.mod\x00"
			},
			testimpact.ModeFull, nil, "libs/m/go.mod changed: more than its requirements",
		},
		{
			"a requirement marked indirect",
			func(c *clone) string {
				c.write("libs/m/go.mod", strings.Replace(modOfM, "v1.0.0\n", "v1.0.0 // indirect\n", 1))
				return "M\x00libs/m/go.mod\x00"
			},
			testimpact.ModeEmpty, nil, "",
		},
		{
			"the same version with another sum",
			func(c *clone) string {
				c.write("libs/n/go.sum", "example.com/driver v1.1.0 h1:xyz=\n")
				return "M\x00libs/n/go.sum\x00"
			},
			testimpact.ModeFull, nil, "libs/n/go.sum changed: the sum of example.com/driver v1.1.0 differs",
		},
		{
			"a pinned tool's go.mod: a module outside the workspace",
			func(c *clone) string {
				c.write("tools/pins/sqlc/go.mod", "module example.com/repo/tools/pins/sqlc\n\ngo 1.27\n\nrequire example.com/sqlc v1.31.0\n")
				return "M\x00tools/pins/sqlc/go.mod\x00"
			},
			testimpact.ModeFull, nil, "tools/pins/sqlc/go.mod changed",
		},
		{
			"a pinned tool's go.sum",
			func(c *clone) string {
				c.write("tools/pins/sqlc/go.sum", "example.com/sqlc v1.31.0 h1:def=\n")
				return "M\x00tools/pins/sqlc/go.sum\x00"
			},
			testimpact.ModeFull, nil, "tools/pins/sqlc/go.sum changed",
		},
		{
			"the go.mod of a module the workspace file does not use",
			func(c *clone) string {
				c.write("third/x/go.mod", "module example.com/x\n\ngo 1.27\n\nrequire example.com/driver v1.9.0\n")
				return "M\x00third/x/go.mod\x00"
			},
			testimpact.ModeFull, nil, "third/x/go.mod changed: third/x is no module of the workspace file",
		},
		{
			"the workspace file",
			func(c *clone) string {
				c.write("go.work", workFile+"\n")
				return "M\x00go.work\x00"
			},
			testimpact.ModeFull, nil, "go.work changed: the workspace decides",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r, file := buildClone(t)
			r.changed = c.edit(r)
			p, _ := r.plan("-module", "libs/n", "-map", file)
			if p.Mode != c.mode || !slices.Equal(names(p.Picks), c.want) {
				t.Errorf("plan = %s %q (%q), want %s %q", p.Mode, names(p.Picks), p.Full, c.mode, c.want)
			}
			said := strings.Join(p.Full, "\n")
			for _, pick := range p.Picks {
				said += "\n" + pick.Reason
			}
			if !strings.Contains(said, c.why) {
				t.Errorf("the plan says %q, want %q in it", said, c.why)
			}
		})
	}
}

// A landing after the map's commit moved versions, and the change moves them
// back, or on: what moved since the change's base counts as what moved since
// the map's commit does. The base's versions are asked for only where a module
// file landed, and not where the change takes back all that did: the tree under
// test is the recorded one then.
func TestPlanJudgesTheVersionsThatAChangeMovesBackToThoseOfTheMap(t *testing.T) {
	t.Parallel()
	const m, n, keep = "libs/m/go.mod", "libs/n/go.mod", "libs/m/testdata/keep"
	raised := func(version string) string { return strings.Replace(modOfM, "v1.0.0", version, 1) }
	went := func(from, to string) string {
		return "its binary links the module example.com/driver, and its version went from " + from + " to " + to
	}
	type files = map[string]string
	for _, c := range []struct {
		name           string
		landed, change files
		// said is the one reason of TestN, or why every test runs, and asked
		// of how many trees the versions are resolved.
		mode, said string
		asked      int
	}{
		{"a version that the landing raised", files{m: raised("v1.3.0"), keep: "1"}, files{m: modOfM}, testimpact.ModePicked, went("v1.3.0", "v1.1.0"), 4},
		{"a version that the landing raised, and all else of it", files{m: raised("v1.3.0"), keep: "1"}, files{m: modOfM, keep: ""}, testimpact.ModeEmpty, "", 2},
		{"a version that the landing lowered in another file", files{n: strings.Replace(modOfN, "v1.1.0", "v0.9.0", 1)}, files{m: raised("v1.1.0")}, testimpact.ModePicked, went("v1.0.0", "v1.1.0"), 4},
		{"a version that the landing raised, raised again", files{m: raised("v1.3.0")}, files{m: raised("v1.4.0")}, testimpact.ModePicked, went("v1.1.0", "v1.4.0"), 4},
		{"the go line", files{m: strings.Replace(modOfM, "go 1.27", "go 1.28", 1), keep: "1"}, files{m: modOfM}, testimpact.ModeFull, "libs/m/go.mod changed: more than its requirements", 2},
		{"the go line, and all else of the landing", files{m: strings.Replace(modOfM, "go 1.27", "go 1.28", 1), keep: "1"}, files{m: modOfM, keep: ""}, testimpact.ModeEmpty, "", 2},
		{"the go line that the landing changed", files{m: strings.Replace(modOfM, "go 1.27", "go 1.28", 1)}, files{m: strings.Replace(raised("v1.3.0"), "go 1.27", "go 1.28", 1)}, testimpact.ModeFull, "libs/m/go.mod changed: more than its requirements", 0},
		{"a version of the change alone", files{keep: "1"}, files{m: raised("v1.3.0")}, testimpact.ModePicked, went("v1.1.0", "v1.3.0"), 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r, file := buildClone(t)
			for name, body := range maps.Clone(r.blobs) {
				r.blobs[secondCommit+strings.TrimPrefix(name, firstCommit)] = body
			}
			var landed, change, both string
			for _, name := range []string{m, n, keep} {
				if body, ok := c.landed[name]; ok {
					r.blobs[secondCommit+":"+name] = body
					r.write(name, body)
					landed += "M\x00" + name + "\x00"
				}
				if body, ok := c.change[name]; ok {
					r.write(name, body)
					change += "M\x00" + name + "\x00"
				}
				if now, err := os.ReadFile(filepath.Join(r.root, filepath.FromSlash(name))); err != nil || string(now) != r.blobs[firstCommit+":"+name] {
					both += "M\x00" + name + "\x00"
				}
			}
			r.diffs = map[string]string{firstCommit: both, secondCommit: change, firstCommit + " " + secondCommit: landed}
			r.commits, r.history = append(r.commits, secondCommit), []string{firstCommit, secondCommit}
			r.ancestors = append(r.ancestors, firstCommit+" "+secondCommit, secondCommit+" trunk")
			p, _ := r.plan("-module", "libs/n", "-map", file, "-trunk", "trunk", "-base", secondCommit)
			if p.Mode != c.mode {
				t.Fatalf("mode = %s (%q), want %s", p.Mode, p.Full, c.mode)
			}
			switch {
			case c.mode == testimpact.ModeFull && !strings.HasPrefix(strings.Join(p.Full, "\n"), c.said):
				t.Errorf("every test runs for %q, want %q", p.Full, c.said)
			case c.mode == testimpact.ModePicked && (!slices.Equal(names(p.Picks), []string{"TestN"}) || p.Picks[0].Reason != c.said || p.Picks[0].More != 0):
				t.Errorf("picked %+v, want TestN for %q alone", p.Picks, c.said)
			}
			asked := 0
			for _, call := range r.calls {
				if strings.Contains(call, " go list -m ") {
					asked++
				}
			}
			if asked != c.asked {
				t.Errorf("the go command was asked for the versions of %d trees, want %d", asked, c.asked)
			}
		})
	}
}

// A landing's plan that is made again from an older map (levels) is judged by
// the versions the landing moves back too: at every level it picks TestG,
// whose binary links the module, so sometimes=function leaves out nothing, and
// the landing is no exposure of it.
func TestALandingPlannedAgainPicksWhatLinksAVersionItMovesBack(t *testing.T) {
	t.Parallel()
	r := newFullRun(t, shadowNarrows)
	replannable(r)
	r.before.SetLinked(map[string][]string{"e2e/a": {"example.com/driver/pq"}})
	// The document landed before too, and stays.
	const file, stays = "e2e/go.mod", "docs/plan.md"
	c, base := r.clone, landingOne+"^"
	c.tracked += file + "\x00go.work\x00" + stays + "\x00"
	c.blobs[firstCommit+":"+stays], c.blobs[base+":"+stays], c.blobs[landingOne+":"+stays] = "a", "b", "b"
	for commit, version := range map[string]string{firstCommit: "v1.0.0", base: "v1.3.0", landingOne: "v1.0.0"} {
		c.blobs[commit+":go.work"] = c.blobs[landingOne+":go.work"]
		c.blobs[commit+":"+file] = "module " + fixturePrefix + "e2e\n\ngo 1.27\n\nrequire example.com/driver " + version + "\n"
	}
	c.diffs[firstCommit+" "+base] = "M\x00" + file + "\x00M\x00" + stays + "\x00"
	c.diffs[base+" "+landingOne] = "M\x00" + file + "\x00M\x00libs/p/p.go\x00"
	printed, data, err := r.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
	if err != nil {
		t.Fatalf("levels: %v\n%s", err, printed)
	}
	if got := readLevelFile(t, data).Levels["e2e"][testimpact.RuleSometimes].Exposures; !reflect.DeepEqual(got, []testimpact.LevelExposure{{Landing: landingTwo}}) {
		t.Errorf("sometimes has the exposures %+v, want that of the landing after alone\n%s", got, printed)
	}
}

// Another run of the change may answer for a file marked once, such as the pin
// of a tool. It does not where the workspace is built with that module: what it
// requires decides the versions of every test binary.
func TestAPinLeftToALaterRunCountsWhereTheWorkspaceIsBuiltWithTheModule(t *testing.T) {
	t.Parallel()
	const pin, takes = "tools/pins/sqlc/go.mod", "\nreplace example.com/sqlc => "
	for name, c := range map[string]struct {
		// replace is what file says beside what every case has, and link a
		// symbolic link of the working tree to its target.
		file, replace string
		link, target  string
		counts        bool
	}{
		"nothing takes it in":            {file: "go.work"},
		"another module is taken in":     {file: "go.work", replace: takes + "./libs/m\n"},
		"the workspace file takes it in": {file: "go.work", replace: takes + "./tools/pins/sqlc\n", counts: true},
		"a module of the workspace does": {file: "libs/m/go.mod", replace: takes + "../../tools/pins/sqlc\n", counts: true},
		"an absolute path may":           {file: "libs/m/go.mod", replace: takes + "/src/repo/tools/pins/sqlc\n", counts: true},
		"a link to its directory does":   {file: "go.work", replace: takes + "./third/sqlc\n", link: "third", target: "tools/pins", counts: true},
		"a link to its go.mod does":      {file: "go.work", replace: takes + "./third\n", link: "third/go.mod", target: "../tools/pins/sqlc/go.mod", counts: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, file := buildClone(t)
			r.config = filepath.Join(t.TempDir(), "once.testimpact.yaml")
			if err := os.WriteFile(r.config, []byte(fixtureConfigText+"fullRun:\n  - {path: tools/pins/, why: \"a pinned tool\", once: true}\n"), 0o600); err != nil {
				t.Fatalf("write the config: %v", err)
			}
			r.blobs[firstCommit+":"+c.file] += c.replace
			r.write(c.file, r.blobs[firstCommit+":"+c.file])
			if c.link != "" {
				at := filepath.Join(r.root, c.link)
				if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
					t.Fatalf("make the link's directory: %v", err)
				}
				if err := os.Symlink(c.target, at); err != nil {
					t.Fatalf("make the link: %v", err)
				}
				if _, err := os.Stat(at); err != nil {
					t.Fatalf("the link leads nowhere: %v", err)
				}
			}
			r.write(pin, strings.Replace(r.blobs[firstCommit+":"+pin], "v1.30.0", "v1.31.0", 1))
			r.changed = "M\x00" + pin + "\x00"
			mode, full := testimpact.ModeEmpty, []string(nil)
			if c.counts {
				mode, full = testimpact.ModeFull, []string{pin + " changed: tools/pins/sqlc is no module of the workspace file: it is built with versions of its own"}
			}
			if p, _ := r.plan("-module", "libs/n", "-map", file, "-trunk", "trunk", "-base", firstCommit, "-full-later"); p.Mode != mode || !slices.Equal(p.Full, full) {
				t.Errorf("plan = %s %q, want %s %q", p.Mode, p.Full, mode, full)
			}
		})
	}
}

// Without a change to a module file the versions are not asked for.
func TestPlanResolvesNoVersionsForAChangeWithoutModuleFiles(t *testing.T) {
	t.Parallel()
	r, file := buildClone(t)
	r.write("libs/n/x/x_test.go", "package x\n\nfunc TestN(t *testing.T) { t.Log() }\n")
	r.changed = "M\x00libs/n/x/x_test.go\x00"
	if p, _ := r.plan("-module", "libs/n", "-map", file); !slices.Equal(names(p.Picks), []string{"TestN"}) {
		t.Errorf("plan = %s %q, want TestN", p.Mode, names(p.Picks))
	}
	if slices.ContainsFunc(r.calls, func(call string) bool { return strings.HasPrefix(call, "env ") }) {
		t.Errorf("the versions were resolved for a change without module files: %q", r.calls)
	}
}

// A map without link lists cannot clear a binary: with a version moved,
// every test runs.
func TestAMovedVersionPicksEveryTestOfAMapWithoutLinkLists(t *testing.T) {
	t.Parallel()
	r, _ := buildClone(t)
	m := testimpact.Build(firstCommit, "libs/n", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "libs/n/x", Name: "TestN", Passed: true}},
		{Test: testimpact.Test{Package: "libs/n/y", Name: "TestPlain", Passed: true}},
	}, map[string]testimpact.Package{"libs/n/x": {}, "libs/n/y": {}})
	r.write("libs/m/go.mod", strings.Replace(modOfM, "v1.0.0", "v1.3.0", 1))
	r.changed = "M\x00libs/m/go.mod\x00"
	if p, _ := r.plan("-module", "libs/n", "-map", r.writeMap("bare", m)); !slices.Equal(names(p.Picks), []string{"TestN", "TestPlain"}) {
		t.Errorf("plan = %s %q, want both tests: the map does not say what their binaries link", p.Mode, names(p.Picks))
	}
}

// The command that judges a change is built from the tree under test
// (go run): when a module it links moved, it is the changed thing judging
// itself, and every test runs.
func TestAMovedModuleTheSelectorLinksRunsEveryTest(t *testing.T) {
	t.Parallel()
	r, file := buildClone(t)
	r.links = []string{"example.com/driver"}
	r.write("libs/m/go.mod", strings.Replace(modOfM, "v1.0.0", "v1.3.0", 1))
	r.changed = "M\x00libs/m/go.mod\x00"
	p, _ := r.plan("-module", "libs/n", "-map", file)
	if p.Mode != testimpact.ModeFull || !strings.Contains(strings.Join(p.Full, "\n"), "the selector itself is built with example.com/driver") {
		t.Errorf("plan = %s %q, want every test: the selector links the module that moved", p.Mode, p.Full)
	}
	// A binary that cannot say what it is built with cannot be cleared:
	// a module file changed, so every test runs, whatever moved.
	blind, file := buildClone(t)
	blind.blind = true
	blind.write("libs/m/go.mod", modOfM+"\nrequire example.com/repo/libs/n v0.0.0\n\nreplace example.com/repo/libs/n => ../n\n")
	blind.changed = "M\x00libs/m/go.mod\x00"
	if p, _ := blind.plan("-module", "libs/n", "-map", file); p.Mode != testimpact.ModeFull || !strings.Contains(strings.Join(p.Full, "\n"), "the selector cannot read what it is built with") {
		t.Errorf("plan = %s %q, want every test: the selector cannot read what it is built with", p.Mode, p.Full)
	}
	// What the command links is read from the binary itself; the test's
	// binary is built with the command's packages.
	if own, ok := ownModules(); !ok || !slices.Contains(own, "golang.org/x/mod") {
		t.Errorf("the binary says it is built with %q, want golang.org/x/mod among them", own)
	}
}

// fileProxy writes a proxy of files that has these modules, the go.mod of each
// by "<path>@<version>". It returns the proxy as GOPROXY names it, and the lines
// that a go.sum has for the files.
func fileProxy(t *testing.T, modules map[string]string) (proxy, sums string) {
	t.Helper()
	root := t.TempDir()
	for module, mod := range modules {
		name, version, _ := strings.Cut(module, "@")
		dir := filepath.Join(root, filepath.FromSlash(name), "@v")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("make the proxy: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, version+".mod"), []byte(mod), 0o600); err != nil {
			t.Fatalf("write the proxy: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, version+".info"), []byte(`{"Version":"`+version+`","Time":"2026-01-01T00:00:00Z"}`), 0o600); err != nil {
			t.Fatalf("write the proxy: %v", err)
		}
		sum, err := dirhash.Hash1([]string{"go.mod"}, func(string) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(mod)), nil })
		if err != nil {
			t.Fatalf("sum the module file: %v", err)
		}
		sums += name + " " + version + "/go.mod " + sum + "\n"
	}
	return "file://" + filepath.ToSlash(root), sums
}

// The go command itself, not the stand-in: a workspace of two modules that
// require one module at different versions, served by a file proxy the
// test writes, into a module cache of its own. The go command answers with
// the higher version for the workspace, whichever module asks for it.
func TestTheGoCommandResolvesAWorkspaceToTheHighestVersion(t *testing.T) {
	t.Parallel()
	const dep = "module example.com/dep\n\ngo 1.24\n"
	proxy, sums := fileProxy(t, map[string]string{"example.com/dep@v1.0.0": dep, "example.com/dep@v1.1.0": dep, "example.com/dep@v1.2.0": dep})
	files := func(a, b string) map[string][]byte {
		return map[string][]byte{
			"go.work":  []byte("go 1.24\n\nuse (\n\t./a\n\t./b\n)\n"),
			"a/go.mod": []byte("module example.com/a\n\ngo 1.24\n\nrequire example.com/dep " + a + "\n"),
			"a/go.sum": []byte(sums),
			"b/go.mod": []byte("module example.com/b\n\ngo 1.24\n\nrequire example.com/dep " + b + "\n"),
			"b/go.sum": []byte(sums),
		}
	}
	programs := &system{}
	defer programs.close()
	// -modcacherw: the test's directory can be removed afterwards.
	env := append(slices.Clone(offline), "GOPROXY="+proxy, "GOMODCACHE="+t.TempDir(), "GOFLAGS=-modcacherw", "GOSUMDB=off")
	for _, c := range []struct{ a, b, want string }{
		{"v1.0.0", "v1.1.0", "v1.1.0"},
		// a raises it over b's: b does not require a, and is built with
		// a's version all the same.
		{"v1.2.0", "v1.1.0", "v1.2.0"},
		{"v1.0.0", "v1.0.0", "v1.0.0"},
	} {
		got, err := listModules(context.Background(), programs, files(c.a, c.b), env)
		if err != nil {
			t.Fatalf("resolve a at %s, b at %s: %v", c.a, c.b, err)
		}
		if !got["example.com/a"].main || !got["example.com/b"].main || got["example.com/dep"] != (resolved{version: c.want}) || len(got) != 3 {
			t.Errorf("a at %s, b at %s: the go command answers %+v, want example.com/dep at %s for the workspace", c.a, c.b, got, c.want)
		}
	}
	// Without the network and without the module in the cache it says so.
	if _, err := listModules(context.Background(), programs, files("v1.2.0", "v1.1.0"), append(slices.Clone(offline), "GOMODCACHE="+t.TempDir(), "GOFLAGS=-modcacherw")); err == nil {
		t.Errorf("an empty module cache with the network off resolved")
	}
}

// The go command itself again, with the settings of a job on a machine that has
// not fetched a module of the workspace, nor the one that this needs: it is
// asked with the job's own proxy, a folder here, and says what it says without
// the network on a machine that has both. Where the job's proxy does not give
// them either, or there is none, both answers are why.
func TestAModuleThatTheMachineLacksComesThroughTheJobsProxy(t *testing.T) {
	t.Parallel()
	proxy, sums := fileProxy(t, map[string]string{
		"example.com/dep@v1.0.0":  "module example.com/dep\n\ngo 1.24\n\nrequire example.com/deep v1.0.0\n",
		"example.com/deep@v1.0.0": "module example.com/deep\n\ngo 1.24\n",
	})
	files := map[string][]byte{
		"go.work":  []byte("go 1.24\n\nuse ./a\n"),
		"a/go.mod": []byte("module example.com/a\n\ngo 1.24\n\nrequire example.com/dep v1.0.0\n"),
		"a/go.sum": []byte(sums),
	}
	want := map[string]resolved{"example.com/a": {main: true}, "example.com/dep": {version: "v1.0.0"}, "example.com/deep": {version: "v1.0.0"}}
	// What go env -w wrote: a proxy, and a flag that no workspace takes.
	settings := filepath.Join(t.TempDir(), "env")
	if err := os.WriteFile(settings, []byte("GOPROXY="+proxy+"\nGOFLAGS=-mod=mod\n"), 0o600); err != nil {
		t.Fatalf("write the settings: %v", err)
	}
	// It takes the question, and never answers.
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = silent.Close() })
	const off = "go: example.com/dep@v1.0.0: module lookup disabled by GOPROXY=off"
	for name, c := range map[string]struct {
		env   []string // the job's settings
		limit time.Duration
		why   string // what is said of the job's own proxy, "" where that has them
	}{
		"a proxy":                      {env: []string{"GOPROXY=" + proxy, "GOFLAGS=-modcacherw"}, limit: time.Minute},
		"a proxy that go env -w names": {env: []string{"GOPROXY=", "GOFLAGS=", "GOENV=" + settings}, limit: time.Minute},
		"a proxy that lacks them":      {env: []string{"GOPROXY=" + proxy + "/none"}, limit: time.Minute, why: "go: example.com/dep@v1.0.0: reading " + proxy + "/none/example.com/dep/@v/v1.0.0.mod: "},
		"a proxy that never answers":   {env: []string{"GOPROXY=http://" + silent.Addr().String()}, limit: 300 * time.Millisecond, why: "no answer within 300ms"},
		"no proxy at all":              {env: []string{"GOPROXY=off"}, limit: time.Minute, why: off},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cache, started := t.TempDir(), &system{}
			t.Cleanup(started.close)
			job := cacheHolePrograms{system: started, env: append([]string{"GOSUMDB=off", "GOMODCACHE=" + cache}, c.env...)}
			got, why := resolveFiles(t.Context(), job, files, c.limit)
			if c.why != "" {
				first, second, both := strings.Cut(why, "), nor with the job's own GOPROXY (")
				if got != nil || !both || !strings.HasPrefix(first, "without the network (") || !strings.Contains(first, off) || !strings.Contains(second, c.why) {
					t.Errorf("resolved %v, and says %q, want no versions, for %q and then for %q", got, why, off, c.why)
				}
				return
			}
			if why != "" || !maps.Equal(got, want) {
				t.Fatalf("resolved %v (%s), want %v", got, why, want)
			}
			// What was fetched stays, and is enough without the network.
			if got, err := listModules(t.Context(), job, files, offline); err != nil || !maps.Equal(got, want) {
				t.Errorf("without the network then: %v (%v), want %v", got, err, want)
			}
			// A build fetches no .info file, and this question needs one.
			if err := os.Remove(filepath.Join(cache, "cache", "download", "example.com", "deep", "@v", "v1.0.0.info")); err != nil {
				t.Fatalf("leave what a build fetches: %v", err)
			}
			if got, err := listModules(t.Context(), job, files, offline); err == nil {
				t.Errorf("without the .info file and the network: %v, want no answer", got)
			}
			if got, why := resolveFiles(t.Context(), job, files, c.limit); why != "" || !maps.Equal(got, want) {
				t.Errorf("without the .info file: %v (%s), want %v", got, why, want)
			}
		})
	}
}

// In the go.mod of a workspace's module the go command takes a branch, or a part
// of a version, and asks the proxy what it is today. So the proxy is not asked
// for such a tree: a test may link what it was when the map was recorded.
func TestTheProxyIsNotAskedWhatABranchIsToday(t *testing.T) {
	t.Parallel()
	const dep = "module example.com/dep\n\ngo 1.24\n"
	proxy, _ := fileProxy(t, map[string]string{"example.com/dep@v1.0.0": dep, "example.com/dep@v1.1.0": dep})
	served := filepath.Join(filepath.FromSlash(strings.TrimPrefix(proxy, "file://")), "example.com", "dep", "@v")
	for name, text := range map[string]string{"trunk.info": `{"Version":"v1.1.0","Time":"2026-01-01T00:00:00Z"}`, "list": "v1.0.0\nv1.1.0\n"} {
		if err := os.WriteFile(filepath.Join(served, name), []byte(text), 0o600); err != nil {
			t.Fatalf("write the proxy: %v", err)
		}
	}
	started := &system{}
	defer started.close()
	job := cacheHolePrograms{system: started, env: []string{"GOSUMDB=off", "GOMODCACHE=" + t.TempDir(), "GOPROXY=" + proxy}}
	for name, line := range map[string]string{
		"a branch":              "require example.com/dep trunk\n",
		"a part of a version":   "require example.com/dep v1\n",
		"a branch in a replace": "require example.com/dep v1.0.0\n\nreplace example.com/dep => example.com/dep trunk\n",
	} {
		files := map[string][]byte{
			"go.work":  []byte("go 1.24\n\nuse ./a\n"),
			"a/go.mod": []byte("module example.com/a\n\ngo 1.24\n\n" + line),
		}
		if got, err := listModules(t.Context(), job, files, online); err != nil || !strings.HasSuffix(got["example.com/dep"].version, "v1.1.0") {
			t.Errorf("%s: with the proxy the go command answers %v (%v), want what it is today: else there is nothing to refuse", name, got, err)
		}
		if got, why := resolveFiles(t.Context(), job, files, time.Minute); got != nil || !strings.Contains(why, ", and the job's own GOPROXY is not asked: a/go.mod ") {
			t.Errorf("%s: resolved %v (%s), want no versions, and the proxy not asked", name, got, why)
		}
	}
}

// What the go command printed stands on one line in the reason: what a line
// goes on with, nothing twice, and no more than three things.
func TestTheGoCommandsWordsStandOnOneLine(t *testing.T) {
	t.Parallel()
	const lacks = ": module lookup disabled by GOPROXY=off"
	for name, c := range map[string]struct{ said, want string }{
		"one module that needs another": {"go: example.com/a@v1.0.0 requires\n\texample.com/b@v1.0.0 requires\n\texample.com/c@v1.0.0" + lacks, "go: example.com/a@v1.0.0 requires example.com/b@v1.0.0 requires example.com/c@v1.0.0" + lacks},
		"the same of three modules":     {"go: module lookup disabled\ngo: module lookup disabled\ngo: module lookup disabled", "go: module lookup disabled"},
		"three things":                  {"go: a" + lacks + "\ngo: b" + lacks + "\ngo: c" + lacks, "go: a" + lacks + "; go: b" + lacks + "; go: c" + lacks},
		"five things":                   {"go: a" + lacks + "\ngo: b" + lacks + "\ngo: c" + lacks + "\ngo: d" + lacks + "\ngo: e" + lacks, "go: a" + lacks + "; go: b" + lacks + "; go: c" + lacks + "; and 2 more"},
	} {
		// As system.output wraps what a program printed, and listModules that.
		err := fail.Wrap(fail.Wrap(errors.New("exit status 1"), codeProgram, "env: "+c.said), codeProgram, "go list -m all")
		if got := printed(err); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if got := printed(fail.New(codeProgram, "go list -m all answered nothing")); !strings.HasSuffix(got, "go list -m all answered nothing") {
		t.Errorf("an answer that is none: %q, want what is said of it", got)
	}
}
