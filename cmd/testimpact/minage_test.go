// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forgecart/test-impact"
)

// recordedAgo is the map as a recording wrote it ago before the command's
// clock.
func recordedAgo(m *testimpact.Map, ago time.Duration) *testimpact.Map {
	dated := *m
	dated.RecordedAt = theDay.Add(-ago).UTC().Format(time.RFC3339)
	return &dated
}

// recordingPlanOf runs plan as the recording's workflow does, with the least
// age of 90 minutes, writes the plan to dir/<slug>/plan.json for matrix,
// and returns it as written.
func recordingPlanOf(t *testing.T, r *clone, dir, mapFile string, more ...string) recordingPlan {
	t.Helper()
	file := filepath.Join(dir, "e2e", "plan.json")
	args := append([]string{"plan", "-root", r.root, "-module", "e2e", "-map", mapFile, "-full-after", "24h", "-shards", "12", "-min-age", "90m", "-out", file}, more...)
	if err := r.do(io.Discard, args...); err != nil {
		t.Fatalf("plan: %v", err)
	}
	return readRecordingPlanFile(t, file)
}

func readRecordingPlanFile(t *testing.T, file string) recordingPlan {
	t.Helper()
	p, _, err := readRecordingPlan(file)
	if err != nil {
		t.Fatalf("read the plan: %v", err)
	}
	return *p
}

// writeModulePlan writes the plan of another module beside it, as plan
// would.
func writeModulePlan(t *testing.T, dir, slug string, p recordingPlan) {
	t.Helper()
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	if err := writeFile(filepath.Join(dir, slug, "plan.json"), data); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
}

// matrixOf runs matrix over the plans of dir and returns its outputs and
// what it printed.
func matrixOf(t *testing.T, dir string) (outputs, printed string) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "outputs")
	var stdout bytes.Buffer
	if err := run(context.Background(), []string{"matrix", "-dir", dir, "-out", out}, os.Getenv, nil, &stdout, io.Discard); err != nil {
		t.Fatalf("matrix: %v", err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read the outputs: %v", err)
	}
	return string(data), stdout.String()
}

// youngOther is a second module whose map was recorded 41 minutes ago and
// whose landing reaches none of its tests.
var youngOther = recordingPlan{
	Plan:  testimpact.Plan{Module: "libs/q", MapCommit: firstCommit, Mode: testimpact.ModeEmpty, Tests: 3},
	Young: &youngMap{RecordedAt: "2026-11-18T11:19:00Z", Minutes: 41, LimitMinutes: 90},
}

// nothing are matrix's outputs when no job is to run: the jobs Record,
// Carry and Publish of record.yml do not start for them
// (TestTheMapWorkflowsTakeTheLeastAgeFromOneSetting), so no map is
// uploaded and every published one stays as it is.
const nothing = "shards=[]\nmodules=[]\ncarried=[]\njobs=0\n"

// A landing whose every module's map was recorded less than the least age
// ago, and that nothing makes a recording of every test, is not recorded:
// each module's plan says its map is young, and matrix names no job to
// record, carry or publish, and says so.
func TestALandingWaitsWhileEveryModulesMapIsYoungerThanTheLeastAge(t *testing.T) {
	t.Parallel()
	r, m := twoTests(t)
	dir := t.TempDir()
	p := recordingPlanOf(t, r, dir, r.writeMap("e2e.json.gz", recordedAgo(m, 30*time.Minute)))
	// The plan itself is as without the least age: were the landing
	// recorded, TestF would be.
	if p.Mode != testimpact.ModePicked || !slices.Equal(names(p.Picks), []string{"TestF"}) || len(p.Shards) == 0 {
		t.Errorf("plan = %s %q in %d shards, want TestF picked, as without the least age", p.Mode, names(p.Picks), len(p.Shards))
	}
	if want := (youngMap{RecordedAt: "2026-11-18T11:30:00Z", Minutes: 30, LimitMinutes: 90}); p.Young == nil || *p.Young != want {
		t.Errorf("young = %+v, want %+v", p.Young, want)
	}
	writeModulePlan(t, dir, "libs-q", youngOther)
	outputs, printed := matrixOf(t, dir)
	if outputs != nothing {
		t.Errorf("the outputs = %q, want %q: nothing recorded, carried or published", outputs, nothing)
	}
	if want := "testimpact: skipped: map is 41 minutes old (the oldest of 2 modules' maps), under the least age of 90 minutes"; !strings.Contains(printed, want) {
		t.Errorf("matrix printed %q, want %q", printed, want)
	}
}

// From the least age on, and as soon as one module's map is that old, the
// landing is recorded as it was before the least age: the same plans, the
// same jobs, the young module's among them.
func TestALandingIsRecordedAsBeforeOnceOneMapIsAsOldAsTheLeastAge(t *testing.T) {
	t.Parallel()
	for _, ago := range []time.Duration{90 * time.Minute, 3 * time.Hour} {
		r, m := twoTests(t)
		file := r.writeMap("e2e.json.gz", recordedAgo(m, ago))
		dir, before := t.TempDir(), t.TempDir()
		p := recordingPlanOf(t, r, dir, file)
		if p.Young != nil {
			t.Errorf("a map of %s ago: young = %+v, want none", ago, p.Young)
		}
		// The same plan as without the least age, byte for byte.
		if err := r.do(io.Discard, "plan", "-root", r.root, "-module", "e2e", "-map", file, "-full-after", "24h", "-shards", "12", "-out", filepath.Join(before, "e2e", "plan.json")); err != nil {
			t.Fatalf("plan: %v", err)
		}
		got, _ := os.ReadFile(filepath.Join(dir, "e2e", "plan.json"))
		want, _ := os.ReadFile(filepath.Join(before, "e2e", "plan.json"))
		if !bytes.Equal(got, want) {
			t.Errorf("a map of %s ago: the plan = %s, want %s", ago, got, want)
		}
		writeModulePlan(t, dir, "libs-q", youngOther)
		writeModulePlan(t, before, "libs-q", recordingPlan{Plan: youngOther.Plan})
		outputs, printed := matrixOf(t, dir)
		if wantOutputs, _ := matrixOf(t, before); outputs != wantOutputs || outputs == nothing {
			t.Errorf("a map of %s ago: the outputs = %q, want %q, as without the least age", ago, outputs, wantOutputs)
		}
		if !strings.Contains(outputs, `carried=[{"module":"libs/q","slug":"libs-q"}]`) {
			t.Errorf("a map of %s ago: the outputs = %q, want the young module carried, as without the least age", ago, outputs)
		}
		if want := "testimpact: recorded: 1 of 2 modules' maps are younger than the least age, and e2e asks for a recording"; !strings.Contains(printed, want) {
			t.Errorf("a map of %s ago: matrix printed %q, want %q", ago, printed, want)
		}
	}
}

// Every reason to record every test records, whatever the map's age: a
// FullRun file changed, no map, a map the trunk does not hold, the last
// recording of every test due. No such plan is young, and matrix records
// the landing, every module of it.
func TestARecordingOfEveryTestIsNeverHeldBackByTheLeastAge(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		// edit makes the case from a clone and a map recorded ten minutes
		// ago, and returns the map file and plan's further arguments.
		edit func(r *clone, m *testimpact.Map) (string, []string)
		want string
	}{
		{"a FullRun file changed", func(r *clone, m *testimpact.Map) (string, []string) {
			r.changed += "M\x00.github/workflows/record.yml\x00"
			return r.writeMap("m", m), nil
		}, "the job that records the map"},
		{"no map", func(r *clone, _ *testimpact.Map) (string, []string) {
			return filepath.Join(r.root, "none.json.gz"), nil
		}, "no map"},
		{"a map of a commit the trunk does not hold", func(r *clone, m *testimpact.Map) (string, []string) {
			r.commits = append(r.commits, sideCommit)
			off := *m
			off.Commit = sideCommit
			return r.writeMap("m", &off), []string{"-trunk", "trunk"}
		}, "is not on the trunk"},
		{"the last recording of every test is due", func(r *clone, m *testimpact.Map) (string, []string) {
			due := *m
			due.FullAt = theDay.Add(-25 * time.Hour).Format(time.RFC3339)
			return r.writeMap("m", &due), nil
		}, "more than 24h0m0s"},
	}
	sourceRules := exampleConfigFile(t)
	for _, c := range cases {
		r, m := twoTests(t)
		r.config = sourceRules
		file, more := c.edit(r, recordedAgo(m, 10*time.Minute))
		dir := t.TempDir()
		p := recordingPlanOf(t, r, dir, file, more...)
		if p.Mode != testimpact.ModeFull || p.Young != nil || !strings.Contains(strings.Join(p.Full, " "), c.want) {
			t.Errorf("%s: plan = %s %q, young %+v; want every test for %q, and not young", c.name, p.Mode, p.Full, p.Young, c.want)
		}
		writeModulePlan(t, dir, "libs-q", youngOther)
		outputs, printed := matrixOf(t, dir)
		if outputs == nothing || !strings.Contains(outputs, `"items":"e2e:e2e:0:`) || !strings.Contains(outputs, `carried=[{"module":"libs/q","slug":"libs-q"}]`) {
			t.Errorf("%s: the outputs = %q, want e2e recorded and the young libs/q carried", c.name, outputs)
		}
		if !strings.Contains(printed, "and e2e asks for a recording (its plan is of every test: ") {
			t.Errorf("%s: matrix printed %q, want why the landing is recorded", c.name, printed)
		}
	}
}

// A map that does not say when it was recorded counts as old, as every map
// published before the maps said so does, and so does one whose time
// cannot be read or is yet to come: the landing is recorded.
func TestAMapThatDoesNotSayWhenItWasRecordedCountsAsOld(t *testing.T) {
	t.Parallel()
	for _, at := range []string{"", "yesterday", theDay.Add(time.Minute).Format(time.RFC3339)} {
		r, m := twoTests(t)
		dated := *m
		dated.RecordedAt = at
		dir := t.TempDir()
		if p := recordingPlanOf(t, r, dir, r.writeMap("m", &dated)); p.Young != nil || p.Mode != testimpact.ModePicked {
			t.Errorf("recorded at %q: plan = %s, young %+v; want TestF picked and not young", at, p.Mode, p.Young)
		}
		writeModulePlan(t, dir, "libs-q", youngOther)
		if outputs, _ := matrixOf(t, dir); outputs == nothing || !strings.Contains(outputs, `"items":"e2e:e2e:0:2"`) {
			t.Errorf("recorded at %q: the outputs = %q, want e2e recorded", at, outputs)
		}
	}
}

// The gate asks for no least age: its plan of a young map is the
// selection's plan alone, byte for byte, as before the least age.
func TestTheGatesPlanCarriesNothingOfTheLeastAge(t *testing.T) {
	t.Parallel()
	r, m := twoTests(t)
	p, file := r.plan("-module", "e2e", "-map", r.writeMap("m", recordedAgo(m, 10*time.Minute)), "-trunk", "trunk")
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read the plan: %v", err)
	}
	want, err := json.MarshalIndent(p, "", " ")
	if err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	if !bytes.Equal(got, want) || bytes.Contains(got, []byte("young")) {
		t.Errorf("the gate's plan = %s, want the selection's plan alone: %s", got, want)
	}
}

// Every map merge writes says when it was written: one with tests
// recorded, and one carried to the landing's commit with none.
func TestEveryMapMergeWritesSaysWhenItWasRecorded(t *testing.T) {
	t.Parallel()
	r, before := twoTests(t)
	previous := r.writeMap("before", before)
	_, plan := r.plan("-module", "e2e", "-map", previous)
	shard := r.writeMap("shard", testimpact.Build(secondCommit, "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestF", Passed: true, Millis: 7}, Funcs: []string{"libs/p/p.go#New"}},
	}, map[string]testimpact.Package{"e2e/a": {Imports: []string{"libs/p"}}, "libs/p": {}}))
	empty := t.TempDir()
	writeModulePlan(t, empty, "e2e", recordingPlan{Plan: testimpact.Plan{Module: "e2e", Mode: testimpact.ModeEmpty}})
	const want = "2026-11-18T12:00:00Z"
	for _, c := range []struct {
		name string
		args []string
	}{
		{"recorded", []string{"-plan", plan, shard}},
		{"carried", []string{"-plan", filepath.Join(empty, "e2e", "plan.json")}},
	} {
		out := filepath.Join(t.TempDir(), "map.json.gz")
		if err := r.do(io.Discard, append([]string{"merge", "-root", r.root, "-previous", previous, "-out", out}, c.args...)...); err != nil {
			t.Fatalf("%s: merge: %v", c.name, err)
		}
		m, problem := readMap(out)
		if m == nil {
			t.Fatalf("%s: the map: %s", c.name, problem)
		}
		if m.RecordedAt != want {
			t.Errorf("%s: the map says it was recorded at %q, want %q", c.name, m.RecordedAt, want)
		}
	}
}

type webJob struct {
	Name     string            `yaml:"name"`
	Needs    any               `yaml:"needs"`
	If       string            `yaml:"if"`
	Timeout  int               `yaml:"timeout-minutes"`
	Outputs  map[string]string `yaml:"outputs"`
	Strategy struct {
		FailFast *bool          `yaml:"fail-fast"`
		Matrix   map[string]any `yaml:"matrix"`
	} `yaml:"strategy"`
	Steps []webStep `yaml:"steps"`
}

type webStep struct {
	Name            string         `yaml:"name"`
	ID              string         `yaml:"id"`
	If              string         `yaml:"if"`
	Uses            string         `yaml:"uses"`
	Run             string         `yaml:"run"`
	ContinueOnError bool           `yaml:"continue-on-error"`
	With            map[string]any `yaml:"with"`
}

// label names a step in a failure: its name, or the action it uses.
func (s webStep) label() string {
	if s.Name != "" {
		return s.Name
	}
	return s.Uses
}

// step is the job's step of that name; nil when it has none.
func (j webJob) step(name string) *webStep {
	for i := range j.Steps {
		if j.Steps[i].Name == name {
			return &j.Steps[i]
		}
	}
	return nil
}

// artifact is the job's step that runs the action of the artifacts' kind
// (upload or download) with that name or pattern; nil when it has none.
func (j webJob) artifact(kind, name string) *webStep {
	for i := range j.Steps {
		s := j.Steps[i]
		if strings.HasPrefix(s.Uses, "actions/"+kind+"-artifact@") && (s.With["name"] == name || s.With["pattern"] == name) {
			return &j.Steps[i]
		}
	}
	return nil
}

// needs is the jobs the job waits for.
func (j webJob) needs() []string {
	switch needs := j.Needs.(type) {
	case string:
		return []string{needs}
	case []any:
		var names []string
		for _, n := range needs {
			if name, ok := n.(string); ok {
				names = append(names, name)
			}
		}
		return names
	}
	return nil
}
