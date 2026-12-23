// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/fail"
)

// try runs a subcommand of testimpact on the workspace and returns what it
// printed and its error.
func (w *realWorkspace) try(subcommand string, args ...string) (string, error) {
	w.t.Helper()
	var printed bytes.Buffer
	err := command(w.t.Context(), append([]string{subcommand, "-root", w.root, "-config", filepath.Join(w.root, reachedConfig)}, args...), w.world, &printed, &printed)
	return printed.String(), err
}

// The packages of a real go test, each with a way to end that is not its
// tests' own word: what run -rest says of each test is what a red test needs
// to be seen by.
func TestRunRestJudgesWhatRealGoTestDoes(t *testing.T) {
	t.Parallel()
	test := func(imports string, body ...string) string {
		text := "import (\n\t\"testing\"\n"
		for name := range strings.FieldsSeq(imports) {
			text += "\t\"" + name + "\"\n"
		}
		return text + ")\n\n" + strings.Join(body, "\n\n") + "\n"
	}
	const none = "func TestA(t *testing.T) {}"
	packages := map[string]struct {
		text string
		ends map[string]string
		// why is what is said of a test that did not say its own end.
		why string
	}{
		"okay": {
			text: test("fmt", none, "func TestSkips(t *testing.T) { t.Skip(\"not here\") }", "func TestSub(t *testing.T) {\n\tt.Run(\"one\", func(t *testing.T) {})\n\tt.Run(\"two\", func(t *testing.T) { t.Error(\"no\") })\n}",
				"func Example() {\n\tfmt.Println(\"x\")\n\t// Output: y\n}", "func FuzzY(f *testing.F) {\n\tf.Add(1)\n\tf.Fuzz(func(t *testing.T, n int) {})\n}"),
			ends: map[string]string{"TestA": ranPassed, "TestSkips": ranSkipped, "TestSub": ranFailed, "Example": ranFailed, "FuzzY": ranPassed},
		},
		"broken": {text: test("", "func TestA(t *testing.T) { var x int = \"s\" }"), ends: map[string]string{"TestA": ranFailed}, why: "does not build"},
		"vet":    {text: test("fmt", "func TestA(t *testing.T) { fmt.Printf(\"%d\\n\", \"s\") }"), ends: map[string]string{"TestA": ranFailed}, why: "go vet refuses it"},
		"panics": {text: test("", none, "func TestB(t *testing.T) { panic(\"boom\") }", "func TestC(t *testing.T) {}"), ends: map[string]string{"TestA": ranPassed, "TestB": ranFailed, "TestC": ranPassed}},
		"leaves": {text: test("os", none, "func TestB(t *testing.T) { os.Exit(0) }", "func TestC(t *testing.T) { os.Exit(3) }", "func TestD(t *testing.T) {}"), ends: map[string]string{"TestA": ranPassed, "TestB": ranFailed, "TestC": ranFailed, "TestD": ranPassed}, why: "it was running when the process of its package ended"},
		// Ends the process for what one that failed before it left behind: alone
		// it passes. "waits" does so only once the others have run.
		"behind": {
			text: test("os", "var left bool", "func TestLeaves(t *testing.T) {\n\tleft = true\n\tt.Error(\"it leaves something\")\n}", "func TestTrips(t *testing.T) {\n\tif left {\n\t\tos.Exit(3)\n\t}\n}", "func TestZ(t *testing.T) {}"),
			ends: map[string]string{"TestLeaves": ranFailed, "TestTrips": ranFailed, "TestZ": ranPassed}, why: "it was running when the process of its package ended",
		},
		"waits": {
			text: test("os", "var left bool", "func TestTrips(t *testing.T) {\n\tt.Parallel()\n\tif left {\n\t\tos.Exit(3)\n\t}\n}", "func TestLeaves(t *testing.T) {\n\tleft = true\n\tt.Error(\"it leaves something\")\n}"),
			ends: map[string]string{"TestLeaves": ranFailed, "TestTrips": ranFailed}, why: "it was running when the process of its package ended",
		},
		"started": {
			text: test("time", none, "func TestP(t *testing.T) {\n\tt.Parallel()\n\tgo func() { panic(\"beside the test\") }()\n\ttime.Sleep(time.Minute)\n}", "func TestLast(t *testing.T) {}"),
			ends: map[string]string{"TestA": ranPassed, "TestP": ranFailed, "TestLast": ranPassed}, why: "it was running when the process of its package ended",
		},
		"mainfails":  {text: test("os", "func TestMain(m *testing.M) {\n\tm.Run()\n\tos.Exit(1)\n}", none, "func TestB(t *testing.T) {}"), ends: map[string]string{"TestA": ranFailed, "TestB": ranFailed}, why: "its package failed though none of its tests did"},
		"mainleaves": {text: test("os", "func TestMain(m *testing.M) { os.Exit(0) }", none), ends: map[string]string{"TestA": ranAbsent}, why: "ran no such test"},
		"startdies":  {text: test("", "func init() { panic(\"at the start\") }", none), ends: map[string]string{"TestA": ranFailed}, why: "ended before its first test"},
		"elsewhere":  {text: "//go:build proxy\n\n" + test("", none), ends: map[string]string{"TestA": ranAbsent}, why: "ran no such test"},
		// Two tests that share what their TestMain takes for the package: one
		// process a test, side by side, would fail each.
		"shares": {
			text: test("os", "func TestMain(m *testing.M) {\n\tif err := os.Mkdir(\"taken\", 0o700); err != nil {\n\t\tpanic(err)\n\t}\n\tcode := m.Run()\n\tif err := os.Remove(\"taken\"); err != nil {\n\t\tpanic(err)\n\t}\n\tos.Exit(code)\n}", none, "func TestB(t *testing.T) {}"),
			ends: map[string]string{"TestA": ranPassed, "TestB": ranPassed},
		},
		// One that fails only for what the one before it left behind.
		"beside": {text: test("", "var left bool", "func TestLeaves(t *testing.T) { left = true }", "func TestZ(t *testing.T) {\n\tif left {\n\t\tt.Error(\"not alone\")\n\t}\n}"), ends: map[string]string{"TestLeaves": ranPassed, "TestZ": ranFailed}},
	}
	files := reachedModule("")
	p := recordingPlan{Plan: testimpact.Plan{Module: reachedLibs, Mode: testimpact.ModePicked}, Rest: &restPlan{Shards: []restShard{{Tests: map[string][]string{}}}}}
	want := map[string]string{}
	for name, c := range packages {
		text := c.text
		if rest, ok := strings.CutPrefix(text, "//go:build proxy\n\n"); ok {
			text = "//go:build proxy\n\npackage " + name + "\n\n" + rest
		} else {
			text = "package " + name + "\n\n" + text
		}
		files["libs/"+name+"/x.go"], files["libs/"+name+"/x_test.go"] = "package "+name+"\n", text
		p.Rest.Shards[0].Tests["libs/"+name] = slices.Sorted(maps.Keys(c.ends))
		p.Rest.Tests += len(c.ends)
		for test, ended := range c.ends {
			want["libs/"+name+" "+test] = ended
		}
	}
	// A pick is recorded, and never runs here: it would fail.
	files["libs/okay/picked_test.go"] = "package okay\n\nimport \"testing\"\n\nfunc TestPicked(t *testing.T) { t.Error(\"it ran\") }\n"
	p.Picks = []testimpact.Pick{{Package: "libs/okay", Name: "TestPicked"}}
	w := newRealWorkspace(t, files)
	plan, out := filepath.Join(w.dir, "plan.json"), filepath.Join(w.dir, "ran.json.gz")
	if err := os.WriteFile(plan, must(json.Marshal(p)), 0o600); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	printed, err := w.try("run", "-rest", "-plan", plan, "-out", out)
	if !fail.Has(err, codeFailed) {
		t.Errorf("run -rest: %v, want it to fail for the tests that did", err)
	}
	ran, _, err := readRan(mustRead(t, out), out)
	if err != nil {
		t.Fatalf("read the results: %v", err)
	}
	if got := endsOf(ran); !maps.Equal(got, want) {
		for _, id := range slices.Sorted(maps.Keys(want)) {
			if got[id] != want[id] {
				t.Errorf("%s ended as %q, want %q", id, got[id], want[id])
			}
		}
		t.Errorf("%d tests have a result, want %d\n%s", len(got), len(want), printed)
	}
	for _, r := range ran.Tests {
		name, _, _ := strings.Cut(strings.TrimPrefix(r.ID, "libs/"), " ")
		if why := packages[name].why; r.Why != "" && !strings.Contains(r.Why, why) || r.Why == "" && why != "" && len(packages[name].ends) == 1 {
			t.Errorf("%s ended as %s for %q, want %q", r.ID, r.Ended, r.Why, why)
		}
	}
	for _, words := range []string{"x_test.go:7", "not alone", "beside the test", "at the start"} {
		if !strings.Contains(printed, words) {
			t.Errorf("run -rest printed\n%s\nwant what the failed tests printed, %q", printed, words)
		}
	}
	// The variant's pass builds what its tags hold.
	files[reachedConfig] = strings.Replace(files[reachedConfig], "version: 1\n", "version: 1\nvariants: [{name: proxy, tags: [proxy], env: [PATH]}]\n", 1)
	w.commit(map[string]string{reachedConfig: files[reachedConfig]})
	if printed, err := w.try("run", "-rest", "-plan", plan, "-out", out, "-variant", "proxy", "-packages", "libs/elsewhere"); err != nil {
		t.Errorf("run -rest of the variant's pass: %v\n%s", err, printed)
	}
	if ran, _, err := readRan(mustRead(t, out), out); err != nil || ran.Variant != "proxy" || !maps.Equal(endsOf(ran), map[string]string{"libs/elsewhere TestA": ranPassed}) {
		t.Errorf("the variant's results: %+v, %v; want its one test passed", ran, err)
	}
}

// ranAfterMerge is what a run after a merge of the workspace came to.
type ranAfterMerge struct {
	plan              *recordingPlan
	planFile          string
	m                 *testimpact.Map
	mapFile           string
	done              recordedTests
	recordedFile      string
	red               []string
	recorded, plainly []string
}

// afterMerge makes the run after a merge as a workflow's jobs do, over the
// map before: the plan with its rest, each shard's recording and plain runs,
// and the merge. Where the plain runs are lost, no job gets to them, and the
// run ends with merge's error. made is done once the plan is there, before
// the first job.
func (w *realWorkspace) afterMerge(number int, previous string, lost bool, made ...func()) (*ranAfterMerge, error) {
	w.t.Helper()
	dir := filepath.Join(w.dir, fmt.Sprint("run", number))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		w.t.Fatalf("make the run's directory: %v", err)
	}
	r := &ranAfterMerge{planFile: filepath.Join(dir, "plan.json"), mapFile: filepath.Join(dir, "map.json.gz"), recordedFile: filepath.Join(dir, "recorded.json")}
	if previous == "" {
		previous = filepath.Join(dir, "none")
	}
	if printed, err := w.try("plan", "-module", reachedLibs, "-map", previous, "-rest", "-full-after", "20h", "-full-landings", "10", "-shards", "3", "-out", r.planFile); err != nil {
		w.t.Fatalf("plan -rest: %v\n%s", err, printed)
	}
	r.plan = recordingOf(w.t, r.planFile)
	for _, do := range made {
		do()
	}
	merge := []string{"-previous", previous, "-plan", r.planFile, "-recorded", r.recordedFile, "-out", r.mapFile}
	for shard := range r.plan.Shards {
		of := fmt.Sprintf("%d/%d", shard, len(r.plan.Shards))
		file := filepath.Join(dir, fmt.Sprintf("libs.%d.json.gz", shard))
		printed, err := w.try("record", "-module", reachedLibs, "-plan", r.planFile, "-shard", of, "-out", file)
		if err != nil && !fail.Has(err, codeFailed) {
			w.t.Fatalf("record %s: %v\n%s", of, err, printed)
		}
		merge = append(merge, file)
		if lost {
			continue
		}
		file = filepath.Join(dir, fmt.Sprintf("libs.%d.ran.json.gz", shard))
		printed, err = w.try("run", "-rest", "-plan", r.planFile, "-shard", of, "-out", file)
		if err != nil {
			if !fail.Has(err, codeFailed) {
				w.t.Fatalf("run -rest %s: %v\n%s", of, err, printed)
			}
			r.red = append(r.red, of)
		}
		merge = append(merge, file)
	}
	printed, err := w.try("merge", merge...)
	if err != nil && !lost {
		w.t.Fatalf("merge: %v\n%s", err, printed)
	}
	if err != nil {
		return r, err
	}
	var problem string
	if r.m, problem = readMap(r.mapFile); r.m == nil {
		w.t.Fatalf("read the map: %s", problem)
	}
	if err := json.Unmarshal(mustRead(w.t, r.recordedFile), &r.done); err != nil {
		w.t.Fatalf("read the recorded tests: %v", err)
	}
	r.recorded = slices.Sorted(slices.Values(r.done.Recorded))
	if r.done.Rest != nil {
		r.plainly = r.done.Rest.Ran
	}
	return r, nil
}

// A test of a file that a job generates is one no test file of the tree
// declares when the plan is made. It runs with its package all the same:
// plainly with the package's rest, and in the recording where every test the
// plan knows of the package is a pick, or where it knows none. A failure of
// any is seen.
func TestATestOfAGeneratedFileRunsWithItsPackage(t *testing.T) {
	t.Parallel()
	files := reachedModule("")
	files["libs/sum/sum.go"] = "package sum\n\nfunc Sum(a, b int) int { return a + b }\n\nfunc Double(a int) int { return 2 * a }\n"
	files["libs/sum/sum_test.go"] = "package sum\n\nimport \"testing\"\n\nfunc TestSum(t *testing.T) { Sum(1, 2) }\n\nfunc TestDouble(t *testing.T) { Double(2) }\n"
	files["libs/one/one.go"] = "package one\n\nfunc One() int { return 1 }\n"
	files["libs/one/one_test.go"] = "package one\n\nimport \"testing\"\n\nfunc TestOne(t *testing.T) { One() }\n"
	files["libs/none/none.go"] = "package none\n"
	files[".gitignore"] = "made_test.go\n"
	w := newRealWorkspace(t, files)
	first, _ := w.afterMerge(1, "", false)
	w.commit(map[string]string{"libs/sum/sum.go": strings.Replace(files["libs/sum/sum.go"], "a + b", "b + a", 1), "libs/one/one.go": "package one\n\nfunc One() int { return 2 - 1 }\n"})
	second, _ := w.afterMerge(2, first.mapFile, false, func() {
		for _, name := range []string{"sum", "one", "none"} {
			body := "package " + name + "\n\nimport \"testing\"\n\nfunc TestMade(t *testing.T) { t.Error(\"made\") }\n"
			if err := os.WriteFile(filepath.Join(w.root, "libs", name, "made_test.go"), []byte(body), 0o600); err != nil {
				t.Fatalf("generate a test: %v", err)
			}
		}
	})
	if picks := names(second.plan.Picks); !slices.Equal(picks, []string{"TestOne", "TestSum"}) || second.plan.Rest.Tests != 1 {
		t.Fatalf("the plan records %q and leaves %d tests; want TestOne, all of its package, and TestSum, with TestDouble left", picks, second.plan.Rest.Tests)
	}
	if want := []string{"libs/none TestMade", "libs/one TestMade", "libs/sum TestMade"}; !slices.Equal(slices.Sorted(slices.Values(second.done.Failed)), want) {
		t.Errorf("failed: %q, want %q", second.done.Failed, want)
	}
	if want := []string{"libs/none TestMade", "libs/one TestMade", "libs/one TestOne", "libs/sum TestSum"}; !slices.Equal(second.recorded, want) {
		t.Errorf("recorded: %q, want %q", second.recorded, want)
	}
}

// The whole of it, with the go command and git: a workspace is recorded, a
// landing changes one package and takes away a file that a test of another
// one only asks for. No record names the file, so the plan leaves the test
// out, as the gate's did. It fails when it runs plainly after the merge: it
// is a MISS, attribute finds the landing and calls it a gap of the rules, and
// the next run records it, whatever the next landing changes.
func TestALandingThatBreaksATestThePlanLeavesOutIsSeen(t *testing.T) {
	t.Parallel()
	const asks, sums = "libs/asks TestAFileIsThere", "libs/sum TestSum"
	files := reachedModule("")
	// The config names no module prefix: each command derives it.
	files[reachedConfig] = strings.Replace(files[reachedConfig], "module:\n  prefix: "+fixturePrefix+"\n", "", 1)
	files["libs/asks/asks.go"] = "package asks\n\nimport \"os\"\n\nfunc There(name string) bool {\n\t_, err := os.Stat(name)\n\treturn err == nil\n}\n"
	files["libs/asks/asks_test.go"] = "package asks\n\nimport \"testing\"\n\nfunc TestAFileIsThere(t *testing.T) {\n\tif !There(\"../../data/flag\") {\n\t\tt.Error(\"the flag is gone\")\n\t}\n}\n\nfunc TestNoFileIsThere(t *testing.T) {\n\tif There(\"nothing\") {\n\t\tt.Error(\"nothing is there\")\n\t}\n}\n"
	files["data/flag"] = "on\n"
	files["libs/sum/sum.go"] = "package sum\n\nfunc Sum(a, b int) int { return a + b }\n\nfunc Double(a int) int { return 2 * a }\n"
	files["libs/sum/sum_test.go"] = "package sum\n\nimport \"testing\"\n\nfunc TestSum(t *testing.T) {\n\tif Sum(1, 2) != 3 {\n\t\tt.Error(\"no sum\")\n\t}\n}\n\nfunc TestDouble(t *testing.T) {\n\tif Double(2) != 4 {\n\t\tt.Error(\"no double\")\n\t}\n}\n"
	w := newRealWorkspace(t, files)
	started := w.git("rev-parse", "HEAD")

	// No map before: every test is recorded, and none is left.
	first, _ := w.afterMerge(1, "", false)
	all := []string{asks, "libs/asks TestNoFileIsThere", "libs/sum TestDouble", sums}
	if first.plan.Mode != testimpact.ModeFull || !slices.Equal(first.recorded, all) || len(first.plainly) != 0 || first.m.RanCommit != started {
		t.Fatalf("the first run: %s, recorded %q, %q ran plainly, every test ran at %q; want every test recorded", first.plan.Mode, first.recorded, first.plainly, first.m.RanCommit)
	}

	// The landing. Its gate ran what a plan of the change picks.
	head := w.commit(map[string]string{"data/flag": "", "libs/sum/sum.go": strings.Replace(files["libs/sum/sum.go"], "a + b", "b + a", 1)})
	gate := w.picks(first.mapFile, started)
	if !slices.Equal(gate, []string{sums}) {
		t.Fatalf("the gate's plan picks %q, want TestSum alone: the test that asks for the file must be one the rules miss", gate)
	}
	second, _ := w.afterMerge(2, first.mapFile, false)
	if !slices.Equal(second.recorded, []string{sums}) || !slices.Equal(second.plainly, []string{asks, "libs/asks TestNoFileIsThere", "libs/sum TestDouble"}) || len(second.red) != 1 {
		t.Errorf("after the landing %q were recorded and %q ran plainly, and %d jobs are red; want TestSum recorded, the others run, one job red", second.recorded, second.plainly, len(second.red))
	}
	broken := recordOf(t, second.m, "TestAFileIsThere")
	if broken.Passed || !broken.Plain || second.m.RanCommit != head || second.m.FullCommit != started || !slices.Equal(second.done.Failed, []string{asks}) {
		t.Errorf("the map holds the test as passed %v (plain %v), every test ran at %s and was recorded at %s; failed %q", broken.Passed, broken.Plain, short(second.m.RanCommit), short(second.m.FullCommit), second.done.Failed)
	}
	selections := filepath.Join(w.dir, "selections.json")
	read := selectionsRead{Head: head, After: map[string]int{reachedLibs: 1}, Landings: []landing{{
		Commit: head, PullRequest: 7, Runs: []int64{1}, Conclusion: "success",
		Selections: map[string]gateSelection{reachedLibs: {Run: 1, Mode: testimpact.ModePicked, MapCommit: started, Tests: 4, Changed: 2, Picks: gate}},
	}}}
	if err := os.WriteFile(selections, must(json.Marshal(read)), 0o600); err != nil {
		t.Fatalf("write the selections: %v", err)
	}
	printed, err := w.try("backstop", "-plan", second.planFile, "-recorded", second.recordedFile, "-selections", selections)
	if !fail.Has(err, codeFailed) || !strings.Contains(printed, "::error title=Missed by the selection::MISS libs: "+asks+" failed after the merge, and the gate selected it for none of the pull requests of the push: #7.") || !strings.Contains(printed, "it failed in a plain run, and under go test -run at "+short(head)+" it failed") {
		t.Errorf("backstop: %v, printed\n%s\nwant the test missed", err, printed)
	}
	attribution := filepath.Join(w.dir, "attribution.json")
	if printed, err := w.try("attribute", "-module", reachedLibs, "-plan", second.planFile, "-recorded", second.recordedFile, "-selections", selections, "-map-before", first.mapFile, "-out", attribution); err != nil {
		t.Fatalf("attribute: %v\n%s", err, printed)
	}
	var a attributionFile
	if err := json.Unmarshal(mustRead(t, attribution), &a); err != nil || len(a.Tests) != 1 || a.Tests[0].Class != testimpact.ClassRuleGap || a.Tests[0].Landing != head || a.Tests[0].PullRequest != 7 {
		t.Errorf("attribute says %+v (%v), want a gap of the rules by #7", a.Tests, err)
	}

	// The next landing has nothing to do with the test, which is recorded all
	// the same, and fails again; the one after it brings the file back.
	w.commit(map[string]string{"libs/sum/sum.go": files["libs/sum/sum.go"]})
	third, _ := w.afterMerge(3, second.mapFile, false)
	if !slices.Equal(third.recorded, []string{asks, sums}) || !slices.Equal(third.done.Failed, []string{asks}) || len(third.done.Rest.Failed) != 0 || third.plan.Since != head {
		t.Errorf("the run after the next landing records %q, %q fail, %d of them plainly, since %s; want the broken test recorded, since %s", third.recorded, third.done.Failed, len(third.done.Rest.Failed), short(third.plan.Since), short(head))
	}
	if printed, err := w.try("backstop", "-plan", third.planFile, "-recorded", third.recordedFile); err != nil {
		t.Errorf("a failed test that the plan had picked is no miss: %v\n%s", err, printed)
	}
	mended := w.commit(map[string]string{"data/flag": "on\n"})
	fourth, _ := w.afterMerge(4, third.mapFile, false)
	if got := recordOf(t, fourth.m, "TestAFileIsThere"); !got.Passed || got.Plain || !slices.Contains(fourth.recorded, asks) || len(fourth.done.Failed) != 0 || fourth.m.RanCommit != mended {
		t.Errorf("with the file back the map holds the test as passed %v (plain %v), recorded %q", got.Passed, got.Plain, fourth.recorded)
	}

	// The same landing again, and no job gets to the plain runs: no map is
	// made, nothing says that a test passed, and the run after the next
	// landing, which has nothing to do with the test, counts both.
	w.commit(map[string]string{"data/flag": "", "libs/sum/sum.go": strings.Replace(files["libs/sum/sum.go"], "2 * a", "a + a", 1)})
	if fifth, err := w.afterMerge(5, fourth.mapFile, true); err == nil || !strings.Contains(err.Error(), "the plan leaves 3 tests to run plainly, and no file holds a result of them") || fifth.plan.Since != mended {
		t.Errorf("a run whose tests never ran plainly: %v, want no map", err)
	}
	w.commit(map[string]string{"README.md": "Nothing to do with a test.\n"})
	if sixth, _ := w.afterMerge(6, fourth.mapFile, false); sixth.plan.Since != mended || !slices.Equal(sixth.done.Failed, []string{asks}) {
		t.Errorf("the run after it counts the landings since %s and finds %q red; want since %s, and TestAFileIsThere", short(sixth.plan.Since), sixth.done.Failed, short(mended))
	}
}
