// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// otherSystems are the systems besides Linux the module is built for. On
// them every subcommand works but a recording's: record and launch refuse
// (watch_other.go, launch_other.go, system_other.go).
var otherSystems = []struct{ goos, goarch string }{
	{"darwin", "arm64"},
	{"windows", "amd64"},
	{"freebsd", "amd64"},
}

// Every package of the module, its tests included, builds for macOS,
// Windows and FreeBSD: what a recording needs of Linux alone stays in the
// files built for Linux. go vet type-checks each package and its tests for
// the system as the compiler would, without linking a binary; it reads the
// module's requirements from the module cache the test binary was built
// from and fetches nothing (GOPROXY=off).
func TestTheModuleBuildsForSystemsOtherThanLinux(t *testing.T) {
	t.Parallel()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("find the module's root: %v", err)
	}
	for _, system := range otherSystems {
		name := "GOOS=" + system.goos + " GOARCH=" + system.goarch
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			vet := exec.CommandContext(t.Context(), "go", "vet", "./...")
			vet.Dir = root
			vet.Env = append(os.Environ(),
				"GOOS="+system.goos, "GOARCH="+system.goarch,
				"CGO_ENABLED=0", "GOPROXY=off", "GOFLAGS=-mod=readonly", "GOWORK=off", "GOTOOLCHAIN=local")
			if out, err := vet.CombinedOutput(); err != nil {
				t.Errorf("%s: go vet ./... failed (%v), want it to pass:\n%s", name, err, out)
			}
		})
	}
}
