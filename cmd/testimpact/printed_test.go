// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact/internal/fail"
)

// The end of what a test printed is kept, and where its process crashed the
// reason: every goroutine is printed after it.
func TestOfWhatATestPrintedTheEndIsKeptOrTheReasonOfItsCrash(t *testing.T) {
	t.Parallel()
	lines := func(of string, n int) string {
		var out strings.Builder
		for i := range n {
			_, _ = fmt.Fprintf(&out, "%s %d\n", of, i)
		}
		return out.String()
	}
	const failed = "--- FAIL: TestX (0.01s)\n"
	for _, row := range []struct{ name, output, first, last string }{
		{"a short output", "    x_test.go:7: not X\n" + failed + "FAIL\n", "    x_test.go:7: not X", "FAIL"},
		{"a long one", lines("line", 100) + failed, "line 61", "--- FAIL: TestX (0.01s)"},
		{"a panic", lines("line", 100) + failed + "panic: no X [recovered]\n" + lines("goroutine", 100), "panic: no X [recovered]", "goroutine 38"},
		{"past its limit", timedOut + "2m0s\n\trunning tests:\n\t\tTestX (2m0s)\n" + lines("goroutine", 100), timedOut + "2m0s", "goroutine 36"},
		{"a crash at the end", lines("line", 100) + "fatal error: X\n", "line 61", "fatal error: X"},
		// The test starts a process that crashes, sees it, and fails for
		// another reason.
		{"another process's panic", "panic: as it should\n" + lines("goroutine", 100) + failed, "goroutine 61", "--- FAIL: TestX (0.01s)"},
	} {
		got := strings.Split(kept(row.output, nil), "\n")
		if len(got) > 40 || got[0] != row.first || got[len(got)-1] != row.last {
			t.Errorf("%s: %d lines are kept, from %q to %q; want 40 at most, from %q to %q", row.name, len(got), got[0], got[len(got)-1], row.first, row.last)
		}
	}
	// A line has no bound of its own.
	long := kept(strings.Repeat("ä", 100_000)+"\nthe end of it", nil)
	if len(long) > 8_010 || !strings.HasPrefix(long, "[…]ä") || !strings.HasSuffix(long, "\nthe end of it") {
		t.Errorf("of a long line %d bytes are kept: %.40q … %.40q", len(long), long, long[len(long)-40:])
	}
	if got, want := kept("\x1b[31mred\x1b[0m\ta\x00b\r\n\x07c", nil), "red\tab\nc"; got != want {
		t.Errorf("kept %q; want %q: no colours and no control characters", got, want)
	}
}

// GitHub masks a secret in a log alone: what is kept for an issue holds none
// that the environment names.
func TestWhatIsKeptHoldsNoSecretOfTheEnvironment(t *testing.T) {
	t.Parallel()
	const key = "-----BEGIN KEY-----\nMIIEvgIBADANBgkq\n-----END KEY-----"
	environ := []string{
		"PATH=/usr/local/bin", "HOME=/home/of-the-run", "PWD=/home/of-the-run/work", "GITHUB_REPOSITORY=o/r-long-name", "GOPRIVATE=example.com/of-ours", "GIT_AUTHOR_NAME=Some Body", "COMPASS=north-north-east", "PATTERN=TestLong.*", "EMPTY_TOKEN=", "SHORT_KEY=eleven",
		"API_TOKEN=tok-12345678", "LONGER_TOKEN=tok-12345678-and-more", "DB_PASSWORD=hunter2hunter2", "ClientSecret=c9a4e1f0aa", "AWS_ACCESS_KEY_ID=AKIAEXAMPLE1",
		"SIGNING_KEY=" + key, "OLD_KEYS=k1-0123456", "NPM_AUTH=dXNlcjpwYXNz", "SMTP_PASS=swordfish-9", "GH_PAT=pat-12345678", "PGPASSPHRASE=open sesame now", "MY_CREDENTIALS={\"id\": \"0123456789\"}",
		"CHAT_WEBHOOK_URL=https://hooks.example/services/T0/B0/x1y2z3", "SENTRY_DSN=https://k@o1.ingest.example/7", "MYSQL_PWD=tr0ub4dor", "OLDPWD=/home/of-the-run/before", "SESSION_COOKIE=c00k1e-monster",
		"ODD_SECRET=say \"friend\"&enter", "DATABASE_URL=postgres://me:p@ss-word@db.local/x",
	}
	for printed, want := range map[string]string{
		"token tok-12345678, longer tok-12345678-and-more.": "token [secret], longer [secret].",
		"login hunter2hunter2 as c9a4e1f0aa":                "login [secret] as [secret]",
		"id AKIAEXAMPLE1, auth dXNlcjpwYXNz":                "id [secret], auth [secret]",
		"mail swordfish-9, pat pat-12345678 and k1-0123456": "mail [secret], pat [secret] and [secret]",
		"open sesame now":                                "[secret]",
		`got {"id": "0123456789"}`:                       "got [secret]",
		"    " + strings.ReplaceAll(key, "\n", "\n    "): "    [secret]\n    [secret]\n    [secret]",
		// A password in an address, whatever variable holds it.
		"dial postgres://me:p%40ss@db.local:5432/x?a=b": "dial postgres://me:[secret]@db.local:5432/x?a=b",
		"dial amqps://:only-password@mq/":               "dial amqps://:[secret]@mq/",
		"dial postgres://me:in@my@other.db/x":           "dial postgres://me:[secret]@other.db/x",
		// What Go says of a request that failed holds its whole address.
		`Post "https://hooks.example/services/T0/B0/x1y2z3": EOF`: `Post "[secret]": EOF`,
		"at https://k@o1.ingest.example/7 or tr0ub4dor":           "at [secret] or [secret]",
		"jar c00k1e-monster": "jar [secret]",
		`quoted "say \"friend\"&enter", sent say+%22friend%22%26enter`: `quoted "[secret]", sent [secret]`,
		// The password of an address that a variable holds, alone too.
		"postgres://me:p@ss-word@db.local/x with p@ss-word": "postgres://me:[secret]@db.local/x with [secret]",
		// What the text itself shows to be a secret, whatever holds it.
		"get https://0123456789abcdef0123@o1.example/7":                         "get https://[secret]@o1.example/7",
		"get https://api.example/v1?api_key=AAAA&page=2":                        "get https://api.example/v1?api_key=[secret]&page=2",
		"set DB_PASSWORD=pw1 and PGPASSWORD=pw2":                                "set DB_PASSWORD=[secret] and PGPASSWORD=[secret]",
		"host=db user=me password=pw1 dbname=x":                                 "host=db user=me password=[secret] dbname=x",
		`{"user":"me","password":"pw1"}`:                                        `{"user":"me","password":"[secret]"}`,
		"Authorization: Bearer abc.def":                                         "Authorization: Bearer [secret]",
		"Authorization: ApiKey abc.def":                                         "Authorization: ApiKey [secret]",
		`Authorization: Digest username="me", response="0a1b"`:                  "Authorization: Digest [secret]",
		"Authorization: AWS4-HMAC-SHA256 Credential=me/x, Signature=0a1b\nnext": "Authorization: AWS4-HMAC-SHA256 [secret]\nnext",
		"Authorization: abc.def":                                                "Authorization: [secret]",
		"Authorization: abc.def\nnext line":                                     "Authorization: [secret]\nnext line",
		"authorization=abcdef (tried again)":                                    "authorization=[secret]",
		`map[Authorization:[Basic bWU6cHc=] Accept:[*/*]]`:                      `map[Authorization:[Basic [secret]] Accept:[*/*]]`,
		"claims of eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.c2lnbmVk":               "claims of [secret]",
		// What is none stays.
		"at /home/of-the-run/work in o/r-long-name with eleven": "at /home/of-the-run/work in o/r-long-name with eleven",
		"example.com/of-ours/a_test.go by Some Body":            "example.com/of-ours/a_test.go by Some Body",
		"TestLong.* goes north-north-east":                      "TestLong.* goes north-north-east",
		"get http://localhost:8080/a/b@v1.2.3 and x@y.z":        "get http://localhost:8080/a/b@v1.2.3 and x@y.z",
		"in /home/of-the-run/before of ssh://git@example.com/x": "in /home/of-the-run/before of ssh://git@example.com/x",
		"the password is wrong, the key too; monkey=1 ?page=2":  "the password is wrong, the key too; monkey=1 ?page=2",
	} {
		if got := kept(printed, environ); got != want {
			t.Errorf("of %q is kept %q; want %q", printed, got, want)
		}
	}
	// Taken out before the cut: no half of one is left at it.
	if got := kept("tok-12345678-and-more"+strings.Repeat("x", 7_990), environ); strings.Contains(got, "more") || !strings.HasSuffix(got, strings.Repeat("x", 7_990)) {
		t.Errorf("a secret at the cut leaves %.60q", got)
	}
}

// Both ways a test runs after a merge keep what it printed so, with the
// environment that the run has. (A variable is set, so nothing runs beside.)
func TestARunKeepsWhatAFailedTestPrintedWithoutItsSecrets(t *testing.T) {
	t.Setenv("DEMO_TOKEN", "tok-12345678")
	r := onePackage(t, map[string]testRun{
		"TestA": {profile: profileOf("A"), prints: "PASS\n"},
		"TestB": {profile: strings.Join(strings.SplitAfter(profileOf("B"), "\n")[:2], ""), prints: "used tok-12345678\nPASS\n"},
		"TestC": {profile: profileOf("C"), fails: true, prints: "not C with tok-12345678\n--- FAIL: TestC (0.00s)\n"},
	}, []string{"TestA", "TestB", "TestC"}, nil)
	out := filepath.Join(t.TempDir(), "map.json.gz")
	if err := r.do(io.Discard, "record", "-root", r.root, "-module", "e2e", "-out", out); !fail.Has(err, codeFailed) {
		t.Fatalf("record: %v, want two failed tests", err)
	}
	for name, test := range recordedBy(t, out) {
		if test.Output != "" {
			t.Errorf("the shard keeps %q of %s; want nothing without -printed", test.Output, name)
		}
	}
	if err := r.do(io.Discard, "record", "-root", r.root, "-module", "e2e", "-printed", "-out", out); !fail.Has(err, codeFailed) {
		t.Fatalf("record -printed: %v, want two failed tests", err)
	}
	got := recordedBy(t, out)
	if want := "not C with [secret]\n--- FAIL: TestC (0.00s)"; got["TestC"].Output != want || got["TestA"].Output != "" {
		t.Errorf("the shard keeps %q of the failed test and %q of the one that passed; want %q and nothing", got["TestC"].Output, got["TestA"].Output, want)
	}
	// TestB passed, and is held as failed for its profile: that is the reason.
	if b := got["TestB"].Output; !strings.HasPrefix(b, "used [secret]\nPASS\n") || !strings.Contains(b, "it is not whole") {
		t.Errorf("the shard keeps %q of a test whose profile is not whole; want what it printed and that reason", b)
	}

	w := newRestWorld(t, nil, map[string][]string{"libs/a": {"TestA", "TestB", "TestC"}, "libs/b": {"TestD"}})
	w.programs.ends["libs/a TestB"], w.programs.says["libs/a TestB"], w.programs.says["libs/a TestA"] = "fail", "not B with tok-12345678", "fine"
	w.programs.ends["libs/b TestD"], w.programs.die["libs/b TestD"] = "fail", true
	w.programs.says["libs/b TestD"] = "panic: D"
	ran, _, err := w.run(t.Context())
	if !fail.Has(err, codeFailed) || slices.ContainsFunc(ran.Tests, func(t ranTest) bool { return t.Output != "" }) {
		t.Fatalf("run -rest: %v, want two failed tests, and nothing kept without -printed: %+v", err, ran.Tests)
	}
	if ran, _, err = w.run(t.Context(), "-printed"); !fail.Has(err, codeFailed) {
		t.Fatalf("run -rest -printed: %v, want two failed tests", err)
	}
	kept := map[string]string{}
	for _, test := range ran.Tests {
		kept[test.ID] = test.Output
	}
	if kept["libs/a TestB"] != "not B with [secret]" || kept["libs/a TestA"] != "" || kept["libs/b TestD"] != "panic: D" {
		t.Errorf("the plain run keeps %q; want what the two failed tests printed", kept)
	}
}

// A package may fail without one of its tests: what it printed outside them
// is then all that says why.
func TestOfATestThatDidNotFailItselfThePackagesOutputIsKept(t *testing.T) {
	t.Parallel()
	said := func(text string) lastText { return lastText{data: []byte(text)} }
	p := &packageState{text: said("TestMain: no database\nexit status 1\n"), tests: map[string]*testState{
		"TestFails": {text: said("not it\n"), failed: true}, "TestRuns": {text: said("half way\n"), running: true},
	}}
	for name, want := range map[string]string{
		"TestFails": "not it\n", "TestRuns": "half way\nTestMain: no database\nexit status 1\n", "TestNever": "TestMain: no database\nexit status 1\n",
	} {
		if got := p.printed(name); got != want {
			t.Errorf("of %s is kept %q; want %q", name, got, want)
		}
	}
}
