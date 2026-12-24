// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

// What a failed test printed, as a run hands it to tell: its last lines, or
// those that say why its process crashed. GitHub masks a repository's secrets
// in the log of a run, and nowhere else: not in a file the run keeps, and not
// in an issue. So they are kept without what the run can tell to be a secret:
// the value of each variable of its environment that is one by its name, and
// the password in an address. What a test read from a file or was given by a
// server it cannot tell: docs/after-merge.md says what the caller does.

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

const (
	// keptLines and keptBytes are how many lines are kept, and how many bytes
	// of those: a line has no bound of its own, and GitHub refuses an issue
	// that is too long.
	keptLines = 40
	keptBytes = 8000
	// shortestSecret is how many bytes a value has at least that is taken
	// out: a shorter one is a part of many words.
	shortestSecret = 8
	// takenOut stands where a secret was.
	takenOut = "[secret]"
)

var (
	// secretName finds the variables whose value is a secret.
	secretName = regexp.MustCompile(`(?i)token|secret|passw|passphrase|credential|keys?(_|$)|(^|_)(auth|pass|pat)(_|$)`)
	// addressPassword finds the password in scheme://user:password@host.
	addressPassword = regexp.MustCompile(`(://[^\s:/@]*:)[^\s/@]+@`)
	// crash finds the line in which a Go process says why it ends. Every
	// goroutine may follow it, hundreds of lines.
	crash = regexp.MustCompile(`(?m)^(panic|fatal error|SIG[A-Z]+): `)
	// unshown is what a reader has no use for: the colours of a terminal, and
	// every control character but the tab and the end of a line.
	unshown = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]|[\x00-\x08\x0b-\x1f\x7f]`)
)

// kept is what the files of a run and an issue hold of what a failed test
// printed. environ is the environment it ran in, as os.Environ gives it.
func kept(output string, environ []string) string {
	text := tail(output, keptLines)
	if all := crash.FindAllStringIndex(output, -1); len(all) > 0 {
		// Before the end that a test says itself, it is another process's.
		last := strings.TrimRight(output[all[len(all)-1][0]:], "\n")
		if len(last) > len(text) && !strings.Contains(last, "\n--- FAIL: ") {
			lines := strings.SplitN(last, "\n", keptLines+1)
			text = strings.Join(lines[:min(len(lines), keptLines)], "\n")
		}
	}
	text = unshown.ReplaceAllString(text, "")
	var secrets []string
	for _, variable := range environ {
		name, value, _ := strings.Cut(variable, "=")
		if !secretName.MatchString(name) {
			continue
		}
		// A key of several lines is taken out line by line: a test may print
		// it with something before each.
		for line := range strings.Lines(value) {
			if line = strings.TrimSpace(line); len(line) >= shortestSecret {
				secrets = append(secrets, line)
			}
		}
	}
	// The longest first: a secret may hold another one.
	slices.SortFunc(secrets, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	for _, secret := range secrets {
		text = strings.ReplaceAll(text, secret, takenOut)
	}
	text = addressPassword.ReplaceAllString(text, "${1}"+takenOut+"@")
	// Last, or half a secret would be left at the cut.
	if over := len(text) - keptBytes; over > 0 {
		text = "[…]" + strings.ToValidUTF8(text[over:], "")
	}
	return text
}
