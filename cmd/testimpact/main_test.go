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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

func mapBytes(t *testing.T, commit string) []byte {
	t.Helper()
	m := testimpact.Build(commit, "e2e", []string{"a.go#A"}, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestOne", Passed: true}, Funcs: []string{"a.go#A"}},
	}, nil)
	var buf bytes.Buffer
	if err := m.Write(&buf); err != nil {
		t.Fatalf("write the map: %v", err)
	}
	return buf.Bytes()
}

// commitOfTheMap is the commit the fetched map names: a whole one.
const commitOfTheMap = "c7c7c7c7c7c7c7c7c7c7c7c7c7c7c7c7c7c7c7c7"

func TestFetchTakesTheNewestMapPublishedOnTheTrunk(t *testing.T) {
	t.Parallel()
	var archive bytes.Buffer
	zipped := zip.NewWriter(&archive)
	file, err := zipped.Create("e2e.json.gz")
	if err != nil {
		t.Fatalf("zip: %v", err)
	}
	if _, err := file.Write(mapBytes(t, commitOfTheMap)); err != nil {
		t.Fatalf("zip: %v", err)
	}
	if err := zipped.Close(); err != nil {
		t.Fatalf("zip: %v", err)
	}
	const trusted = `{"path": ".github/workflows/record.yml", "event": "push", "head_branch": "main", "head_sha": "` + commitOfTheMap + `",
		"repository": {"full_name": "o/r"}, "head_repository": {"full_name": "o/r"}}`
	// What the run that made the artifact says of itself, by test case.
	runs := map[string]string{
		"":                 trusted,
		"another workflow": strings.Replace(trusted, "record.yml", "ci.yml", 1),
		"a pull request":   strings.Replace(trusted, `"push"`, `"pull_request"`, 1),
		"another branch":   strings.Replace(trusted, `"head_branch": "main"`, `"head_branch": "a-branch"`, 1),
		"a fork":           strings.Replace(trusted, `"head_repository": {"full_name": "o/r"}`, `"head_repository": {"full_name": "fork/r"}`, 1),
		"another commit":   strings.Replace(trusted, commitOfTheMap, strings.Repeat("d", 40), 1),
	}
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path+"?"+r.URL.RawQuery)
		if r.Header.Get("Authorization") != "Bearer token-of-the-test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/repos/o/r/actions/artifacts":
			_, _ = io.WriteString(w, `{"artifacts": [
				{"id": 1, "expired": false, "created_at": "2026-11-18T01:00:00Z", "workflow_run": {"id": 70, "head_branch": "main", "head_sha": "a"}},
				{"id": 2, "expired": false, "created_at": "2026-11-18T03:00:00Z", "workflow_run": {"id": 71, "head_branch": "main", "head_sha": "`+commitOfTheMap+`"}},
				{"id": 3, "expired": true, "created_at": "2026-11-18T04:00:00Z", "workflow_run": {"id": 72, "head_branch": "main", "head_sha": "b"}},
				{"id": 4, "expired": false, "created_at": "2026-11-18T05:00:00Z", "workflow_run": {"id": 73, "head_branch": "a-branch", "head_sha": "c"}}]}`)
		case "/repos/o/r/actions/runs/71":
			_, _ = io.WriteString(w, runs[r.Header.Get("X-Case")])
		case "/repos/o/r/actions/artifacts/2/zip":
			_, _ = w.Write(archive.Bytes())
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	getenv := func(name string) string {
		if name == tokenVariable {
			return "token-of-the-test"
		}
		return ""
	}
	out := filepath.Join(t.TempDir(), "maps", "e2e.json.gz")
	var stdout bytes.Buffer
	cfg := fixtureConfigFile(t)
	err = run(context.Background(), withConfig([]string{"fetch", "-repo", "o/r", "-api", server.URL, "-out", out}, cfg), getenv, http.DefaultTransport, &stdout, io.Discard)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if want := []string{"/repos/o/r/actions/artifacts?per_page=100&name=test-impact-map-e2e", "/repos/o/r/actions/runs/71?", "/repos/o/r/actions/artifacts/2/zip?"}; strings.Join(asked, " ") != strings.Join(want, " ") {
		t.Errorf("asked %q, want %q", asked, want)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read the fetched map: %v", err)
	}
	m, err := testimpact.ReadBytes(data)
	if err != nil || m.Commit != commitOfTheMap {
		t.Errorf("the fetched map: commit %v, %v, want %s", m, err, commitOfTheMap)
	}

	// An artifact of the right name is not enough: the run that made it
	// must be the recording's, for a push to the trunk, of the map's commit.
	for name := range runs {
		if name == "" {
			continue
		}
		refused := filepath.Join(t.TempDir(), "e2e.json.gz")
		err := run(context.Background(), withConfig([]string{"fetch", "-repo", "o/r", "-api", server.URL, "-out", refused}, cfg), getenv, withCase{name}, &stdout, io.Discard)
		if !fail.Has(err, codeFetch) {
			t.Errorf("an artifact made by a run of %s: %v, want %s", name, err, codeFetch)
		}
		if _, err := os.Stat(refused); err == nil {
			t.Errorf("an artifact made by a run of %s: the map was written", name)
		}
	}

	// A module's artifact is named with a dash for each slash.
	asked = nil
	_ = run(context.Background(), withConfig([]string{"fetch", "-repo", "o/r", "-api", server.URL, "-module", "libs/host", "-out", out}, cfg), getenv, http.DefaultTransport, &stdout, io.Discard)
	if len(asked) == 0 || !strings.HasSuffix(asked[0], "name=test-impact-map-libs-host") {
		t.Errorf("for the module libs/host fetch asked %q, want the artifact test-impact-map-libs-host", asked)
	}
	err = run(context.Background(), withConfig([]string{"fetch", "-repo", "o/r", "-api", server.URL, "-branch", "no-such", "-out", out}, cfg), getenv, http.DefaultTransport, &stdout, io.Discard)
	if !fail.Has(err, codeFetch) {
		t.Errorf("a branch without a published map: %v, want %s", err, codeFetch)
	}
	noToken := func(string) string { return "" }
	err = run(context.Background(), withConfig([]string{"fetch", "-repo", "o/r", "-api", server.URL, "-out", out}, cfg), noToken, http.DefaultTransport, &stdout, io.Discard)
	if !fail.Has(err, entry.CodeUsage) {
		t.Errorf("without a token: %v, want %s", err, entry.CodeUsage)
	}
}

// withCase names the test case to the test's server.
type withCase struct{ name string }

func (c withCase) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("X-Case", c.name)
	return http.DefaultTransport.RoundTrip(r)
}

func TestRunPrintsOneGoTestCallPerRunOfAPickedPlan(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write := func(name string, p testimpact.Plan) string {
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatalf("write the plan: %v", err)
		}
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, data, 0o600); err != nil {
			t.Fatalf("write the plan: %v", err)
		}
		return file
	}
	picked := write("picked.json", testimpact.Plan{Module: "e2e", Mode: testimpact.ModePicked, Runs: []testimpact.Run{
		{Packages: []string{"./host", "./team"}, Pattern: "^(TestA|TestB)$"},
	}})
	// run asks go.work which modules there are.
	if err := os.WriteFile(filepath.Join(dir, "go.work"), []byte("go 1.24\n\nuse ./e2e\n"), 0o600); err != nil {
		t.Fatalf("write go.work: %v", err)
	}
	var stdout bytes.Buffer
	if err := run(context.Background(), []string{"run", "-n", "-root", dir, "-plan", picked}, os.Getenv, nil, &stdout, io.Discard); err != nil {
		t.Fatalf("run -n: %v", err)
	}
	if want := "testimpact: e2e: go test -count=1 -run '^(TestA|TestB)$' ./host ./team\n"; stdout.String() != want {
		t.Errorf("printed %q, want %q", stdout.String(), want)
	}
	// A plan is a file: it does not say where go test runs, or on what.
	elsewhere := write("elsewhere.json", testimpact.Plan{Module: "../../somewhere", Mode: testimpact.ModePicked, Runs: []testimpact.Run{{Packages: []string{"./x"}, Pattern: "^(TestA)$"}}})
	if err := run(context.Background(), []string{"run", "-n", "-root", dir, "-plan", elsewhere}, os.Getenv, nil, &stdout, io.Discard); !fail.Has(err, entry.CodeUsage) {
		t.Errorf("run of a plan for a directory that is no module of go.work: %v, want %s", err, entry.CodeUsage)
	}
	flagged := write("flagged.json", testimpact.Plan{Module: "e2e", Mode: testimpact.ModePicked, Runs: []testimpact.Run{{Packages: []string{"-exec=sh"}, Pattern: "^(TestA)$"}}})
	if err := run(context.Background(), []string{"run", "-n", "-root", dir, "-plan", flagged}, os.Getenv, nil, &stdout, io.Discard); !fail.Has(err, entry.CodeUsage) {
		t.Errorf("run of a plan whose package is a flag: %v, want %s", err, entry.CodeUsage)
	}
	full := write("full.json", testimpact.Plan{Module: "e2e", Mode: testimpact.ModeFull})
	if err := run(context.Background(), []string{"run", "-n", "-plan", full}, os.Getenv, nil, &stdout, io.Discard); !fail.Has(err, entry.CodeUsage) {
		t.Errorf("run of a full plan: %v, want %s", err, entry.CodeUsage)
	}
}

// TestAPickedPlanIsNeverAnsweredFromTheCache holds testimpact run to its
// rule on Go's test cache: every go test call of a picked plan carries -count,
// so Go's test cache never answers a test the change reaches. Without the
// flag the count is 1, a count above 1 is passed on, and a count that would
// leave the flag out (0, or below) is a usage error that says why, before
// anything is printed or started.
func TestAPickedPlanIsNeverAnsweredFromTheCache(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	data, err := json.Marshal(testimpact.Plan{Module: "libs/archive", Mode: testimpact.ModePicked, Runs: []testimpact.Run{
		{Packages: []string{"./internal/deletion", "./internal/store"}, Pattern: "^(TestDeletingOneActorTouchesNoOther|TestDeletionResumesAfterARestart)$"},
		{Packages: []string{"./api"}, Pattern: "^(TestSeed)$"},
	}})
	if err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	picked := filepath.Join(dir, "picked.json")
	if err := os.WriteFile(picked, data, 0o600); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.work"), []byte("go 1.24\n\nuse ./libs/archive\n"), 0o600); err != nil {
		t.Fatalf("write go.work: %v", err)
	}
	for _, c := range []struct {
		name  string
		flags []string
		// want is what run -n prints; empty for a refusal.
		want string
	}{
		{"no count", nil, "testimpact: libs/archive: go test -count=1 -run '^(TestDeletingOneActorTouchesNoOther|TestDeletionResumesAfterARestart)$' ./internal/deletion ./internal/store\n" +
			"testimpact: libs/archive: go test -count=1 -run '^(TestSeed)$' ./api\n"},
		{"-count 1", []string{"-count", "1"}, "testimpact: libs/archive: go test -count=1 -run '^(TestDeletingOneActorTouchesNoOther|TestDeletionResumesAfterARestart)$' ./internal/deletion ./internal/store\n" +
			"testimpact: libs/archive: go test -count=1 -run '^(TestSeed)$' ./api\n"},
		{"-count=3", []string{"-count=3"}, "testimpact: libs/archive: go test -count=3 -run '^(TestDeletingOneActorTouchesNoOther|TestDeletionResumesAfterARestart)$' ./internal/deletion ./internal/store\n" +
			"testimpact: libs/archive: go test -count=3 -run '^(TestSeed)$' ./api\n"},
		{"-count 0", []string{"-count", "0"}, ""},
		{"-count=0", []string{"-count=0"}, ""},
		{"-count -1", []string{"-count", "-1"}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var stdout bytes.Buffer
			args := append(append([]string{"run", "-n"}, c.flags...), "-root", dir, "-plan", picked)
			err := run(context.Background(), args, os.Getenv, nil, &stdout, io.Discard)
			if c.want == "" {
				if !fail.Has(err, entry.CodeUsage) {
					t.Fatalf("run %q: %v, want %s", args, err, entry.CodeUsage)
				}
				// The words say why: the cache would answer the picked tests.
				if !strings.Contains(err.Error(), "a picked test is never answered from Go's test cache") {
					t.Errorf("run %q refused with %q; want the words %q", args, err, "a picked test is never answered from Go's test cache")
				}
				if stdout.Len() != 0 {
					t.Errorf("run %q printed %q before its refusal; want nothing", args, stdout.String())
				}
				return
			}
			if err != nil {
				t.Fatalf("run %q: %v", args, err)
			}
			if got := stdout.String(); got != c.want {
				t.Errorf("run %q printed %q, want %q", args, got, c.want)
			}
		})
	}
}

func TestMergeWritesOneMapOfTheShards(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	shard := filepath.Join(dir, "0.json.gz")
	if err := os.WriteFile(shard, mapBytes(t, "c1"), 0o600); err != nil {
		t.Fatalf("write the shard: %v", err)
	}
	out := filepath.Join(dir, "map.json.gz")
	var stdout bytes.Buffer
	if err := run(context.Background(), []string{"merge", "-out", out, shard}, os.Getenv, nil, &stdout, io.Discard); err != nil {
		t.Fatalf("merge: %v", err)
	}
	if !strings.HasPrefix(stdout.String(), "testimpact: e2e at c1: 1 tests (0 failed), 1 functions, ") {
		t.Errorf("printed %q, want the map's summary", stdout.String())
	}
	if m, problem := readMap(out); m == nil || m.Commit != "c1" || m.FullCommit != "c1" || m.FullAt == "" {
		t.Errorf("the merged map: %+v, %q, want commit c1, stamped as a recording of every test", m, problem)
	}
	if m, problem := readMap(filepath.Join(dir, "none.json.gz")); m != nil || problem == "" {
		t.Errorf("a map file that is not there: %v, %q", m, problem)
	}
}
