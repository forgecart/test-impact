// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

// Command authors refuses a commit, or the text of a pull request, that
// names a tool as the one who made it. CI runs it on every pull request:
//
//	PULL_REQUEST_TEXT=<title and text> go run ./internal/authors <base>
//
// A commit names people, and our own builder where it took part. Some
// programs write themselves into every commit and every pull request, as a
// second author or with a line that says what the text was generated with,
// and what lands on the trunk cannot be taken back.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

const (
	codeNamed fail.Code = "authors.tool_named"
	codeGit   fail.Code = "authors.git"
)

// builder is the second author of a commit our builder took part in.
const builder = "Co-authored-by: factory-forgecart[bot] <359828196+factory-forgecart[bot]@users.noreply.github.com>"

// ours are the bots that may be an author here.
var ours = []string{"factory-forgecart[bot]", "dependabot[bot]", "github-actions[bot]"}

var (
	botName = regexp.MustCompile(`\S+\[bot\]`)
	// nobody is an address that nobody reads, GitHub's own among them.
	nobody = regexp.MustCompile(`(?i)<(?:no-?reply|do-?not-?reply)@([^>]*)>`)
	// person is "Co-authored-by: a name <an address>", and every other line
	// that ends in "-by", wherever it stands in the text.
	person = regexp.MustCompile(`(?i)^[\s>*_-]*[a-z]+(?:-[a-z]+)*-by\s*:\s*(\S.*)$`)
	// madeWith is "Generated with [a program](its address)", the same behind
	// a picture sign, and the address of a talk with a program, also where
	// it stands alone on its line.
	madeWith = regexp.MustCompile(`(?i)^\P{L}*(?:generated|made|written|created|built) (?:with|by|using) \[[^\]]+\]\(https?:|^[\s>*_-]*\p{So}\P{L}*(?:generated|made|written|created|built) (?:with|by|using) |^[\s>*_-]*[a-z]+-session\s*:\s*https?:|^[\s>*_<-]*https?://\S+/session_\w+[\s>*_]*$`)
)

// isTool reports whether who, "a name <an address>", is a program: a bot
// that is none of ours, or an address nobody reads, but for GitHub's own.
func isTool(who string) bool {
	if bot := botName.FindString(who); bot != "" {
		return !slices.Contains(ours, bot)
	}
	address := nobody.FindStringSubmatch(who)
	return address != nil && !strings.EqualFold(address[1], "github.com")
}

// toolLines returns the lines of text that name a tool.
func toolLines(text string) []string {
	var named []string
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if who := person.FindStringSubmatch(line); who != nil && isTool(who[1]) || madeWith.MatchString(line) {
			named = append(named, line)
		}
	}
	return named
}

// faults returns what is wrong with one commit, given as git log writes it
// in body: its id, its author, its committer and its message.
func faults(commit string) []string {
	parts := strings.SplitN(commit, "\n", 4)
	if len(parts) < 4 {
		return []string{fmt.Sprintf("git printed a commit without an author, a committer or a message: %q", commit)}
	}
	var found []string
	for _, who := range parts[1:3] {
		if isTool(who) {
			found = append(found, fmt.Sprintf("commit %.12s is by %s: make it anew in your own name", parts[0], who))
		}
	}
	for _, line := range toolLines(parts[3]) {
		found = append(found, fmt.Sprintf("commit %.12s has the line %q: take it out and make the commit anew (git commit --amend, or git rebase for an earlier one)", parts[0], line))
	}
	return found
}

func main() {
	os.Exit(entry.Main("authors", func(ctx context.Context, args []string, stdout, _ io.Writer) error {
		return body(ctx, args, os.Getenv("PULL_REQUEST_TEXT"), ".", stdout)
	}))
}

// body reads the commits of the repository at dir that base, the one
// argument, does not hold, and text, the title and the text of the pull
// request.
func body(ctx context.Context, args []string, text, dir string, stdout io.Writer) error {
	if len(args) != 1 {
		return fail.New(entry.CodeUsage, "usage: PULL_REQUEST_TEXT=<title and text> authors <base>")
	}
	git := exec.CommandContext(ctx, "git", "log", "-z", "--format=%H%n%an <%ae>%n%cn <%ce>%n%B", args[0]+"..HEAD")
	git.Dir = dir
	out, err := git.Output()
	if err != nil {
		return fail.Wrap(err, codeGit, "read the commits since "+args[0])
	}
	commits := strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 })
	var found []string
	for _, commit := range commits {
		found = append(found, faults(commit)...)
	}
	for _, line := range toolLines(text) {
		found = append(found, fmt.Sprintf("the pull request has the line %q: take it out, then push a commit, or close the pull request and open it again", line))
	}
	if len(found) > 0 {
		return fail.New(codeNamed, "a commit here names people and our own builder, and no tool:\n"+strings.Join(found, "\n")+
			"\nwhere our builder took part, this line names it: "+builder)
	}
	_, _ = fmt.Fprintf(stdout, "%d commits, and none names a tool\n", len(commits))
	return nil
}
