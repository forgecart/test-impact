// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/clock"
	"github.com/forgecart/test-impact/internal/secret"
)

// metByLeft is what metBy left out of the plan of the pass of the variant proxy.
func metByLeft(ids ...string) *testimpact.MetByLeft {
	return &testimpact.MetByLeft{Functions: []string{"libs/testdb/testdb.go#Pool"}, LeftOut: len(ids), Tests: ids}
}

// Only a test that failed in no plain pass is one of the passes of variants alone.
func TestTheRecordingSaysInWhichPassATestFailed(t *testing.T) {
	t.Parallel()
	shard := func(variant string, passed ...bool) *testimpact.Map {
		m := &testimpact.Map{Variant: variant}
		for i, name := range []string{"TestBoth", "TestProxied", "TestPlain", "TestGreen"} {
			m.Tests = append(m.Tests, testimpact.Test{Package: "a", Name: name, Passed: passed[i]})
		}
		return m
	}
	got := failedIn([]*testimpact.Map{shard("replica", true, false, true, true), shard("proxy", false, false, true, true), shard("", false, true, false, true)})
	if want := map[string][]string{"a TestProxied": {"proxy", "replica"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("failedIn = %v, want %v", got, want)
	}
	if got := failedIn([]*testimpact.Map{shard("", false, true, false, true)}); got != nil {
		t.Errorf("failedIn of the plain pass alone = %v, want nil", got)
	}
	done := recordedTests{FailedIn: got, Rest: &restDone{Failed: map[string]plainFailure{"a TestRest": {Variant: "proxy"}, "a TestPlainly": {}}}}
	for id, want := range map[string][]string{"a TestProxied": {"proxy", "replica"}, "a TestRest": {"proxy"}, "a TestPlainly": nil, "a TestBoth": nil} {
		if got := done.passesOf(id); !slices.Equal(got, want) {
			t.Errorf("passesOf(%s) = %q, want %q", id, got, want)
		}
	}
}

// A run's plans of a module's passes are kept beside each other, each with its own
// verdict, in whichever order its artifact holds them. A test that failed in the
// passes of variants alone is judged by a plan of these.
func TestARunsPlansOfTheVariantsAreKeptBesideThePlainOne(t *testing.T) {
	t.Parallel()
	const id = "e2e/a TestF"
	pick := []testimpact.Pick{{Package: "e2e/a", Name: "TestF"}}
	files := map[string]any{
		"e2e.plan.json":            testimpact.Plan{Module: "e2e", MapCommit: "m", Mode: testimpact.ModePicked, Picks: pick},
		"e2e.verdict.json":         verdictFile{Format: verdictFormat, Module: "e2e", MapCommit: "m", Rerun: 1},
		"e2e-proxy.plan.json":      testimpact.Plan{Module: "e2e", Variant: "proxy", MapCommit: "m", Mode: testimpact.ModeEmpty, MetBy: metByLeft(id)},
		"e2e-proxy.verdict.json":   verdictFile{Format: verdictFormat, Module: "e2e", Variant: "proxy", MapCommit: "m", Rerun: 2},
		"e2e-replica.plan.json":    testimpact.Plan{Module: "e2e", Variant: "replica", MapCommit: "m", Mode: testimpact.ModePicked, Picks: pick},
		"other-proxy.plan.json":    testimpact.Plan{Module: "other", Variant: "proxy", MapCommit: "m", Mode: testimpact.ModeEmpty, MetBy: metByLeft(id)},
		"unplanned.verdict.json":   verdictFile{Format: verdictFormat, Module: "unplanned", MapCommit: "m"},
		"e2e-another.verdict.json": verdictFile{Format: verdictFormat, Module: "e2e", Variant: "another", MapCommit: "m"},
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for range 2 {
		slices.Reverse(names)
		var archive bytes.Buffer
		zipped := zip.NewWriter(&archive)
		for _, name := range names {
			file, err := zipped.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.NewEncoder(file).Encode(files[name]); err != nil {
				t.Fatal(err)
			}
		}
		if err := zipped.Close(); err != nil {
			t.Fatal(err)
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(archive.Bytes()) }))
		base, err := url.Parse(server.URL)
		if err != nil {
			t.Fatal(err)
		}
		r := &gateReader{ctx: t.Context(), client: server.Client(), token: secret.FromString("t"), base: base, repo: "o/r", left: 9}
		kept := map[string]gateSelection{}
		err = r.archive(1, runArtifact{ID: 1, Name: "a"}, kept)
		server.Close()
		if err != nil {
			t.Fatalf("archive: %v", err)
		}
		s := kept["e2e"]
		if s.Variant != "" || !s.selects(id) || s.Verdict == nil || s.Verdict.Rerun != 1 || len(s.Variants) != 2 || s.MetBy != nil {
			t.Errorf("the module's selection = %+v, want the plain plan with its verdict, and two more", s)
		}
		if of := s.Variants["proxy"]; of.selects(id) || of.Verdict == nil || of.Verdict.Rerun != 2 {
			t.Errorf("the variant's selection = %+v, want its own verdict", of)
		}
		if other := kept["other"]; other.Variant != "proxy" || other.leftByMetBy(id) == "" || len(kept) != 2 {
			t.Errorf("kept %+v, want the variant's plan to stand for the module that has no other", kept)
		}
		for _, c := range []struct {
			passes []string
			of     string
			left   bool
		}{{nil, "", false}, {[]string{"proxy"}, "proxy", true}, {[]string{"replica"}, "replica", false}, {[]string{"replica", "proxy"}, "proxy", true}, {[]string{"unkept"}, "", false}} {
			if got := s.of(id, c.passes); got.Variant != c.of || (got.leftByMetBy(id) != "") != c.left {
				t.Errorf("of a test that failed in %q the plan of %q judges, want %q", c.passes, got.Variant, c.of)
			}
		}
	}
}

// inPass is the world of attribute whose tests fail in the pass of the variant
// alone: under the tag of its build.
type inPass struct {
	*attributeWorld
	recorded, tested int
}

func (w *inPass) without(args []string, tag string, drop int) []string {
	at := slices.Index(args, tag)
	if at < 0 {
		w.t.Errorf("%q ran outside the pass that the test failed in: no %s", args, tag)
		return args
	}
	return slices.Delete(slices.Clone(args), at, at+drop)
}

func (w *inPass) output(ctx context.Context, dir string, both bool, name string, args ...string) ([]byte, error) {
	switch {
	case len(args) > 0 && args[0] == "record":
		w.recorded++
		args = w.without(args, "-variant", 2)
	case name == "go":
		w.tested++
		args = w.without(args, "-tags=viaproxy", 1)
	}
	return w.attributeWorld.output(ctx, dir, both, name, args...)
}

// A test that failed in a variant's pass alone when it was recorded runs again in
// that pass, under the recorder and with go test, at the head and at the landings,
// and is judged by the gate's plan of that pass.
func TestATestOfAVariantsPassRunsAgainInIt(t *testing.T) {
	t.Parallel()
	r := newAttributionRun(t, 2)
	r.config = filepath.Join(t.TempDir(), "variants.testimpact.yaml")
	if err := writeFile(r.config, []byte(variantsConfigText)); err != nil {
		t.Fatal(err)
	}
	r.done.FailedIn = map[string][]string{broken: {"proxy"}}
	r.w.recorder[broken] = []string{rerunFails}
	r.w.redFrom[broken] = landingCommit(1)
	for i, picks := range [][]string{nil, {broken}} {
		s := r.selection(i)
		s.Picks = picks
		s.Variants = map[string]gateSelection{"proxy": {Run: 9, Mode: testimpact.ModeEmpty, MapCommit: mapBeforeCommit, Variant: "proxy", MetBy: metByLeft(broken)}}
		r.set(i, s)
	}
	w := &inPass{attributeWorld: r.w}
	files := r.files()
	var stdout bytes.Buffer
	getenv := func(name string) string { return map[string]string{"EXAMPLE_PROXY_URL": "the-proxy"}[name] }
	if err := command(t.Context(), append(append([]string{"attribute"}, files...), "-reruns", "1"), world{getenv: getenv, programs: w, clock: r.w.clock}, &stdout, io.Discard); err != nil {
		t.Fatalf("attribute: %v\n%s", err, stdout.String())
	}
	var a attributionFile
	if err := json.Unmarshal(mustRead(t, files[1]), &a); err != nil || len(a.Tests) != 1 {
		t.Fatalf("attribute says %+v, %v", a, err)
	}
	if got := a.Tests[0]; got.Class != testimpact.ClassMetBy || got.PullRequest != 102 || got.Variant != "proxy" || len(got.Rules) != 0 || w.recorded != 1 || w.tested != 2 {
		t.Errorf("attribute says %+v after %d recordings and %d go tests, want the class of metBy by #102 after 1 and 2", got, w.recorded, w.tested)
	}

	// backstop runs it again in the pass too, before it counts as a MISS.
	r.w.recorder[broken], r.w.atHead[broken] = []string{rerunFails}, rerunPasses
	w.recorded, w.tested = 0, 0
	cfg, err := readConfig(r.config, "")
	if err != nil {
		t.Fatal(err)
	}
	of := world{getenv: getenv, programs: w, clock: clock.NewFake(theDay)}
	only, stays, err := confirmMisses(t.Context(), of, cfg, r.w.root, r.config, "e2e", r.w.head, []string{broken}, nil, r.done.passesOf, 1, confirmBudget, io.Discard)
	if err != nil || only[broken].why == "" || w.recorded != 1 || w.tested != confirmPlainRuns {
		t.Errorf("confirmMisses = %v, %q, %v after %d recordings and %d go tests; want it to fail in the recorder alone", only, stays, err, w.recorded, w.tested)
	}
	of.getenv = func(string) string { return "" }
	if only, stays, err := confirmMisses(t.Context(), of, cfg, r.w.root, r.config, "e2e", r.w.head, []string{broken}, nil, r.done.passesOf, 1, confirmBudget, io.Discard); err != nil || len(only) != 0 || len(stays) != 1 || !strings.Contains(stays[0], "does not run here") {
		t.Errorf("confirmMisses without the variable = %v, %q, %v; want it to stay a MISS", only, stays, err)
	}
}

// A failed test that metBy left out of the pass it failed in is no evidence against a
// level, though the plain plan's level left it out too.
func TestAFailureThatMetByLeftOutMovesNoLevel(t *testing.T) {
	t.Parallel()
	for _, left := range []bool{false, true} {
		r := newFullRun(t, "{mode: shadow, ladders: {sometimes: [package, function]}, shared: {narrow: {window: 2}}}")
		r.levelsBefore = &testimpact.LevelFile{Format: testimpact.LevelFormat, Module: "e2e", MapCommit: firstCommit, Levels: map[string]map[testimpact.RuleID]testimpact.RuleState{
			"e2e": {testimpact.RuleSometimes: {Level: "function"}},
		}}
		r.done.Failed = []string{"e2e/a TestG"}
		r.done.FailedIn = map[string][]string{"e2e/a TestG": {"proxy"}}
		s := r.landings[0].Selections["e2e"]
		s.Levels.Effective[testimpact.RuleSometimes], s.Levels.Next = "function", nil
		s.Levels.Dropped = map[string][]string{"sometimes": {"e2e/a TestG"}}
		if left {
			s.Variants = map[string]gateSelection{"proxy": {Mode: testimpact.ModeEmpty, Variant: "proxy", MetBy: metByLeft("e2e/a TestG")}}
		}
		r.landings[0].Selections["e2e"] = s
		printed, data, err := r.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
		if err != nil {
			t.Fatalf("levels: %v\n%s", err, printed)
		}
		var after testimpact.LevelFile
		if err := json.Unmarshal(data, &after); err != nil {
			t.Fatal(err)
		}
		want := map[bool]string{false: "package", true: "function"}[left]
		if got := after.Levels["e2e"][testimpact.RuleSometimes].Level; got != want {
			t.Errorf("left out by metBy %v: sometimes moves to %q, want %q\n%s", left, got, want, printed)
		}
	}
}
