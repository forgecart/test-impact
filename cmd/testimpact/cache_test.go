// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/fail"
)

// The module the test makes: a workspace of one module, libs/m, whose one
// test, in the package deletion, reads a file of db/ outside the module's
// root, as a test kit reads the roles and migrations under db/ for the
// tests of a module, and fails when that file says "bad".
const (
	cacheHoleTest    = "TestTheFileOutsideTheModuleSaysGood"
	cacheHolePattern = "^(" + cacheHoleTest + ")$"
	cacheHoleFailure = `the file outside the module says "bad"`
)

var cacheHoleFiles = map[string]string{
	"go.work":       "go 1.27\n\nuse ./libs/m\n",
	"libs/m/go.mod": "module example.com/m\n\ngo 1.27\n",
	"libs/m/deletion/deletion_test.go": `package deletion

import (
	"os"
	"testing"
)

func ` + cacheHoleTest + `(t *testing.T) {
	data, err := os.ReadFile("../../../db/verdict.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) == "bad" {
		t.Fatal(` + "`" + cacheHoleFailure + "`" + `)
	}
}
`,
	"db/verdict.txt": "good",
}

// cacheHolePrograms starts the system's programs with the test's own
// settings of the go command before each one's name, through env: the very
// way testimpact run starts go test (system.stream), in a world of the
// test's own.
type cacheHolePrograms struct {
	system *system
	env    []string
}

func (p cacheHolePrograms) output(ctx context.Context, dir string, both bool, name string, args ...string) ([]byte, error) {
	return p.system.output(ctx, dir, both, "env", p.line(name, args)...)
}

func (p cacheHolePrograms) stream(ctx context.Context, dir string, stdout, stderr io.Writer, name string, args ...string) error {
	return p.system.stream(ctx, dir, stdout, stderr, "env", p.line(name, args)...)
}

func (p cacheHolePrograms) blob(ctx context.Context, root, rev, file string) ([]byte, error) {
	return p.system.blob(ctx, root, rev, file)
}

func (p cacheHolePrograms) line(name string, args []string) []string {
	return append(append(slices.Clone(p.env), name), args...)
}

// TestAChangeOutsideTheModuleFailsItsPickedTest shows the hole in Go's test
// cache that run's -count closes, and its cure, on a module made for the
// test. Go's test cache keys a result by the test's binary, its arguments,
// the environment it read and the files it opened under its own module's
// root, and leaves out a file outside that root: with the cache warm from a
// passing run and the file outside the module changed to "bad", go test with
// the same pattern and no count still answers "ok ... (cached)" (the hole:
// tests that a new migration outside their module broke are answered so).
// testimpact run of a picked plan with that test runs it, and fails with the
// test's own failure.
//
// The go command runs as buildlist_test.go runs it: in the test's
// directory, with the network off (GOPROXY=off), no settings or flags of the
// caller's (GOENV=off, GOFLAGS empty: a CI's own GOFLAGS may hold -count=1),
// this workspace's file, no other toolchain fetched and a module cache of
// the test's own. Its build cache is the caller's (go env GOCACHE), so that
// the standard library it builds the test with is compiled once for every
// run of the test, not again in each (many seconds of CPU in a cache of its
// own). The warm result is still this test's: without -trimpath the go
// command keys a package by its directory, and the module lies in a new
// t.TempDir, so the run that warms the cache is a run of the test, which its
// first assertion holds.
func TestAChangeOutsideTheModuleFailsItsPickedTest(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	ws := filepath.Join(dir, "ws")
	for name, text := range cacheHoleFiles {
		file := filepath.Join(ws, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatalf("write the module: %v", err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatalf("write the module: %v", err)
		}
	}
	started := &system{}
	defer started.close()
	out, err := started.output(t.Context(), dir, false, "go", "env", "GOCACHE")
	if err != nil {
		t.Fatalf("ask the go command for its build cache: %v", err)
	}
	cache := strings.TrimSpace(string(out))
	if cache == "" || cache == "off" {
		cache = filepath.Join(dir, "gocache")
	}
	programs := cacheHolePrograms{system: started, env: []string{
		"GOENV=off", "GOPROXY=off", "GOFLAGS=", "GOTOOLCHAIN=local", "CGO_ENABLED=0",
		"GOWORK=" + filepath.Join(ws, "go.work"),
		"GOCACHE=" + cache,
		"GOMODCACHE=" + filepath.Join(dir, "gomodcache"),
	}}
	module := filepath.Join(ws, "libs", "m")
	plain := func(step string) string {
		t.Helper()
		out, err := programs.output(t.Context(), module, true, "go", "test", "-run", cacheHolePattern, "./deletion")
		if err != nil {
			t.Fatalf("%s: go test -run %s ./deletion: %v\n%s", step, cacheHolePattern, err, out)
		}
		return string(out)
	}

	// The cache warm from a passing run.
	if got := plain("the run that warms the cache"); !strings.HasPrefix(got, "ok") || strings.Contains(got, "(cached)") {
		t.Fatalf("the run that warms the cache printed %q; want ok, from a run of the test", got)
	}

	// The file outside the module changed: the hole.
	if err := os.WriteFile(filepath.Join(ws, "db", "verdict.txt"), []byte("bad"), 0o600); err != nil {
		t.Fatalf("change the file outside the module: %v", err)
	}
	if got := plain("the run after the change"); !strings.HasPrefix(got, "ok") || !strings.Contains(got, "(cached)") {
		t.Errorf("go test with the same pattern and no count, after the file outside the module changed, printed %q; want ok and (cached), Go's test cache answering a tree whose file outside the module changed. "+
			"A run of the test here says a Go release closed the hole (the go command now keys a file outside the module's root): re-check this test, and this half with it", got)
	}

	// The cure: the picked plan runs the test.
	data, err := json.Marshal(testimpact.Plan{Module: "libs/m", Mode: testimpact.ModePicked, Runs: []testimpact.Run{
		{Packages: []string{"./deletion"}, Pattern: cacheHolePattern},
	}})
	if err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	planFile := filepath.Join(dir, "picked.json")
	if err := os.WriteFile(planFile, data, 0o600); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	var stdout, stderr bytes.Buffer
	err = command(t.Context(), []string{"run", "-root", ws, "-plan", planFile}, world{getenv: os.Getenv, programs: programs}, &stdout, &stderr)
	if !fail.Has(err, codeFailed) {
		t.Errorf("testimpact run of the picked plan after the change: %v, want %s; it printed %q and %q", err, codeFailed, stdout.String(), stderr.String())
	}
	for _, want := range []string{
		"testimpact: libs/m: go test -count=1 -run '" + cacheHolePattern + "' ./deletion\n",
		"--- FAIL: " + cacheHoleTest + " ",
		cacheHoleFailure,
		"FAIL\texample.com/m/deletion\t",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("testimpact run of the picked plan after the change printed %q; want %q in it, the test's own failure", stdout.String(), want)
		}
	}
	if strings.Contains(stdout.String(), "(cached)") {
		t.Errorf("testimpact run of the picked plan after the change printed %q; want no (cached)", stdout.String())
	}
}
