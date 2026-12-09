// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgecart/test-impact/internal/fail"
)

// slowReader hands out what it holds a few bytes at a time and counts what
// was read of it; after its text it ends with ends, the end of a pipe
// where that is nil.
type slowReader struct {
	text string
	read int
	ends error
}

func (r *slowReader) Read(p []byte) (int, error) {
	if r.read == len(r.text) {
		if r.ends != nil {
			return 0, r.ends
		}
		return 0, io.EOF
	}
	n := copy(p[:min(len(p), 7)], r.text[r.read:])
	r.read += n
	return n, nil
}

// What a binary wrote of its profile arrives in the profile's file byte
// for byte, however it was cut into reads; a binary that wrote nothing
// leaves no file, as one that was never told of a pipe.
func TestAProfileIsCarriedWholeToItsFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	const profile = "mode: set\nexample.com/repo/e2e/lib/lib.go:3.14,3.25 1 1\nexample.com/repo/e2e/lib/lib.go:5.14,5.25 1 0\n"
	to := filepath.Join(dir, "profile.out")
	pauses := 0
	if err := carryProfile(&slowReader{text: profile}, to, 64, func() { pauses++ }); err != nil {
		t.Fatalf("carry the profile: %v", err)
	}
	if got, err := os.ReadFile(to); err != nil || string(got) != profile {
		t.Errorf("the file holds %q (%v), want %q", got, err, profile)
	}
	// 102 bytes in reads of 7 from a pipe that holds 64: each of the 15
	// reads found it less than half full, and the reading paused after
	// each to let the binary write on.
	if pauses != 15 {
		t.Errorf("the reading paused %d times, want 15: after every read that found the pipe less than half full", pauses)
	}
	full := &slowReader{text: profile}
	pauses = 0
	if err := carryProfile(full, to, 8, func() { pauses++ }); err != nil {
		t.Fatalf("carry the profile from a pipe that is read full: %v", err)
	}
	// From a pipe that holds 8, every read of 7 finds it more than half
	// full: the reading goes on at once.
	if pauses != 0 {
		t.Errorf("the reading paused %d times on a pipe read full each time, want 0", pauses)
	}
	none := filepath.Join(dir, "none.out")
	if err := carryProfile(&slowReader{}, none, 64, func() {}); err != nil {
		t.Fatalf("carry no profile: %v", err)
	}
	if _, err := os.Stat(none); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a binary that wrote nothing left the file %s (%v), want none", none, err)
	}
}

// A profile that cannot be written, or whose pipe ended otherwise than at
// its end, is reported and never passed off as whole; the pipe is read to
// its end all the same, so that the binary is not left waiting on it.
func TestAProfileThatDoesNotArriveWholeIsReported(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	unwritable := &slowReader{text: strings.Repeat("a line of a profile\n", 50)}
	if err := carryProfile(unwritable, filepath.Join(dir, "no such directory", "profile.out"), 64, func() {}); !fail.Has(err, codeProgram) {
		t.Errorf("a profile whose file cannot be made: %v, want %s", err, codeProgram)
	}
	if unwritable.read != 1000 {
		t.Errorf("of the 1000 bytes the binary wrote %d were read, want all: it must not wait on a full pipe", unwritable.read)
	}
	cut := &slowReader{text: "mode: set\n", ends: os.ErrClosed}
	to := filepath.Join(dir, "cut.out")
	if err := carryProfile(cut, to, 64, func() {}); !fail.Has(err, codeProgram) {
		t.Errorf("a profile whose pipe was closed under the reading: %v, want %s", err, codeProgram)
	}
}
