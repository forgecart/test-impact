// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// shadowConfig is the fixtures' config with the trust section given.
func shadowConfig(t *testing.T, trust string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "trust.testimpact.yaml")
	if err := os.WriteFile(file, []byte(fixtureConfigText+"trust: "+trust+"\n"), 0o600); err != nil {
		t.Fatalf("write the config: %v", err)
	}
	return file
}

// levelFile writes a level file of the text given beside the clone.
func levelFile(t *testing.T, text string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "levels.json")
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatalf("write the level file: %v", err)
	}
	return file
}

// atFunction is a level file of the map's commit with sometimes=function
// for the module e2e.
var atFunction = `{"format": 1, "module": "e2e", "mapCommit": "` + firstCommit + `", "levels": {"e2e": {"sometimes": {"level": "function"}}}}`

// sometimesClone is twoTests judged from its base, F a function a test
// executes only sometimes: at the widest the change to F picks TestF, and
// TestG by F's package. It returns the clone and the map's file.
func sometimesClone(t *testing.T) (*clone, string) {
	t.Helper()
	c, m := twoTests(t)
	m.Sometimes = []int{slices.Index(m.Funcs, "libs/p/p.go#F")}
	file := c.writeMap("e2e.json.gz", m)
	c.commits = append(c.commits, secondCommit)
	c.history = []string{firstCommit, secondCommit}
	c.diffs = map[string]string{
		firstCommit:                      "M\x00libs/p/p.go\x00",
		secondCommit:                     "M\x00libs/p/p.go\x00",
		firstCommit + " " + secondCommit: "",
	}
	return c, file
}

// planBytes runs plan in the clone and returns what it printed and what it
// wrote.
func planBytes(t *testing.T, c *clone, args ...string) (printed, written []byte) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "plan.json")
	var stdout bytes.Buffer
	if err := c.do(&stdout, append([]string{"plan", "-root", c.root, "-out", out}, args...)...); err != nil {
		t.Fatalf("plan: %v", err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read the plan: %v", err)
	}
	return stdout.Bytes(), data
}

// With no trust section, or with mode off whatever else the section and
// the command line say, the plan prints and writes exactly what it did
// before the levels; so does a plan without -base in shadow. What it did
// before is in testdata/levelsoff, written by this command before the
// levels came.
func TestPlanInModeOffIsByteForByteWhatItWas(t *testing.T) {
	t.Parallel()
	levels := levelFile(t, atFunction)
	for _, withBase := range []bool{true, false} {
		args := []string{"-module", "e2e", "-trunk", "trunk"}
		golden := filepath.Join("testdata", "levelsoff", "without-base")
		if withBase {
			args = append(args, "-base", secondCommit)
			golden = filepath.Join("testdata", "levelsoff", "with-base")
		}
		c, file := sometimesClone(t)
		args = append(args, "-map", file)
		todayPrinted, err := os.ReadFile(golden + ".txt")
		if err != nil {
			t.Fatalf("read what plan printed before: %v", err)
		}
		todayWritten, err := os.ReadFile(golden + ".json")
		if err != nil {
			t.Fatalf("read what plan wrote before: %v", err)
		}
		if printed, written := planBytes(t, c, args...); !bytes.Equal(printed, todayPrinted) || !bytes.Equal(written, todayWritten) {
			t.Errorf("-base %v, no trust section: printed\n%s\nwrote\n%s\nwant byte for byte\n%s\n%s", withBase, printed, written, todayPrinted, todayWritten)
		}
		var plan testimpact.Plan
		if err := json.Unmarshal(todayWritten, &plan); err != nil || len(plan.Picks) != 2 {
			t.Fatalf("the plan without a trust section: %v, %+v; want TestF and TestG", err, plan.Picks)
		}
		configs := map[string]string{
			"mode off":         shadowConfig(t, "{mode: off, ladders: {sometimes: [package, function]}}"),
			"an empty section": shadowConfig(t, "{}"),
		}
		if !withBase {
			configs["shadow without -base"] = shadowConfig(t, "{mode: shadow, ladders: {sometimes: [package, function]}}")
		}
		for _, name := range slices.Sorted(maps.Keys(configs)) {
			t.Run(fmt.Sprintf("-base %v, %s", withBase, name), func(t *testing.T) {
				c.config = configs[name]
				printed, written := planBytes(t, c, append(args, "-levels", levels)...)
				if !bytes.Equal(printed, todayPrinted) {
					t.Errorf("printed\n%s\nwant byte for byte\n%s", printed, todayPrinted)
				}
				if !bytes.Equal(written, todayWritten) {
					t.Errorf("wrote\n%s\nwant byte for byte\n%s", written, todayWritten)
				}
			})
		}
	}
}

// In shadow, a plan from its base runs the picks of the widest levels and
// records what the shared levels would have saved and left out, with the
// level file it read them from.
func TestPlanInShadowRecordsWhatTheLevelsWouldLeaveOut(t *testing.T) {
	t.Parallel()
	c, file := sometimesClone(t)
	c.config = shadowConfig(t, "{mode: shadow, ladders: {sometimes: [package, function]}}")
	levels := levelFile(t, atFunction)
	printed, written := planBytes(t, c, "-module", "e2e", "-map", file, "-trunk", "trunk", "-base", secondCommit, "-levels", levels)
	var p testimpact.Plan
	if err := json.Unmarshal(written, &p); err != nil {
		t.Fatalf("read the plan: %v", err)
	}
	if p.Mode != testimpact.ModePicked || !slices.Equal(names(p.Picks), []string{"TestF", "TestG"}) {
		t.Errorf("plan %s %q, want TestF and TestG: the picks of the widest levels", p.Mode, names(p.Picks))
	}
	l := p.Levels
	if l == nil {
		t.Fatalf("no levels in the plan")
	}
	sum := sha256.Sum256([]byte(atFunction))
	if want := (testimpact.LevelFrom{MapCommit: firstCommit, SHA256: hex.EncodeToString(sum[:])[:12]}); l.From == nil || *l.From != want {
		t.Errorf("from %+v, want %+v", l.From, want)
	}
	if want := map[string][]string{"sometimes": {"e2e/a TestG"}}; !reflect.DeepEqual(l.Dropped, want) {
		t.Errorf("dropped %v, want %v", l.Dropped, want)
	}
	if l.Picked != 1 || l.Picked >= len(p.Picks) || l.PickedMillis != 400_000 || l.Problem != "" {
		t.Errorf("picked %d (%d ms), problem %q; want 1 (400000 ms) of the plan's %d, and no problem", l.Picked, l.PickedMillis, l.Problem, len(p.Picks))
	}
	if l.Mode != testimpact.TrustShadow || l.Effective[testimpact.RuleSometimes] != "function" || l.Shared[testimpact.RuleSometimes] != "function" {
		t.Errorf("levels %+v, want shadow at sometimes=function", l)
	}
	for _, want := range []string{
		"testimpact: e2e: 2 of 2 tests run (900 s of 900 s as recorded, each test in a process of its own)\n",
		"testimpact: e2e: levels (shadow): sometimes=function: 1 of 2 tests would run (400 s of 900 s as recorded), 1 left out\n",
		"testimpact: e2e: levels (shadow): next stale=came, narrower than its floor: 1 of 2 tests would run (400 s as recorded), 0 more left out\n",
		"testimpact: e2e: levels (shadow): 5 selections at the levels took 0.0 s\n",
	} {
		if !bytes.Contains(printed, []byte(want)) {
			t.Errorf("printed\n%s\nwant %q in it", printed, want)
		}
	}
	if run := p.Runs; len(run) != 1 || run[0].Pattern != "^(TestF|TestG)$" {
		t.Errorf("runs %+v, want both tests: the plan runs the widest picks", run)
	}
}

// Without -levels every rule is at its widest, the levels pick what the
// plan picks, and each rule's next level is worked out with what it would
// leave out.
func TestPlanInShadowWithoutALevelFileJudgesEveryNextLevel(t *testing.T) {
	t.Parallel()
	c, file := sometimesClone(t)
	c.config = shadowConfig(t, "{mode: shadow}")
	p, _ := c.plan("-module", "e2e", "-map", file, "-trunk", "trunk", "-base", secondCommit)
	l := p.Levels
	if l == nil || l.Problem != "no level file was given (-levels)" || l.From != nil {
		t.Fatalf("levels %+v, want the problem that no file was given", l)
	}
	for _, ladder := range (testimpact.Trust{}).Rules() {
		if l.Effective[ladder.Rule] != ladder.Levels[0] {
			t.Errorf("effective %s = %q, want %q", ladder.Rule, l.Effective[ladder.Rule], ladder.Levels[0])
		}
		if next, ok := l.Next[ladder.Rule]; !ok || next.Level != ladder.Levels[1] || !next.BeyondFloor {
			t.Errorf("next %s = %+v, want %s beyond the floor", ladder.Rule, next, ladder.Levels[1])
		}
	}
	if l.Picked != len(p.Picks) || len(l.Dropped) != 0 || !slices.Equal(names(p.Picks), []string{"TestF", "TestG"}) {
		t.Errorf("picked %d of %q, dropped %v; want the plan's picks and nothing dropped", l.Picked, names(p.Picks), l.Dropped)
	}
	if got := l.Next[testimpact.RuleSometimes].Dropped; !slices.Equal(got, []string{"e2e/a TestG"}) {
		t.Errorf("next sometimes dropped %q, want TestG", got)
	}
}

// A level file the plan cannot take leaves every rule at its widest and
// says why; so does one that is not JSON, or that names a rule or a level
// this version does not know, which the plan sets aside as fetch
// -levels-out does, and reads no levels from. A level narrower than its
// floor is taken at the floor.
func TestPlanInShadowTakesOnlyALevelFileOfItsMapCommit(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, ladders, file, problem string
		effective                    string
	}{
		{"another map commit", "{sometimes: [package, function]}",
			`{"format": 1, "module": "e2e", "mapCommit": "` + secondCommit + `", "levels": {"e2e": {"sometimes": {"level": "function"}}}}`,
			"the level file is of the map commit \"" + secondCommit + "\", and the plan's map is of \"" + firstCommit + "\"", "package"},
		{"another module", "{sometimes: [package, function]}",
			`{"format": 1, "module": "web", "mapCommit": "` + firstCommit + `", "levels": {"web": {"sometimes": {"level": "function"}}}}`,
			"the level file is of the module \"web\", not e2e", "package"},
		{"no file there", "{sometimes: [package, function]}", "", "is not there", "package"},
		{"a level narrower than its floor", "{}", atFunction, "", "package"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cl, file := sometimesClone(t)
			cl.config = shadowConfig(t, "{mode: shadow, ladders: "+c.ladders+"}")
			levels := filepath.Join(t.TempDir(), "none.json")
			if c.file != "" {
				levels = levelFile(t, c.file)
			}
			p, _ := cl.plan("-module", "e2e", "-map", file, "-trunk", "trunk", "-base", secondCommit, "-levels", levels)
			l := p.Levels
			if l == nil || !strings.Contains(l.Problem, c.problem) || (c.problem == "") != (l.Problem == "") {
				t.Fatalf("levels %+v, want the problem %q", l, c.problem)
			}
			if l.Effective[testimpact.RuleSometimes] != c.effective || len(l.Dropped) != 0 || l.Picked != 2 {
				t.Errorf("effective %v, dropped %v, picked %d; want sometimes at %s, nothing dropped", l.Effective, l.Dropped, l.Picked, c.effective)
			}
		})
	}
	for _, bad := range []struct{ text, why string }{
		{"not json", "read the level file %s: "},
		{strings.Replace(atFunction, `"function"`, `"block"`, 1), `the level file %s gives sometimes under "e2e" the level "block": its levels are package, function`},
		{strings.Replace(atFunction, `"sometimes"`, `"flaky"`, 1), `the level file %s names the rule "flaky" under "e2e": the rules are sometimes, stale, registration, startup, declUses, common`},
	} {
		t.Run(bad.text, func(t *testing.T) {
			t.Parallel()
			cl, file := sometimesClone(t)
			levels := levelFile(t, bad.text)
			p, printed, _ := planIn(t, cl, "{mode: shadow}", fromBase(file, "-levels", levels)...)
			l := p.Levels
			want := "the level file " + levels + " is set aside: " + string(testimpact.CodeLevels) + ": " + fmt.Sprintf(bad.why, levels)
			if l == nil || !strings.HasPrefix(l.Problem, want) || l.From != nil || strings.Count(l.Problem, string(testimpact.CodeLevels)) != 1 {
				t.Fatalf("levels %+v, want the problem %q, its code once, and no file read from", l, want)
			}
			if l.Effective[testimpact.RuleSometimes] != "package" || len(l.Dropped) != 0 || l.Picked != 2 || !slices.Equal(names(p.Picks), []string{"TestF", "TestG"}) {
				t.Errorf("effective %v, dropped %v, picked %d of %q; want the widest levels' picks, nothing dropped", l.Effective, l.Dropped, l.Picked, names(p.Picks))
			}
			if line := "testimpact: e2e: levels (shadow): every rule is at its widest: " + want; !strings.Contains(printed, line) {
				t.Errorf("printed\n%s\nwant %q in it", printed, line)
			}
		})
	}
	// Without a map the levels read no file, and say why.
	cl, _ := sometimesClone(t)
	cl.config = shadowConfig(t, "{mode: on}")
	var stdout bytes.Buffer
	if err := cl.do(&stdout, "plan", "-root", cl.root, "-module", "e2e", "-map", filepath.Join(t.TempDir(), "none.json.gz"), "-base", secondCommit, "-levels", levelFile(t, atFunction)); err != nil {
		t.Fatalf("plan without a map: %v", err)
	}
	for _, want := range []string{
		"testimpact: e2e: levels (on): every rule is at its widest: no map: the map file ",
		"testimpact: e2e: levels (on): 0 selections at the levels took 0.0 s\n",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("printed\n%s\nwant %q in it", stdout.String(), want)
		}
	}
}

// compare names a failed test the plan picked and the levels would have
// left out, and adds it to -out and -summary; its exit status is as
// before.
func TestCompareNamesAFailureTheLevelsWouldHaveLeftOut(t *testing.T) {
	t.Parallel()
	c, file := sometimesClone(t)
	c.config = shadowConfig(t, "{mode: shadow, ladders: {sometimes: [package, function]}}")
	_, plan := c.plan("-module", "e2e", "-map", file, "-trunk", "trunk", "-base", secondCommit, "-levels", levelFile(t, atFunction))
	dir := t.TempDir()
	log := filepath.Join(dir, "test.log")
	if err := os.WriteFile(log, []byte("--- FAIL: TestG (0.01s)\n    a_test.go:9: wrong\nFAIL\nFAIL\t"+fixturePrefix+"e2e/a\t0.1s\n"), 0o600); err != nil {
		t.Fatalf("write the log: %v", err)
	}
	out, summary := filepath.Join(dir, "shadow.json"), filepath.Join(dir, "summary.md")
	var stdout bytes.Buffer
	if err := c.do(&stdout, "compare", "-plan", plan, "-log", log, "-out", out, "-summary", summary); err != nil {
		t.Fatalf("compare: %v, want it to succeed as before", err)
	}
	if want := "testimpact: LEVELS e2e/a TestG: it failed, and the levels would have left it out (sometimes)\n"; !strings.Contains(stdout.String(), want) {
		t.Errorf("printed\n%s\nwant %q in it", stdout.String(), want)
	}
	if strings.Contains(stdout.String(), "MISS e2e/a") {
		t.Errorf("printed\n%s\nwant no MISS: the plan picked TestG", stdout.String())
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read the comparison: %v", err)
	}
	var shadow testimpact.Shadow
	if err := json.Unmarshal(data, &shadow); err != nil || len(shadow.LevelsMissed) != 1 || shadow.LevelsMissed[0].Name != "TestG" || len(shadow.Missed) != 0 {
		t.Errorf("the comparison %s (%v), want TestG among levelsMissed and no MISS", data, err)
	}
	md, err := os.ReadFile(summary)
	if err != nil || !strings.Contains(string(md), "- LEVELS `e2e/a TestG`") {
		t.Errorf("the summary\n%s\n(%v), want the LEVELS line", md, err)
	}
}
