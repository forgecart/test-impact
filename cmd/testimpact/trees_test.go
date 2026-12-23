// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"slices"
	"testing"
)

// countedClone is a clone that counts how often each file of a commit is
// read, by "<rev>:<file>".
type countedClone struct {
	*clone
	read map[string]int
}

func (c countedClone) blob(ctx context.Context, dir, rev, file string) ([]byte, error) {
	c.read[rev+":"+file]++
	return c.clone.blob(ctx, dir, rev, file)
}

// The tree under test may be a commit (plan -head): git lists its files once,
// whichever directories are asked for and however often, and each is read once.
// A git that does not list them is no empty commit.
func TestTheFilesOfACommitAreAskedForOnce(t *testing.T) {
	t.Parallel()
	c := newClone(t)
	c.whole = true
	for file, text := range map[string]string{"libs/p/p.go": "package p\n", "libs/p/p_test.go": "package p_test\n", "libs/q/q.go": "package q\n", "libs/q/deep/d.go": "package deep\n"} {
		c.blobs[secondCommit+":"+file] = text
	}
	// What the commit does not hold is not read from the disk.
	c.write("libs/gone/gone.go", "package gone\n")
	counted := countedClone{clone: c, read: map[string]int{}}
	of := func() *trees {
		return &trees{git: &git{ctx: t.Context(), root: c.root, programs: counted}, root: c.root, head: secondCommit}
	}
	src := of()
	for range 2 {
		for dir, want := range map[string][]string{"libs/p": {"libs/p/p.go"}, "libs/q": {"libs/q/q.go"}, "libs/q/deep": {"libs/q/deep/d.go"}, "libs/gone": nil} {
			if got := src.GoFiles(dir); !slices.Equal(got, want) {
				t.Errorf("the Go files of %s are %q, want %q", dir, got, want)
			}
		}
		for file, want := range map[string]string{"libs/p/p.go": "package p\n", "libs/q/q.go": "package q\n", "libs/gone/gone.go": ""} {
			if got := src.New(file); string(got) != want {
				t.Errorf("%s reads %q, want %q", file, got, want)
			}
		}
	}
	listing := "git ls-tree -r --name-only -z " + secondCommit
	if !slices.Equal(c.calls, []string{listing}) {
		t.Errorf("git was asked %q, want %q alone", c.calls, listing)
	}
	if len(counted.read) != 3 {
		t.Errorf("git was asked for the files %v, want the three asked for", counted.read)
	}
	for file, times := range counted.read {
		if times != 1 {
			t.Errorf("git was asked for %s %d times, want once", file, times)
		}
	}
	if src.git.failed != nil {
		t.Errorf("git gave no answer: %v", src.git.failed)
	}

	c.brokenTree = secondCommit
	if src := of(); src.GoFiles("libs/p") != nil || src.git.failed == nil {
		t.Error("a commit whose files git does not list reads as one without files, and nothing says so")
	}
}
