// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/forgecart/test-impact/internal/clock"
	"github.com/forgecart/test-impact/internal/fail"
)

// Through a real named pipe: what a process writes into the pipe, opened
// as a test binary opens its profile's file, is in the file when the
// carrying has ended, and the pipe is gone.
func TestTheProfileOfATestGoesThroughANamedPipe(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	to := filepath.Join(dir, profileFileName)
	c, ok := startCarrying(dir, to, func() {})
	if !ok {
		t.Fatalf("no pipe could be made in %s", dir)
	}
	if want := filepath.Join(dir, pipeFileName); c.pipe != want {
		t.Errorf("the pipe is %s, want %s", c.pipe, want)
	}
	// 200000 bytes: more than a pipe holds at one time, so the writing
	// goes on only while the carrying reads.
	line := "example.com/repo/e2e/lib/lib.go:3.14,3.25 1 1\n"
	wrote := "mode: set\n" + strings.Repeat(line, 3448)
	binary, err := os.Create(c.pipe)
	if err != nil {
		t.Fatalf("open the pipe as a binary opens its profile: %v", err)
	}
	if _, err := io.WriteString(binary, wrote); err != nil {
		t.Fatalf("write the profile: %v", err)
	}
	if err := binary.Close(); err != nil {
		t.Fatalf("close the profile: %v", err)
	}
	if err := c.end(clock.NewFake(theDay), time.Minute); err != nil {
		t.Fatalf("the carrying ended with %v", err)
	}
	if got, err := os.ReadFile(to); err != nil || string(got) != wrote {
		t.Errorf("the file holds %d bytes (%v), want the %d written, the same", len(got), err, len(wrote))
	}
	if _, err := os.Stat(c.pipe); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the pipe %s is still there (%v), want it removed", c.pipe, err)
	}
	if _, ok := startCarrying("", to, func() {}); ok {
		t.Errorf("a pipe was made without a directory of the test's own, want none")
	}
}

// A process that outlives its test and holds the pipe open keeps the end
// of the profile from coming: after the wait the carrying ends without it
// and says that the profile was cut short.
func TestAPipeHeldOpenAfterTheTestEndsTheCarryingAfterItsWait(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	c, ok := startCarrying(dir, filepath.Join(dir, profileFileName), func() {})
	if !ok {
		t.Fatalf("no pipe could be made in %s", dir)
	}
	left, err := os.OpenFile(c.pipe, os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open the pipe: %v", err)
	}
	defer func() { _ = left.Close() }()
	if _, err := io.WriteString(left, "mode: set\n"); err != nil {
		t.Fatalf("write to the pipe: %v", err)
	}
	fake := clock.NewFake(theDay)
	var ended sync.WaitGroup
	var got error
	ended.Go(func() { got = c.end(fake, 30*time.Second) })
	if err := fake.WaitForWaiters(t.Context(), 1); err != nil {
		t.Fatalf("the carrying did not come to wait for the pipe's end: %v", err)
	}
	fake.Advance(30 * time.Second)
	ended.Wait()
	if !fail.Has(got, codeProgram) {
		t.Errorf("the carrying of a pipe that stayed open ended with %v, want %s", got, codeProgram)
	}
}
