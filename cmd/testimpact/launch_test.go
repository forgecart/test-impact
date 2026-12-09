// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// The launcher is this command with the report's file, the binary and the
// binary's arguments after the word launch, in that order: the launcher
// starts what follows the report as it stands.
func TestTheLauncherIsStartedWithTheReportThenTheBinaryAndItsArguments(t *testing.T) {
	t.Parallel()
	got := launchArgs("/scratch/lanes/2/launched.json", "/scratch/package.test", []string{"-test.run", "^TestA$", "-test.v"})
	want := []string{"launch", "/scratch/lanes/2/launched.json", "/scratch/package.test", "-test.run", "^TestA$", "-test.v"}
	if !slices.Equal(got, want) {
		t.Errorf("the launcher's arguments = %q, want %q", got, want)
	}
}

// What the launcher writes of a binary is read back as written; a report
// that is missing, cut short or no JSON is no report, never one of zeros.
func TestALaunchersReportIsReadWholeOrNotAtAll(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, launchedFileName)
	if _, ok := readLaunched(file); ok {
		t.Errorf("a report that is not there was read, want none")
	}
	wrote := launched{PeakKiB: 26624, CPUMillis: 815, Failed: true, Killed: true}
	if err := writeLaunched(file, wrote); err != nil {
		t.Fatalf("write the report: %v", err)
	}
	if got, ok := readLaunched(file); !ok || got != wrote {
		t.Errorf("the report read = %+v (%v), want %+v", got, ok, wrote)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Errorf("the directory holds %d files (%v), want the report alone: no part of it stays", len(entries), err)
	}
	for name, body := range map[string]string{"cut short": `{"peakKiB":266`, "no JSON": "signal: killed\n", "empty": ""} {
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatalf("write the report: %v", err)
		}
		if got, ok := readLaunched(file); ok {
			t.Errorf("a report that is %s was read as %+v, want none", name, got)
		}
	}
	if err := writeLaunched(filepath.Join(dir, "none", launchedFileName), wrote); !fail.Has(err, codeProgram) {
		t.Errorf("writing a report into a directory that is not there: %v, want %s", err, codeProgram)
	}
}

// The launcher without a report's file and a binary is a wrong command
// line: it starts nothing.
func TestTheLauncherNeedsItsReportAndABinary(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{nil, {"/scratch/launched.json"}} {
		if err := launch(t.Context(), args, io.Discard); !fail.Has(err, entry.CodeUsage) {
			t.Errorf("launch %q: %v, want %s", args, err, entry.CodeUsage)
		}
	}
}
