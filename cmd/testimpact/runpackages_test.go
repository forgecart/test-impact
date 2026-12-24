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
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// threePackagePlan writes a picked plan of the module services/hello whose
// picks are in three packages: two that share a go test call, and one in a
// call of its own. It returns the workspace and the plan's file.
func threePackagePlan(t *testing.T) (root, planFile string) {
	t.Helper()
	root = t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.work"), []byte("go 1.24\n\nuse ./services/hello\n"), 0o600); err != nil {
		t.Fatalf("write go.work: %v", err)
	}
	data, err := json.Marshal(testimpact.Plan{Module: "services/hello", Mode: testimpact.ModePicked, Runs: []testimpact.Run{
		{Packages: []string{"./", "./greet"}, Pattern: "^(TestGreeting|TestHello)$"},
		{Packages: []string{"./store"}, Pattern: "^(TestGreeting)$"},
	}})
	if err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	planFile = filepath.Join(root, "plan.json")
	if err := os.WriteFile(planFile, data, 0o600); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	return root, planFile
}

// TestRunPackagesRunsOnlyTheListedPackages holds run -packages to its rule:
// only the go test calls of the listed package directories run, each with
// only those of its packages and its pattern as the plan has it; without
// the flag every call of the plan runs as before; -count is passed on.
func TestRunPackagesRunsOnlyTheListedPackages(t *testing.T) {
	t.Parallel()
	root, planFile := threePackagePlan(t)
	whole := "testimpact: services/hello: go test -count=1 -run '^(TestGreeting|TestHello)$' ./ ./greet\n" +
		"testimpact: services/hello: go test -count=1 -run '^(TestGreeting)$' ./store\n"
	for _, c := range []struct {
		name  string
		flags []string
		want  string
	}{
		{"no -packages", nil, whole},
		{"every package", []string{"-packages", "services/hello,services/hello/greet,services/hello/store"}, whole},
		{"one package of three", []string{"-packages", "services/hello/store"}, "testimpact: services/hello: go test -count=1 -run '^(TestGreeting)$' ./store\n"},
		{"one package of a shared call", []string{"-packages", "services/hello/greet"}, "testimpact: services/hello: go test -count=1 -run '^(TestGreeting|TestHello)$' ./greet\n"},
		{"the module's own package", []string{"-packages=services/hello"}, "testimpact: services/hello: go test -count=1 -run '^(TestGreeting|TestHello)$' ./\n"},
		{"cleaned and named twice", []string{"-packages", "services/hello/store/,./services/hello/store"}, "testimpact: services/hello: go test -count=1 -run '^(TestGreeting)$' ./store\n"},
		{"with -count", []string{"-count", "5", "-packages", "services/hello/store"}, "testimpact: services/hello: go test -count=5 -run '^(TestGreeting)$' ./store\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var stdout bytes.Buffer
			args := append(append([]string{"run", "-n"}, c.flags...), "-root", root, "-plan", planFile)
			if err := run(context.Background(), args, os.Getenv, nil, &stdout, io.Discard); err != nil {
				t.Fatalf("run %q: %v", args, err)
			}
			if got := stdout.String(); got != c.want {
				t.Errorf("run %q printed %q, want %q", args, got, c.want)
			}
		})
	}
}

// TestRunPackagesRefusesAPackageThePlanDoesNotTest: a listed package the plan
// picks no test in (a typo, a directory relative to the module, a package
// without picks) is a usage error that names it and the plan's packages,
// and nothing is printed or run; so is an empty -packages.
func TestRunPackagesRefusesAPackageThePlanDoesNotTest(t *testing.T) {
	t.Parallel()
	root, planFile := threePackagePlan(t)
	const known = "the plan's are services/hello, services/hello/greet, services/hello/store"
	for _, c := range []struct {
		name, value string
		words       []string
	}{
		{"unknown", "services/hello/storage", []string{`"services/hello/storage", a package the plan picks no test in`, known}},
		{"relative to the module", "store", []string{`"store", a package the plan picks no test in`, known}},
		{"one of two unknown", "services/hello/store,services/other", []string{`"services/other", a package the plan picks no test in`, known}},
		{"empty", "", []string{"names an empty package"}},
		{"an empty entry", "services/hello/store,", []string{"names an empty package"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var stdout bytes.Buffer
			args := []string{"run", "-packages", c.value, "-root", root, "-plan", planFile}
			// Not -n: a refusal runs nothing (no programs to run it with).
			err := command(t.Context(), args, world{getenv: os.Getenv}, &stdout, io.Discard)
			if !fail.Has(err, entry.CodeUsage) {
				t.Fatalf("run %q: %v, want %s", args, err, entry.CodeUsage)
			}
			for _, words := range c.words {
				if !strings.Contains(err.Error(), words) {
					t.Errorf("run %q refused with %q; want the words %q", args, err, words)
				}
			}
			if stdout.Len() != 0 {
				t.Errorf("run %q printed %q before its refusal; want nothing", args, stdout.String())
			}
		})
	}
}

// startedCalls are the programs a run started, each its directory and its
// command line; it runs none of them.
type startedCalls struct{ calls []string }

func (s *startedCalls) output(context.Context, string, bool, string, ...string) ([]byte, error) {
	return nil, nil
}

func (s *startedCalls) stream(_ context.Context, dir string, _, _ io.Writer, name string, args ...string) error {
	s.calls = append(s.calls, filepath.ToSlash(dir)+": "+name+" "+shellLine(args))
	return nil
}

func (s *startedCalls) blob(context.Context, string, string, string) ([]byte, error) {
	return nil, nil
}

// TestRunPackagesStartsOnlyTheListedCalls: what run starts with -packages is
// the go test calls -n prints, in the module's directory, and nothing else;
// GOFLAGS is not read or changed, so the go command takes it from the
// environment as it would without testimpact.
func TestRunPackagesStartsOnlyTheListedCalls(t *testing.T) {
	t.Parallel()
	root, planFile := threePackagePlan(t)
	started := &startedCalls{}
	var stdout bytes.Buffer
	args := []string{"run", "-count", "5", "-packages", "services/hello/greet", "-root", root, "-plan", planFile}
	if err := command(t.Context(), args, world{getenv: func(string) string { return "" }, programs: started}, &stdout, io.Discard); err != nil {
		t.Fatalf("run %q: %v", args, err)
	}
	want := filepath.ToSlash(filepath.Join(root, "services", "hello")) + ": go test -count=5 -run '^(TestGreeting|TestHello)$' ./greet"
	if len(started.calls) != 1 || started.calls[0] != want {
		t.Errorf("run %q started %q, want only %q", args, started.calls, want)
	}
}
