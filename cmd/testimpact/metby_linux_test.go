// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/fail"
)

// metByModule is a workspace whose tests run twice, once with an address of a
// proxy that the kit's Pool alone hands out. A migration takes what the kit is, and
// asks it for nothing but the server's address.
func metByModule() map[string]string {
	files := reachedModule("variants:\n  - name: proxy\n    env: [SHOP_TEST_PROXY_URL]\n    metBy: [libs/testdb/testdb.go#Pool]\n    why: the variable changes the address that Pool returns\n")
	files["libs/testdb/testdb.go"] = "package testdb\n\nimport \"os\"\n\nfunc Direct() string { return \"server\" }\n\n" +
		"func Pool() string {\n\tif proxy := os.Getenv(\"SHOP_TEST_PROXY_URL\"); proxy != \"\" {\n\t\treturn proxy\n\t}\n\treturn \"server\"\n}\n\n" +
		"type Kit struct{}\n\nfunc (Kit) Direct() string { return Direct() }\n\nfunc (Kit) Service() string { return Pool() }\n"
	files["libs/migrate/migrate.go"] = "package migrate\n\ntype Server interface {\n\tDirect() string\n\tService() string\n}\n\nfunc Up(s Server) string { return s.Direct() }\n\nfunc To(address string) string { return address }\n"
	files["libs/a/a_test.go"] = "package a\n\nimport (\n\t\"testing\"\n\n\t\"" + fixturePrefix + "libs/migrate\"\n\t\"" + fixturePrefix + "libs/testdb\"\n)\n\n" +
		"func TestMigrates(t *testing.T) {\n\tif got := migrate.Up(testdb.Kit{}); got != \"server\" {\n\t\tt.Errorf(\"it went to %s\", got)\n\t}\n}\n\n" +
		"func TestServes(t *testing.T) {\n\tif migrate.Up(testdb.Kit{}) == \"\" || migrate.To(testdb.Pool()) == \"\" {\n\t\tt.Error(\"no address\")\n\t}\n}\n"
	return files
}

const (
	metByMigrates = "libs/a TestMigrates"
	metByServes   = "libs/a TestServes"
)

// passes records every test of the module in both passes, as a run after a merge
// does, and merges them over the map before: it returns the map's file, the plan's
// and what the shards held.
func (w *realWorkspace) passes(name, previous string) (recorded, plan string, done recordedTests) {
	w.t.Helper()
	dir := filepath.Join(w.dir, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		w.t.Fatalf("make the run's directory: %v", err)
	}
	plan, recorded = filepath.Join(dir, "plan.json"), filepath.Join(dir, "map.json.gz")
	args := []string{"-module", reachedLibs, "-every", "-out", plan}
	merge := []string{"-plan", plan, "-recorded", filepath.Join(dir, "recorded.json"), "-out", recorded}
	if previous != "" {
		args, merge = append(args, "-map", previous), append(merge, "-previous", previous)
	}
	if printed, err := w.try("plan", args...); err != nil {
		w.t.Fatalf("plan -every: %v\n%s", err, printed)
	}
	for _, variant := range []string{"", "proxy"} {
		w.t.Setenv("SHOP_TEST_PROXY_URL", variant)
		shard := filepath.Join(dir, "shard"+variant+".json.gz")
		args := []string{"-module", reachedLibs, "-jobs", "2", "-plan", plan, "-out", shard}
		if variant != "" {
			args = append(args, "-variant", variant)
		}
		if printed, err := w.try("record", args...); err != nil && !fail.Has(err, codeFailed) {
			w.t.Fatalf("record %q: %v\n%s", variant, err, printed)
		}
		merge = append(merge, shard)
	}
	if printed, err := w.try("merge", merge...); err != nil {
		w.t.Fatalf("merge: %v\n%s", err, printed)
	}
	if err := json.Unmarshal(mustRead(w.t, filepath.Join(dir, "recorded.json")), &done); err != nil {
		w.t.Fatalf("read what the shards held: %v", err)
	}
	return recorded, plan, done
}

// A workspace recorded in both passes, a change, both plans, and the variant's run,
// which runs the test that meets the proxy and no other. Then what the key misses:
// the change has the test that was left out come to Pool over a method that it did
// not execute before. It fails in the variant's pass after the merge, and each
// command that judges it says that the key left it out, and widens no level.
func TestMetByLeavesOutOfAVariantsRunWhatNeverMeetsIt(t *testing.T) {
	files := metByModule()
	w := newRealWorkspace(t, files)
	base := w.git("rev-parse", "HEAD")
	recorded, _, done := w.passes("before", "")
	if len(done.Failed) != 0 || done.FailedIn != nil {
		t.Fatalf("the first run: %+v, want no test failed", done)
	}

	head := w.commit(map[string]string{"libs/migrate/migrate.go": strings.Replace(files["libs/migrate/migrate.go"], "return s.Direct()", "return s.Direct() + s.Service()[:0]", 1)})
	plain := w.plan(recorded, base)
	if got := names(plain.Picks); !slices.Equal(got, []string{"TestMigrates", "TestServes"}) || plain.MetBy != nil {
		t.Errorf("the plain plan picks %q, %+v; want both tests", got, plain.MetBy)
	}
	proxied := w.plan(recorded, base, "-variant", "proxy")
	planFile := filepath.Join(w.dir, "plan.json")
	if got := names(proxied.Picks); !slices.Equal(got, []string{"TestServes"}) || proxied.MetBy == nil || !slices.Equal(proxied.MetBy.Tests, []string{metByMigrates}) {
		t.Fatalf("the variant's plan picks %q, %+v; want TestServes alone", got, proxied.MetBy)
	}
	w.t.Setenv("SHOP_TEST_PROXY_URL", "proxy")
	printed, err := w.try("run", "-plan", planFile, "-variant", "proxy")
	if err != nil || !strings.Contains(printed, "go test -count=1 -run '^(TestServes)$' ./a") || strings.Count(printed, "go test ") != 1 {
		t.Errorf("run -variant proxy: %v, printed\n%s\nwant TestServes alone to run", err, printed)
	}
	for _, more := range [][]string{{"-base", base, "-every"}, nil} {
		file := filepath.Join(w.dir, "recording.json")
		if printed, err := w.try("plan", append([]string{"-module", reachedLibs, "-map", recorded, "-variant", "proxy", "-out", file}, more...)...); err != nil {
			t.Fatalf("plan -variant proxy %q: %v\n%s", more, err, printed)
		}
		p := recordingOf(t, file)
		if p.MetBy != nil || len(p.Picks) != 2 && (p.Instead == nil || len(p.Instead.Picks) != 2) {
			t.Errorf("plan -variant proxy %q picks %q, %+v; want it as without the key", more, names(p.Picks), p.MetBy)
		}
	}

	// What it misses: the change that lands has Up take the service's address.
	head = w.commit(map[string]string{"libs/migrate/migrate.go": strings.Replace(files["libs/migrate/migrate.go"], "return s.Direct()", "return s.Service()", 1)})
	kept := map[string]gateSelection{}
	for _, variant := range [][]string{{"-variant", "proxy"}, nil} {
		keepSelection(kept, reachedLibs, selectionOf(1, w.plan(recorded, base, variant...)))
	}
	if s := kept[reachedLibs]; s.Variant != "" || !s.selects(metByMigrates) || s.of(metByMigrates, []string{"proxy"}).selects(metByMigrates) {
		t.Fatalf("the gate's plans = %+v, want TestMigrates picked by the plain one alone", s)
	}
	after, plan, done := w.passes("after", recorded)
	if !slices.Equal(done.Failed, []string{metByMigrates}) || !slices.Equal(done.FailedIn[metByMigrates], []string{"proxy"}) {
		t.Fatalf("after the merge %q failed, in the passes %v; want TestMigrates in the proxy's alone", done.Failed, done.FailedIn)
	}
	selections := writeJSON(t, filepath.Join(w.dir, "selections.json"), selectionsRead{
		Head: head, After: map[string]int{reachedLibs: 1},
		Landings: []landing{{Commit: head, PullRequest: 7, Runs: []int64{1}, Conclusion: "success", Selections: kept}},
	})
	judged := filepath.Join(w.dir, "after", "recorded.json")
	const said = "metBy of the variant proxy left it out of that pass, as a test that comes to none of libs/testdb/testdb.go#Pool"
	attribution := filepath.Join(w.dir, "after", "attribution.json")
	if printed, err := w.try("attribute", "-module", reachedLibs, "-plan", plan, "-recorded", judged, "-selections", selections, "-map-before", recorded, "-reruns", "0", "-out", attribution); err != nil {
		t.Fatalf("attribute: %v\n%s", err, printed)
	}
	var a attributionFile
	if err := json.Unmarshal(mustRead(t, attribution), &a); err != nil || len(a.Tests) != 1 {
		t.Fatalf("attribute says %+v (%v), want one test", a, err)
	}
	if got := a.Tests[0]; got.Class != testimpact.ClassMetBy || got.Landing != head || got.Variant != "proxy" || got.Rules != nil || !strings.Contains(got.Why, said) {
		t.Errorf("attribute says %+v, want the test left out by metBy", got)
	}
	printed, err = w.try("backstop", "-plan", plan, "-recorded", judged, "-selections", selections, "-attribution", attribution, "-confirm", "0")
	if !fail.Has(err, codeFailed) || !strings.Contains(printed, "MISS (met-by) libs: "+metByMigrates) || !strings.Contains(printed, "#7: run 1: "+said) {
		t.Errorf("backstop: %v, printed\n%s\nwant the miss to name metBy", err, printed)
	}
	red := redTest{attributed: a.Tests[0], module: reachedLibs}
	if told := red.finding("Seen in a run."); !strings.Contains(told.body, "left it out of the pass of the variant proxy by metBy") || !strings.Contains(told.body, "in the pass of the variant `proxy`") || told.first != 0 {
		t.Errorf("tell says %q of urgency %d, want it to name metBy, most urgent", told.body, told.first)
	}

	// Without the variable the test runs nowhere here: what left it out is said all the same.
	w.t.Setenv("SHOP_TEST_PROXY_URL", "")
	if printed, err := w.try("attribute", "-module", reachedLibs, "-plan", plan, "-recorded", judged, "-selections", selections, "-map-before", recorded, "-out", attribution); err != nil {
		t.Fatalf("attribute without the variable: %v\n%s", err, printed)
	}
	if err := json.Unmarshal(mustRead(t, attribution), &a); err != nil || a.Tests[0].Class != testimpact.ClassUnknown || !strings.Contains(a.Tests[0].Why, "does not run here") || !strings.Contains(a.Tests[0].Why, "before the merge "+said+" (#7)") {
		t.Errorf("attribute without the variable says %+v (%v), want it unknown, and what metBy did", a.Tests, err)
	}
	// The next plan of the variant picks the test: it failed when it was recorded.
	if p := w.plan(after, base, "-variant", "proxy"); !slices.Contains(names(p.Picks), "TestMigrates") {
		t.Errorf("the plan over the new map picks %q, want TestMigrates among them", names(p.Picks))
	}
}

// A landing since the recording changes a text that every test executes, and the
// next change is in the migrations. The variant's pass leaves out the test that
// never meets the proxy all the same, though metBy names a function too that no test
// of the module came to. A landing in the kit keeps it until the next recording.
func TestMetByLeavesATestOutAfterALanding(t *testing.T) {
	const say, kit, migrate = "libs/say/say.go", "libs/testdb/testdb.go", "libs/migrate/migrate.go"
	files := metByModule()
	files[reachedConfig] = strings.Replace(files[reachedConfig], "metBy: [", "metBy: [libs/testdb/testdb.go#Replica, ", 1)
	files[say] = "package say\n\nfunc Text() string { return \"one\" }\n"
	files[kit] += "\nfunc Replica() string { return Pool() }\n"
	files["libs/a/a_test.go"] = strings.NewReplacer("import (\n", "import (\n\t\""+fixturePrefix+"libs/say\"\n", "(t *testing.T) {\n", "(t *testing.T) {\n\t_ = say.Text()\n").Replace(files["libs/a/a_test.go"])
	w := newRealWorkspace(t, files)
	recorded, _, _ := w.passes("before", "")

	base := w.commit(map[string]string{say: strings.Replace(files[say], "one", "two", 1)})
	w.commit(map[string]string{migrate: strings.Replace(files[migrate], "return s.Direct()", "return s.Direct() + \"\"", 1)})
	if p := w.plan(recorded, base, "-variant", "proxy"); !slices.Equal(names(p.Picks), []string{"TestServes"}) || p.MetBy == nil || !slices.Equal(p.MetBy.Tests, []string{metByMigrates}) {
		t.Errorf("after a text landed the variant's plan picks %q, %+v (%q); want TestServes alone", names(p.Picks), p.MetBy, p.Notes)
	}

	base = w.commit(map[string]string{kit: strings.Replace(files[kit], "return \"server\" }", "return \"server\" + \"\" }", 1)})
	w.commit(map[string]string{migrate: strings.Replace(files[migrate], "return s.Direct()", "return \"\" + s.Direct()", 1)})
	if p := w.plan(recorded, base, "-variant", "proxy"); !slices.Equal(names(p.Picks), []string{"TestMigrates", "TestServes"}) {
		t.Errorf("after the kit landed the variant's plan picks %q, %+v; want both tests", names(p.Picks), p.MetBy)
	}
}
