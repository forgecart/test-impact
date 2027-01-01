// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact/internal/fail"
)

const (
	ada  = "Ada Example <ada@shop.example>"
	tool = "Helper 5 <noreply@helper.example>"
)

// TestALineThatNamesAToolIsFoundAndNoOther holds the forms in which programs
// write themselves into a text, and what may stand there.
func TestALineThatNamesAToolIsFoundAndNoOther(t *testing.T) {
	t.Parallel()
	named := []string{
		"Co-Authored-By: " + tool,
		"> co-authored-by: " + tool,
		"Co-authored-by: helper[bot] <1+helper[bot]@users.noreply.github.com>",
		"🤖 Generated with [Helper](https://helper.example/code)",
		"Generated with [Helper](https://helper.example/code)",
		"🤖 Generated with Helper",
		"Helper-Session: https://helper.example/session/1",
		"https://helper.example/code/session_01AbC",
	}
	free := []string{
		builder,
		"Co-authored-by: " + ada,
		"Co-authored-by: Bo <1+bo@users.noreply.github.com>",
		"Signed-off-by: dependabot[bot] <support@github.com>",
		"Reviewed-by: GitHub <noreply@github.com>",
		"Generated with protoc-gen-go and read by the test.",
		"- made by hand: two rows",
		"https://shop.example/docs/session_keys.md",
		"The page https://shop.example/session_01 is read by the test.",
	}
	if got := toolLines(strings.Join(slices.Concat(free, named), "\r\n")); !slices.Equal(got, named) {
		t.Errorf("got %q, want %q", got, named)
	}
}

// TestTheProgramReadsTheCommitsSinceTheBaseAndTheText holds what the program
// reads: a commit the base holds already is passed over, and each later one
// and the text of the pull request are judged.
func TestTheProgramReadsTheCommitsSinceTheBaseAndTheText(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=Ada Example", "-c", "user.email=ada@shop.example", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %q: %v: %s", args, err, out)
		}
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "feat: a\n\nCo-authored-by: "+tool)
	git("branch", "base")
	git("commit", "-q", "--allow-empty", "-m", "feat: b\n\n"+builder)
	check := func(text string) (string, error) {
		var out strings.Builder
		err := body(context.Background(), []string{"base"}, text, dir, &out)
		return out.String(), err
	}
	if out, err := check("feat: b\n\nWhy.\n"); err != nil || out != "1 commits, and none names a tool\n" {
		t.Errorf("a clean commit: got %q and the error %v, want it counted and no error", out, err)
	}
	if _, err := check("feat: b\n\n🤖 Generated with Helper\n"); fail.CodeOf(err) != codeNamed || !strings.Contains(err.Error(), `the pull request has the line "🤖 Generated with Helper"`) {
		t.Errorf("a text that names a tool: got the error %v, want its line", err)
	}
	git("commit", "-q", "--allow-empty", "--author", tool, "-m", "feat: c\n\nCo-authored-by: "+tool)
	_, err := check("")
	if fail.CodeOf(err) != codeNamed || !strings.Contains(err.Error(), " is by "+tool) || !strings.Contains(err.Error(), ` has the line "Co-authored-by: `+tool+`"`) {
		t.Errorf("a commit of a tool: got the error %v, want its author and its line", err)
	}
}
