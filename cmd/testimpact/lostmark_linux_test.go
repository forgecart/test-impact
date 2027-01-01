// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Two cases of TestARecordingKeepsTheMarkOfAFunctionThatWentWithItsLanding, which says
// why a recording does not clear the mark (lostmark_test.go of the root), as the
// commands make them: what the recorder says of such a run is part of the case. A
// landing renames a function, its recording runs the test without it, and a change of
// the function under its new name, which the test fails for, picks the test by the mark.

// priced is a file of libs/ship with one function.
func priced(name, value string) string {
	return "package ship\n\nfunc " + name + "() int { return " + value + " }\n"
}

// A TestMain that leaves before the tests, for its settings are not there, ends its
// process with 0: the recording counts the test as passed.
func TestAChangePicksATestWhoseTestMainLeftEarlyInTheLandingsRecording(t *testing.T) {
	t.Parallel()
	unset := filepath.Join(t.TempDir(), "unset")
	rate := func(name string) string {
		return "package rate\n\nimport \"" + fixturePrefix + "libs/ship\"\n\nfunc Rate() int { return ship." + name + "() }\n"
	}
	files := reachedModule("")
	files["libs/ship/quote.go"], files["libs/rate/rate.go"] = priced("Quote", "1"), rate("Quote")
	files["libs/rate/rate_test.go"] = "package rate\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMain(m *testing.M) {\n\tif _, err := os.Stat(\"" + unset + "\"); err == nil {\n\t\tos.Exit(0)\n\t}\n\tos.Exit(m.Run())\n}\n\nfunc TestRate(t *testing.T) {\n\tif Rate() != 1 {\n\t\tt.Fatal(\"broken\")\n\t}\n}\n"
	w := newRealWorkspace(t, files)
	first := w.record()
	if err := os.WriteFile(unset, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	next, _ := w.land(map[string]string{"libs/ship/quote.go": priced("Price", "1"), "libs/rate/rate.go": rate("Price")}, first)
	if err := os.Remove(unset); err != nil {
		t.Fatal(err)
	}
	broken := []string{"libs/rate TestRate"}
	w.holds("the function under its new name", map[string]string{"libs/ship/quote.go": priced("Price", "7")}, w.results(), next, w.git("rev-parse", "HEAD"), broken, broken)
}

// A subtest that always skips itself in the variant's pass has each record of that pass
// say that the test did. That another one, which executes the function, skipped itself
// too in the landing's recording is not told.
func TestAChangePicksATestASubtestOfWhichSkippedItselfInTheLandingsRecording(t *testing.T) {
	const via, variants = "SHOP_TEST_VIA_PROXY", "variants:\n  - name: proxy\n    env: [SHOP_TEST_VIA_PROXY]\n"
	rate := func(name string) string {
		return "package rate\n\nimport (\n\t\"os\"\n\n\t\"" + fixturePrefix + "libs/ship\"\n)\n\nfunc Rate() int {\n\tif os.Getenv(\"" + via + "\") != \"\" {\n\t\treturn ship." + name + "()\n\t}\n\treturn 1\n}\n"
	}
	down := filepath.Join(t.TempDir(), "down")
	files := reachedModule(variants)
	files["libs/ship/quote.go"], files["libs/rate/rate.go"] = priced("Quote", "1"), rate("Quote")
	files["libs/rate/rate_test.go"] = "package rate\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestRate(t *testing.T) {\n\tt.Run(\"direct\", func(t *testing.T) {\n\t\tif os.Getenv(\"" + via + "\") != \"\" {\n\t\t\tt.Skip(\"direct connections only\")\n\t\t}\n\t})\n\tt.Run(\"proxy\", func(t *testing.T) {\n\t\tif _, err := os.Stat(\"" + down + "\"); err == nil && os.Getenv(\"" + via + "\") != \"\" {\n\t\t\tt.Skip(\"the proxy does not answer\")\n\t\t}\n\t\tif Rate() != 1 {\n\t\t\tt.Fatal(\"broken\")\n\t\t}\n\t})\n}\n"
	w := newRealWorkspace(t, files)
	// recorded records both passes, of the picks of a plan where there is one, and merges them.
	recorded := func(out, previous string) string {
		file, config := filepath.Join(w.dir, out), filepath.Join(w.root, reachedConfig)
		merge := []string{"-config", config, "-out", file}
		var more []string
		if previous != "" {
			w.plan(previous, "")
			more = []string{"-plan", filepath.Join(w.dir, "plan.json")}
			merge = append(merge, append([]string{"-previous", previous}, more...)...)
		}
		for _, variant := range []string{"", "proxy"} {
			t.Setenv(via, variant)
			shard := filepath.Join(w.dir, "shard"+variant+".json.gz")
			w.run("record", append([]string{"-config", config, "-module", reachedLibs, "-jobs", "1", "-variant", variant, "-out", shard}, more...)...)
			merge = append(merge, shard)
		}
		w.run("merge", merge...)
		return file
	}
	first := recorded("first.json.gz", "")
	if err := os.WriteFile(down, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.commit(map[string]string{"libs/ship/quote.go": priced("Price", "1"), "libs/rate/rate.go": rate("Price")})
	next := recorded("next.json.gz", first)
	if err := os.Remove(down); err != nil {
		t.Fatal(err)
	}
	t.Setenv(via, "1")
	broken := []string{"libs/rate TestRate"}
	w.holds("the function under its new name", map[string]string{"libs/ship/quote.go": priced("Price", "7")}, w.results(), next, w.git("rev-parse", "HEAD"), broken, broken)
}
