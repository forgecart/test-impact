// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact/internal/clock"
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

// The one listing of a commit says of each directory what git ls-tree says of
// it: the files in it and the directories beside them, in git's order. So a
// directory named like a source file is among them, as is a submodule, and a
// directory may be asked for by a path that is not clean.
func TestADirectoryOfACommitHoldsWhatGitSaysOfIt(t *testing.T) {
	t.Parallel()
	root, programs := t.TempDir(), &system{clock: clock.System()}
	t.Cleanup(programs.close)
	ask := func(args ...string) string {
		t.Helper()
		out, err := programs.output(t.Context(), root, false, "git", args...)
		if err != nil {
			t.Fatalf("git %s: %v", args[0], err)
		}
		return string(out)
	}
	ask("init", "-q", "--object-format=sha1")
	const some = "1111111111111111111111111111111111111111"
	for _, file := range []string{
		"root.go", "libs/p/p.go", "libs/p/a.go", "libs/p/a/z.go", "libs/p/a-b.go", "libs/p/a0.go", "libs/p/a\tb.go",
		"libs/p/arch.s/readme.txt", "libs/p/chart.go/deep/values.yaml", "libs/p/chart_test.go/x.txt", "libs/q/deep/er/d.go",
	} {
		ask("update-index", "--add", "--cacheinfo", "100644,"+some+","+file)
	}
	ask("update-index", "--add", "--cacheinfo", "160000,"+some+",libs/p/sub.go")
	tree := strings.TrimSpace(ask("write-tree", "--missing-ok"))
	src := &trees{git: &git{ctx: t.Context(), root: root, programs: programs}, root: root, head: tree}
	for _, dir := range []string{
		".", "libs", "libs/p", "libs/p/a", "libs/p/arch.s", "libs/p/chart.go", "libs/p/chart.go/deep", "libs/q", "libs/q/deep", "libs/q/deep/er",
		"libs/none", "libs/p/a.go", "./libs/p", "libs//p", "libs/p/", "libs/q/../p", "", "/libs", "../libs",
	} {
		// Where git refuses the path, there is nothing in it.
		out, err := programs.output(t.Context(), root, false, "git", "ls-tree", "--name-only", "-z", tree, dir+"/")
		if err != nil {
			out = nil
		}
		if got, want := src.Files(dir), splitZero(out); !slices.Equal(got, want) {
			t.Errorf("in %q stand %q, git says %q", dir, got, want)
		}
	}
	if got, want := src.GoFiles("libs/p"), []string{"libs/p/a\tb.go", "libs/p/a-b.go", "libs/p/a.go", "libs/p/a0.go", "libs/p/chart.go", "libs/p/p.go", "libs/p/sub.go"}; !slices.Equal(got, want) {
		t.Errorf("the Go files of libs/p are %q, want %q", got, want)
	}
	if src.git.failed != nil {
		t.Errorf("git gave no answer: %v", src.git.failed)
	}
}
