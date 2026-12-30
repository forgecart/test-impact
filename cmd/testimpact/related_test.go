// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// relatedText is a related section that says which service a file and a test package
// are of by their directory, and leaves a plan of up to a minute as it is.
const relatedText = "related: {sources: [\"libs/{name}/\"], tests: [\"e2e/{name}/\"], wholeUpTo: 1m}\n"

// relatedConfig is the fixtures' config with more sections.
func relatedConfig(t *testing.T, more string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "related.testimpact.yaml")
	if err := os.WriteFile(file, []byte(fixtureConfigText+more), 0o600); err != nil {
		t.Fatalf("write the config: %v", err)
	}
	return file
}

// relatedClone is a clone of two services, orders with ten tests and billing with
// forty: each executed Start of orders, which the change since the base touches, and
// took five seconds. It returns the clone and the arguments of the plan.
func relatedClone(t *testing.T) (*clone, []string) {
	t.Helper()
	const before = "package orders\n\nfunc Start() int { return 1 }\n"
	c := newClone(t)
	c.commits, c.ancestors = []string{firstCommit, "trunk", secondCommit}, []string{firstCommit + " trunk"}
	c.history = []string{firstCommit, secondCommit}
	var recorded []testimpact.Recorded
	for _, service := range []struct {
		name  string
		tests int
	}{{"billing", 40}, {"orders", 10}} {
		tests := "package " + service.name + "\n\nimport \"testing\"\n"
		for at := range service.tests {
			name := fmt.Sprintf("Test%s%02d", strings.ToUpper(service.name[:1])+service.name[1:], at)
			tests += "\nfunc " + name + "(t *testing.T) {}\n"
			recorded = append(recorded, testimpact.Recorded{Test: testimpact.Test{Package: "e2e/" + service.name, Name: name, Passed: true, Millis: 5000}, Funcs: []string{"libs/orders/orders.go#Start"}})
		}
		file := "e2e/" + service.name + "/" + service.name + "_test.go"
		c.blobs[firstCommit+":"+file] = tests
		c.write(file, tests)
	}
	c.blobs[firstCommit+":libs/orders/orders.go"] = before
	c.write("libs/orders/orders.go", strings.Replace(before, "return 1", "return 2", 1))
	c.changed = "M\x00libs/orders/orders.go\x00"
	c.diffs = map[string]string{firstCommit: c.changed, secondCommit: c.changed, firstCommit + " " + secondCommit: ""}
	m := testimpact.Build(firstCommit, "e2e", nil, recorded, map[string]testimpact.Package{"e2e/billing": {Imports: []string{"libs/orders"}}, "e2e/orders": {Imports: []string{"libs/orders"}}, "libs/orders": {}})
	return c, []string{"-module", "e2e", "-map", c.writeMap("e2e.json.gz", m), "-trunk", "trunk", "-base", secondCommit}
}

// With -related the plan holds the tests of the service that the change touches,
// the go test calls of these alone and the tests left out, and the output says how
// far it was narrowed; run says so first. At the levels of mode on it is the plan
// that they gave that is narrowed.
func TestPlanRelatedRunsTheTestsOfTheServicesTouched(t *testing.T) {
	t.Parallel()
	const says = "testimpact: e2e: the plan is narrowed to the tests related to the change, which touches orders: 10 of the 50 picked tests run (50 s of 250 s as recorded), and 40 are left to a later run of the change"
	for name, more := range map[string]string{"without levels": "", "in mode on": "trust: {mode: on, ladders: {sometimes: [package, function]}}\n"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c, args := relatedClone(t)
			c.config = relatedConfig(t, relatedText+more)
			out := filepath.Join(t.TempDir(), "plan.json")
			var stdout bytes.Buffer
			if err := c.do(&stdout, append([]string{"plan", "-root", c.root, "-related", "-out", out}, args...)...); err != nil {
				t.Fatalf("plan: %v", err)
			}
			p, picked, err := readPlan(out)
			if err != nil {
				t.Fatalf("read the plan: %v", err)
			}
			if len(p.Picks) != 10 || len(picked["e2e/orders"]) != 10 || p.PickedMillis != 50_000 || p.Tests != 50 {
				t.Errorf("the plan picks %v of %d tests (%d ms), want the ten of e2e/orders of 50", picked, p.Tests, p.PickedMillis)
			}
			if len(p.Runs) != 1 || !slices.Equal(p.Runs[0].Packages, []string{"./orders"}) {
				t.Errorf("the go test calls are %+v, want one of ./orders", p.Runs)
			}
			common := []testimpact.CommonReason{{Reason: "executed libs/orders/orders.go Start, which changed", Tests: 50}}
			if left := p.Related; left == nil || !slices.Equal(left.Services, []string{"orders"}) || left.Picked != 50 || left.PickedMillis != 250_000 || len(left.LeftOut) != 40 || !left.Holds("e2e/billing TestBilling07") || !slices.Equal(left.Common, common) {
				t.Errorf("related = %+v, want the forty tests of e2e/billing left out of 50, for %+v", left, common)
			}
			printed := stdout.String()
			for _, line := range []string{
				says, "testimpact: e2e: related: left out by package: e2e/billing 40",
				"testimpact: e2e: related: a common reason, of 50 tests: executed libs/orders/orders.go Start, which changed",
			} {
				if !strings.Contains(printed, line+"\n") {
					t.Errorf("plan printed\n%s\nwant the line %q", printed, line)
				}
			}
			if levels := ": 50 of 50 tests picked, before the plan was narrowed to the related ones ("; strings.Contains(printed, levels) != (more != "") {
				t.Errorf("plan printed\n%s\nwant %q in it with levels alone", printed, levels)
			}
			stdout.Reset()
			if err := c.do(&stdout, "run", "-n", "-root", c.root, "-plan", out); err != nil {
				t.Fatalf("run: %v", err)
			}
			if got := stdout.String(); !strings.HasPrefix(got, says+"\n") || strings.Contains(got, "billing") || !strings.Contains(got, " ./orders\n") {
				t.Errorf("run printed\n%s\nwant the line %q first, and the call of ./orders alone", got, says)
			}
		})
	}
}

// Where the plan is not narrowed, -related writes the plan that is written without
// it, byte for byte, and prints one line more, which says why. The section alone
// changes nothing.
func TestPlanRelatedInDoubtIsByteForByteThePlanWithoutIt(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, more, why string }{
		{"little time", strings.Replace(relatedText, "1m", "5m", 1), "its tests took 250 s when they were recorded, no more than related.wholeUpTo (300 s)"},
		{"no service of the config", "related: {sources: [\"apps/{name}/\"], tests: [\"e2e/{name}/\"], wholeUpTo: 1m}\n", "no changed file that reaches a test is of a service"},
		{"a service without tests", "related: {sources: [\"libs/{name}/\"], tests: [\"scenarios/{name}/\"], services: {billing: {tests: [e2e/billing/]}}, wholeUpTo: 1m}\n", "libs/orders/orders.go is of the service orders, which has no test in e2e: related.services says where its tests lie, and related.except that it is no service"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			written, printed := map[string][]byte{}, map[string][]byte{}
			for name, with := range map[string]struct {
				config string
				flags  []string
			}{"no section": {"", nil}, "no flag": {c.more, nil}, "-related=false": {c.more, []string{"-related=false"}}, "-related": {c.more, []string{"-related"}}} {
				cl, args := relatedClone(t)
				cl.config = relatedConfig(t, with.config)
				printed[name], written[name] = planBytes(t, cl, append(args, with.flags...)...)
			}
			for _, name := range []string{"no flag", "-related=false", "-related"} {
				if !bytes.Equal(written[name], written["no section"]) {
					t.Errorf("%s: the plan is\n%.1500s\nwant\n%.1500s", name, written[name], written["no section"])
				}
			}
			line := "testimpact: e2e: the plan is not narrowed to the tests related to the change: " + c.why + "\n"
			if got := string(printed["-related"]); strings.Replace(got, line, "", 1) != string(printed["no section"]) || !strings.Contains(got, line) {
				t.Errorf("-related printed\n%s\nwant\n%s\nand the line %q", got, printed["no section"], line)
			}
			if !bytes.Equal(printed["no flag"], printed["no section"]) || !bytes.Equal(printed["-related=false"], printed["no section"]) {
				t.Errorf("the section alone printed\n%s\nand -related=false\n%s\nwant\n%s", printed["no flag"], printed["-related=false"], printed["no section"])
			}
		})
	}
}

// A command line that cannot mean its -related is refused, with a code of its own
// and before a plan is written.
func TestPlanRelatedIsRefused(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, config, event string
		flags               []string
		noBase              bool
		says                string
	}{
		{name: "without the section", flags: []string{"-related"}, says: "needs the config's section related"},
		{name: "without -base", config: relatedText, flags: []string{"-related"}, noBase: true, says: "with -base alone"},
		{name: "with -every", config: relatedText, flags: []string{"-related", "-every"}, says: "a recording's plan is never narrowed"},
		{name: "with -full-after", config: relatedText, flags: []string{"-related", "-full-after", "20h"}, says: "a recording's plan is never narrowed"},
		{name: "with -min-age", config: relatedText, flags: []string{"-related", "-min-age", "20m"}, says: "a recording's plan is never narrowed"},
		{name: "with -shards", config: relatedText, flags: []string{"-related", "-shards", "2"}, says: "a recording's plan is never narrowed"},
		{name: "with a value apart", config: relatedText, flags: []string{"-related", "false"}, says: `"false" is no flag`},
		{name: "in the merge queue", config: relatedText, event: "merge_group", flags: []string{"-related"}, says: "in a run of the merge queue"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cl, args := relatedClone(t)
			cl.config, cl.env = relatedConfig(t, c.config), map[string]string{"GITHUB_EVENT_NAME": c.event}
			if c.noBase {
				args = args[:len(args)-2]
			}
			out := filepath.Join(t.TempDir(), "plan.json")
			err := cl.do(io.Discard, append(append([]string{"plan", "-root", cl.root, "-out", out}, args...), c.flags...)...)
			if !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), c.says) {
				t.Errorf("%v, want %s saying %q", err, entry.CodeUsage, c.says)
			}
			if _, err := os.Stat(out); !os.IsNotExist(err) {
				t.Errorf("a plan was written: %v", err)
			}
		})
	}
}

// No recording is made, packed, merged or judged by a narrowed plan: a map would
// carry the tests left out as if the change did not reach them.
func TestNoRecordingTakesANarrowedPlan(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "e2e", "plan.json")
	data, err := json.Marshal(testimpact.Plan{
		Module: "e2e", Mode: testimpact.ModePicked, Tests: 2, Picks: []testimpact.Pick{{Package: "e2e/orders", Name: "TestOrders"}},
		Related: &testimpact.RelatedLeft{Services: []string{"orders"}, Picked: 2, LeftOut: []string{"e2e/billing TestBilling"}},
	})
	if err != nil {
		t.Fatalf("marshal the plan: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatalf("make the plan's directory: %v", err)
	}
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	out := filepath.Join(dir, "out")
	for name, args := range map[string][]string{
		"record":     {"-plan", file, "-out", out},
		"merge":      {"-plan", file, "-out", out},
		"matrix":     {"-dir", dir, "-out", out},
		"run":        {"-rest", "-plan", file, "-shard", "0/1", "-out", out},
		"backstop":   {"-plan", file, "-recorded", file},
		"attribute":  {"-module", "e2e", "-plan", file, "-recorded", file, "-selections", file, "-map-before", file, "-out", out},
		"levels":     {"-module", "e2e", "-before", file, "-plan", file, "-recorded", file, "-selections", file, "-map-before", file, "-out", out},
		"selections": {"-dir", dir, "-repo", "owner/repo", "-out", out},
	} {
		c, planArgs := relatedClone(t)
		c.config, c.env = relatedConfig(t, relatedText+"trust: {mode: shadow}\n"), map[string]string{tokenVariable: "a token"}
		command := []string{name}
		switch name {
		case "matrix":
		case "levels":
			command = append(command, "-root", c.root, "-config", c.config, "-map", planArgs[3])
		default:
			command = append(command, "-root", c.root)
		}
		err := c.do(io.Discard, append(command, args...)...)
		if !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), "is narrowed to the tests related to a change (plan -related), and leaves 1 picked tests to a later run") {
			t.Errorf("%s: %v, want %s that names the narrowed plan", name, err, entry.CodeUsage)
		}
		if _, err := os.Stat(out); !os.IsNotExist(err) {
			t.Errorf("%s wrote %s: %v", name, out, err)
		}
	}
}

// Where a landing is judged by a run whose plan was narrowed, a test that this left
// out is told apart from one that no rule picked.
func TestATestLeftToALaterRunIsNoGapOfTheRules(t *testing.T) {
	t.Parallel()
	narrowed := testimpact.Plan{
		Module: "e2e", Mode: testimpact.ModePicked, Tests: 3, Picks: []testimpact.Pick{{Package: "e2e/orders", Name: "TestOrders"}},
		Related: &testimpact.RelatedLeft{Services: []string{"orders"}, Picked: 2, LeftOut: []string{"e2e/billing TestBilling"}},
	}
	s := selectionOf(7, narrowed)
	if s.selects("e2e/billing TestBilling") || !s.narrowed() {
		t.Errorf("the selection %+v: want a narrowed one, that did not run e2e/billing TestBilling", s)
	}
	for id, want := range map[string]string{
		"e2e/billing TestBilling": "run 7 picked it, and left it to a later run, for its plan was narrowed to the tests related to the change (plan -related)",
		"e2e/stock TestStock":     "run 7 picked 1 of 3 tests of e2e for 0 changed files, and not this one",
	} {
		if got := ruleOf("e2e", id, landing{}, s, true); !strings.HasPrefix(got, want) {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
	other := gateSelection{Variants: map[string]gateSelection{"proxy": s}}
	if !other.narrowed() || (gateSelection{Variants: map[string]gateSelection{"proxy": {}}}).narrowed() {
		t.Error("a run is narrowed where the plan of one of its variants is, and only there")
	}
}
