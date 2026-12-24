// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

// What a failed test printed, as a run hands it to tell: its last lines, or
// those that say why its process crashed. GitHub masks a repository's secrets
// in the log of a run, and nowhere else: not in a file the run keeps, and not
// in an issue. So nothing is kept that is not asked for (record -printed), and
// then without what the run can tell to be a secret: the value of each variable
// of its environment that is one by its name, the password in an address that a
// variable holds, and what stands in the text where a password or a key does
// (secretForms). What a test read from a file or was given by a server it cannot
// tell otherwise: docs/after-merge.md says what the caller does.

import (
	"cmp"
	"net/url"
	"regexp"
	"slices"
	"strconv"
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
	secretName = regexp.MustCompile(`(?i)token|secret|passw|passphrase|credential|webhook|cookie|keys?(_|$)|(^|_)(auth|pass|pat|dsn|jwt)(_|$)|_pwd(_|$)`)
	// secretForms find a secret by what stands before it, which the first group
	// holds, and the second what stands behind it: the password in
	// scheme://user:password@host, up to the last "@" before the path; a key alone
	// in scheme://key@host, by its length; a parameter of an address; a password
	// in the settings of a connection; the header of a request, to the end of its
	// line, but for the name of a known scheme: a word of another may be the secret
	// itself; and the token that it holds.
	secretForms = []*regexp.Regexp{
		regexp.MustCompile(`(://[^\s:/?#@]*:)[^\s/?#]+(@)`),
		regexp.MustCompile(`(://)[^\s:/?#@]{16,}(@)`),
		regexp.MustCompile(`(?i)([?&][a-z0-9_.-]*(?:key|token|secret|passw(?:or)?d|signature|sig)=)[^\s&#"'<>]+()`),
		regexp.MustCompile(`(?i)(pass(?:word|wd)["']?\s*[=:]\s*["']?)[^\s,;&"']+()`),
		regexp.MustCompile(`(?i)(\bauthorization["']?\s*[=:]\s*["'\[]*(?:(?:basic|bearer|token|apikey|digest|negotiate|ntlm|oauth|aws4-hmac-sha256)[ \t]+)?)[^\n\]]+()`),
		regexp.MustCompile(`()\beyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]*()`),
	}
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
	secret := func(value string) {
		if len(value) < shortestSecret {
			return
		}
		// As it is, in quotes (%q) and in an address.
		quoted := strconv.Quote(value)
		secrets = append(secrets, value, quoted[1:len(quoted)-1], url.QueryEscape(value), url.PathEscape(value))
	}
	for _, variable := range environ {
		name, value, _ := strings.Cut(variable, "=")
		if address, err := url.Parse(value); err == nil && address.User != nil {
			password, _ := address.User.Password()
			secret(password)
		}
		if !secretName.MatchString(name) {
			continue
		}
		// A key of several lines is taken out line by line: a test may print
		// it with something before each.
		for line := range strings.Lines(value) {
			secret(strings.TrimSpace(line))
		}
	}
	// The longest first: a secret may hold another one.
	slices.SortFunc(secrets, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	for _, secret := range secrets {
		text = strings.ReplaceAll(text, secret, takenOut)
	}
	for _, form := range secretForms {
		text = form.ReplaceAllString(text, "${1}"+takenOut+"${2}")
	}
	// Last, or half a secret would be left at the cut.
	if over := len(text) - keptBytes; over > 0 {
		text = "[…]" + strings.ToValidUTF8(text[over:], "")
	}
	return text
}
