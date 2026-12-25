// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/forgecart/test-impact"
)

// A workspace as its workflow records it, by a plan of every test from the
// map before. Its 32 tests take a second and a bit together, so they are one
// shard, where ten seconds for each made two; and the test that takes that
// second is recorded beside another, for the tests of its package wait for a
// short one and not for it. What each executes is recorded as before. A test
// no recording has a time of still counts ten seconds: with 32 of them there
// are two shards.
func TestARecordingByTheMapBeforeIsOneShardAndWaitsForAShortTest(t *testing.T) {
	t.Parallel()
	quick := func(name string, count int) string {
		body := "package quick\n\nimport \"testing\"\n"
		for at := range count {
			body += fmt.Sprintf("\nfunc Test%s%02d(t *testing.T) {\n\tif Half(%d) != %d {\n\t\tt.Fatal(\"not the half\")\n\t}\n}\n", name, at, 2*at, at)
		}
		return body
	}
	files := reachedModule("")
	files["libs/quick/quick.go"] = "package quick\n\nfunc Half(n int) int { return n / 2 }\n"
	files["libs/quick/quick_test.go"] = quick("Quick", 29)
	files["libs/slow/slow.go"] = "package slow\n\nimport \"time\"\n\nfunc Wait() bool {\n\ttime.Sleep(time.Second)\n\treturn true\n}\n\nfunc Now() bool { return true }\n"
	files["libs/slow/slow_test.go"] = `package slow

import "testing"

func TestBrief(t *testing.T) {
	if !Now() {
		t.Fatal("not now")
	}
}

func TestOther(t *testing.T) {
	if !Now() {
		t.Fatal("not now")
	}
}

func TestSlow(t *testing.T) {
	if !Wait() {
		t.Fatal("did not wait")
	}
}
`
	w := newRealWorkspace(t, files)
	// What the tests' records say decides which run side by side, not how
	// busy the machine of this test is.
	w.world.budget = func() budget { return roomy() }
	config, file := filepath.Join(w.root, reachedConfig), filepath.Join(w.dir, "every.json")
	planned := func(recorded string) testimpact.Plan {
		t.Helper()
		w.run("plan", "-config", config, "-module", reachedLibs, "-map", recorded, "-every", "-shards", "12", "-out", file)
		var plan testimpact.Plan
		if err := json.Unmarshal(mustRead(t, file), &plan); err != nil {
			t.Fatalf("read the plan: %v", err)
		}
		return plan
	}

	before := w.record()
	if plan := planned(before); plan.Tests != 32 || !slices.Equal(plan.Shards, []int{0}) {
		t.Errorf("a plan of %d tests is recorded in the shards %v, want 32 in one: they took %d ms", plan.Tests, plan.Shards, plan.Millis)
	}
	after := filepath.Join(w.dir, "after.json.gz")
	w.run("record", "-config", config, "-module", reachedLibs, "-jobs", "2", "-plan", file, "-packages", "libs/slow", "-out", after)
	was, is := recordedBy(t, before), recordedBy(t, after)
	if slow := is["TestSlow"]; len(is) != 3 || !slow.Passed || slow.Beside != 1 {
		t.Errorf("of %d tests of the package TestSlow was recorded beside %d (passed %v), want beside one of its two others: none waits for its second", len(is), slow.Beside, slow.Passed)
	}
	for name := range is {
		if executed := executedBy(t, before, name); len(executed) == 0 || !slices.Equal(executedBy(t, after, name), executed) {
			t.Errorf("%s is recorded to execute %q, want %q as before (it passed then: %v)", name, executedBy(t, after, name), executed, was[name].Passed)
		}
	}

	w.commit(map[string]string{"libs/quick/new_test.go": quick("New", 32)})
	if plan := planned(before); plan.Tests != 64 || len(plan.Shards) != 2 {
		t.Errorf("a plan of %d tests, 32 of them new, is recorded in the shards %v, want 64 in two", plan.Tests, plan.Shards)
	}
}
