// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/fail"
)

// A test that is still running at its limit, ten times what it took when it
// was recorded before and never less than five minutes, is stopped with
// every goroutine printed, held as failed, and the recording goes on with
// the next test; the command then ends red and names it. Whether its binary
// panicked at the limit by itself or the recorder had to stop it.
func TestARecordedTestThatPassesItsLimitIsStoppedAndTheRecordingGoesOn(t *testing.T) {
	t.Parallel()
	r := newClone(t)
	r.commits = []string{firstCommit}
	r.write("e2e/host/host_test.go", "package host\n\nfunc TestAfter(t *testing.T) {}\n\nfunc TestHangs(t *testing.T) {}\n\nfunc TestTimesOut(t *testing.T) {}\n")
	r.tracked = "e2e/host/host_test.go\x00"
	prefix := fixturePrefix
	r.listed = `{"ImportPath": "` + prefix + `e2e/host [` + prefix + `e2e/host.test]", "Dir": "` + filepath.Join(r.root, "e2e", "host") + `", "TestGoFiles": ["host_test.go"]}
{"ImportPath": "` + prefix + `e2e/host.test", "Dir": "` + filepath.Join(r.root, "e2e", "host") + `"}
`
	r.binary = map[string]testRun{
		"TestAfter": {prints: "=== RUN   TestAfter\n--- PASS: TestAfter (0.00s)\nPASS\n"},
		// Its binary does not end at its limit: the recorder stops it.
		"TestHangs": {hangs: true, prints: "=== RUN   TestHangs\nSIGQUIT: quit\n\ngoroutine 7 gp=0x1 m=nil [chan receive, 11 minutes]:\nhost.TestHangs(...)\n"},
		// Its binary panics at its limit by itself.
		"TestTimesOut": {fails: true, prints: "=== RUN   TestTimesOut\npanic: test timed out after 5m0s\n\trunning tests:\n\t\tTestTimesOut (5m0s)\n\ngoroutine 9 [select]:\nhost.TestTimesOut(...)\n"},
	}
	plan := filepath.Join(t.TempDir(), "plan.json")
	data, err := json.Marshal(testimpact.Plan{Module: "e2e", Mode: testimpact.ModePicked, Picks: []testimpact.Pick{
		{Package: "e2e/host", Name: "TestAfter", Millis: 20},
		{Package: "e2e/host", Name: "TestHangs", Millis: 60000},
		{Package: "e2e/host", Name: "TestTimesOut"},
	}})
	if err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	if err := os.WriteFile(plan, data, 0o600); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	out := filepath.Join(t.TempDir(), "map.json.gz")
	var stdout, stderr bytes.Buffer
	r.stderr = &stderr
	err = r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-plan", plan, "-out", out)
	if !fail.Has(err, codeFailed) || !strings.Contains(err.Error(), "e2e/host TestHangs, e2e/host TestTimesOut") {
		t.Fatalf("record: %v, want %s naming both tests that passed their limit\n%s", err, codeFailed, stdout.String())
	}

	// Each binary is given its test's limit.
	var limits []string
	for _, call := range r.calls {
		if at := strings.Index(call, "-test.timeout="); at >= 0 {
			limits = append(limits, strings.Fields(call[at:])[0])
		}
	}
	if want := []string{"-test.timeout=5m0s", "-test.timeout=10m0s", "-test.timeout=5m0s"}; !slices.Equal(limits, want) {
		t.Errorf("the limits given = %q, want %q", limits, want)
	}

	m, problem := readMap(out)
	if m == nil {
		t.Fatalf("the map: %s", problem)
	}
	passed := map[string]bool{}
	for _, test := range m.Tests {
		passed[test.Name] = test.Passed
	}
	if want := map[string]bool{"TestAfter": true, "TestHangs": false, "TestTimesOut": false}; len(passed) != len(want) || passed["TestAfter"] != want["TestAfter"] || passed["TestHangs"] != want["TestHangs"] || passed["TestTimesOut"] != want["TestTimesOut"] {
		t.Errorf("recorded as passed = %v, want %v", passed, want)
	}
	for _, line := range []string{"testimpact: recorded e2e/host TestHangs: TIMED OUT", "testimpact: recorded e2e/host TestTimesOut: TIMED OUT", "testimpact: recorded e2e/host TestAfter: ok"} {
		if !strings.Contains(stdout.String(), line) {
			t.Errorf("printed %q, want a line %q", stdout.String(), line)
		}
	}
	// What each waited for: every goroutine its binary printed.
	for _, said := range []string{
		"testimpact: e2e/host TestHangs passed its limit of 10m0s when recorded and was stopped",
		"goroutine 7 gp=0x1 m=nil [chan receive, 11 minutes]:\nhost.TestHangs(...)",
		"testimpact: e2e/host TestTimesOut passed its limit of 5m0s when recorded and was stopped",
		"goroutine 9 [select]:\nhost.TestTimesOut(...)",
	} {
		if !strings.Contains(stderr.String(), said) {
			t.Errorf("printed on standard error %q, want %q in it", stderr.String(), said)
		}
	}
}
