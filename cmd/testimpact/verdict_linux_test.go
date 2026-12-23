// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/forgecart/test-impact"
)

// How a run again ended is read from what the go command prints, so here the
// go command runs the tests again: one that fails, one that passes, one whose
// process is killed as the system kills one for memory, one that go test's
// limit cuts behind a line it left open, one whose package does not build,
// and one whose package's TestMain ends the process before it begins.
func TestVerdictReadsWhatTheGoCommandPrints(t *testing.T) {
	t.Parallel()
	w := newRealWorkspace(t, map[string]string{
		"go.work":     "go 1.27\n\nuse ./libs\n",
		"libs/go.mod": "module " + fixturePrefix + "libs\n\ngo 1.27\n",
		"libs/a/a_test.go": `package a

import (
	"fmt"
	"os"
	"syscall"
	"testing"
	"time"
)

func TestFails(t *testing.T) { t.Fatal("it fails") }

func TestPasses(t *testing.T) {}

func TestIsKilled(t *testing.T) {
	_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
	time.Sleep(time.Hour)
}

func TestHangs(t *testing.T) {
	fmt.Print("waiting")
	time.Sleep(time.Hour)
}
`,
		"libs/b/b_test.go": "package b\n\nimport \"testing\"\n\nfunc TestIsNotBuilt(t *testing.T) { nothing() }\n",
		"libs/c/c_test.go": "package c\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMain(*testing.M) { os.Exit(1) }\n\nfunc TestNeverBegins(t *testing.T) {}\n",
	})
	plan, err := json.Marshal(testimpact.Plan{Module: reachedLibs, Mode: testimpact.ModeFull})
	if err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	for _, c := range []struct {
		name, goflags string
		want          map[string]string
	}{
		{"without a limit", "", map[string]string{
			"libs/a TestFails": classOwn, "libs/a TestPasses": classFlake, "libs/a TestIsKilled": classUnjudged,
			"libs/b TestIsNotBuilt": classUnjudged, "libs/c TestNeverBegins": classUnjudged,
		}},
		{"with a limit", "-timeout=1s", map[string]string{"libs/a TestHangs": classUnjudged}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			log := ""
			for _, id := range slices.Sorted(maps.Keys(c.want)) {
				pkg, test := id[:len("libs/a")], id[len("libs/a "):]
				log += "--- FAIL: " + test + " (0.01s)\nFAIL\nFAIL\t" + fixturePrefix + pkg + "\t0.010s\n"
			}
			dir := t.TempDir()
			planFile, logFile, out := filepath.Join(dir, "libs.plan.json"), filepath.Join(dir, "test.log"), filepath.Join(dir, "libs.verdict.json")
			for file, body := range map[string][]byte{planFile: plan, logFile: []byte(log)} {
				if err := os.WriteFile(file, body, 0o600); err != nil {
					t.Fatalf("write %s: %v", file, err)
				}
			}
			world := w.world
			programs := world.programs.(cacheHolePrograms)
			programs.env = append(slices.Clone(programs.env), "GOFLAGS="+c.goflags)
			world.programs = programs
			var stdout, stderr bytes.Buffer
			if err := command(t.Context(), []string{"verdict", "-root", w.root, "-plan", planFile, "-log", logFile, "-out", out}, world, &stdout, &stderr); err != nil {
				t.Fatalf("verdict: %v\n%s", err, stderr.String())
			}
			var v verdictFile
			if err := json.Unmarshal(mustRead(t, out), &v); err != nil {
				t.Fatalf("read the verdict: %v", err)
			}
			got := map[string]string{}
			for _, test := range v.Tests {
				got[test.ID] = test.Class
			}
			if !maps.Equal(got, c.want) {
				t.Errorf("the classes = %v, want %v; verdict printed\n%s", got, c.want, stdout.String())
			}
		})
	}
}
