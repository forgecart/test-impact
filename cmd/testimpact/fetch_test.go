// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/clock"
	"github.com/forgecart/test-impact/internal/fail"
)

// fakeArtifact is one artifact of GitHub's list of a map's artifacts, with
// what the run that made it says of itself and the artifact's archive.
type fakeArtifact struct {
	id      int64
	created string
	expired bool
	// commit is the head_sha the list gives for the artifact's run.
	commit string
	// headRepository is the head_repository_id the list gives for the
	// artifact's run, whose repository_id is 1; 0 gives null.
	headRepository int64
	// run is the run's answer about itself; its id is the artifact's.
	run string
	zip []byte
}

// fakeArtifacts stands in for the REST calls of fetch on the repository
// o/r: the list of the artifacts test-impact-map-e2e in pages of the
// per_page asked (30 without one, at most 100, as GitHub's), each page but
// the last naming the next in its Link header the way GitHub does, on the
// path /repositories/1/actions/artifacts rather than the one asked, and
// naming the repository 1 as the repository of each artifact's run; the runs
// that made them; their archives. It answers only the test's token.
type fakeArtifacts struct {
	listed []fakeArtifact
	// lastNamesPrevious gives the last page the Link header GitHub sends
	// there, of the previous and the first page; without it the last page
	// has no Link header.
	lastNamesPrevious bool
	// next, when set, is the next page every page but the last names.
	next string

	mu    sync.Mutex
	asked []string
}

func (f *fakeArtifacts) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.asked = append(f.asked, r.URL.Path+"?"+r.URL.RawQuery)
	f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer token-of-the-test" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.URL.Path == "/repos/o/r/actions/artifacts" || r.URL.Path == "/repositories/1/actions/artifacts" {
		f.list(w, r)
		return
	}
	for _, a := range f.listed {
		id := strconv.FormatInt(a.id, 10)
		switch r.URL.Path {
		case "/repos/o/r/actions/runs/" + id:
			_, _ = io.WriteString(w, a.run)
			return
		case "/repos/o/r/actions/artifacts/" + id + "/zip":
			_, _ = w.Write(a.zip)
			return
		}
	}
	w.WriteHeader(http.StatusNotFound)
}

func (f *fakeArtifacts) list(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	if query.Get("name") != "test-impact-map-e2e" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	perPage, page := 30, 1
	if n, err := strconv.Atoi(query.Get("per_page")); err == nil {
		perPage = min(n, 100)
	}
	if n, err := strconv.Atoi(query.Get("page")); err == nil {
		page = n
	}
	pages := (len(f.listed) + perPage - 1) / perPage
	link := func(n int, rel string) string {
		return "<http://" + r.Host + "/repositories/1/actions/artifacts?per_page=" + strconv.Itoa(perPage) +
			"&name=test-impact-map-e2e&page=" + strconv.Itoa(n) + `>; rel="` + rel + `"`
	}
	switch {
	case page < pages && f.next != "":
		w.Header().Set("Link", "<"+f.next+`>; rel="next"`)
	case page < pages:
		w.Header().Set("Link", link(page+1, "next")+", "+link(pages, "last"))
	case f.lastNamesPrevious:
		w.Header().Set("Link", link(page-1, "prev")+", "+link(1, "first"))
	}
	entries := make([]string, 0, perPage)
	for _, a := range f.listed[min((page-1)*perPage, len(f.listed)):min(page*perPage, len(f.listed))] {
		headRepository := "null"
		if a.headRepository != 0 {
			headRepository = strconv.FormatInt(a.headRepository, 10)
		}
		entries = append(entries, fmt.Sprintf(`{"id": %d, "expired": %t, "created_at": %q, "workflow_run": {"id": %d, "repository_id": 1, "head_repository_id": %s, "head_branch": "main", "head_sha": %q}}`,
			a.id, a.expired, a.created, a.id, headRepository, a.commit))
	}
	_, _ = fmt.Fprintf(w, `{"total_count": %d, "artifacts": [%s]}`, len(f.listed), strings.Join(entries, ", "))
}

func (f *fakeArtifacts) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.asked...)
}

// publishedAt is the created_at of an artifact the given number of minutes
// before the newest.
func publishedAt(minutes int) string {
	return time.Date(2000, 1, 1, 12, 0, 0, 0, time.UTC).Add(-time.Duration(minutes) * time.Minute).Format(time.RFC3339)
}

// runFor is what a run of the recording's workflow on main of o/r says of
// itself, started by the event.
func runFor(event, commit string) string {
	return `{"path": ".github/workflows/record.yml", "event": "` + event + `", "head_branch": "main", "head_sha": "` + commit +
		`", "repository": {"full_name": "o/r"}, "head_repository": {"full_name": "o/r"}}`
}

// trustedArtifact is a map of e2e at commit published by a push to main.
func trustedArtifact(t *testing.T, id int64, created, commit string) fakeArtifact {
	t.Helper()
	var archive bytes.Buffer
	zipped := zip.NewWriter(&archive)
	file, err := zipped.Create("e2e.json.gz")
	if err != nil {
		t.Fatalf("zip: %v", err)
	}
	if _, err := file.Write(mapBytes(t, commit)); err != nil {
		t.Fatalf("zip: %v", err)
	}
	if err := zipped.Close(); err != nil {
		t.Fatalf("zip: %v", err)
	}
	return fakeArtifact{id: id, created: created, commit: commit, headRepository: 1, run: runFor("push", commit), zip: archive.Bytes()}
}

// pullRequestArtifact is one of the name made by a pull request's run on a
// branch named main: fetch asks for its run and passes it over.
func pullRequestArtifact(id int64, created string) fakeArtifact {
	commit := strings.Repeat("f", 40)
	return fakeArtifact{id: id, created: created, commit: commit, headRepository: 1, run: runFor("pull_request", commit)}
}

// forkArtifact is one of the name made by a pull request's run from a fork's
// branch named main: the list names the fork, 2, as its run's head
// repository, and the run says the same of itself.
func forkArtifact(id int64, created string) fakeArtifact {
	commit := strings.Repeat("f", 40)
	run := strings.Replace(runFor("pull_request", commit), `"head_repository": {"full_name": "o/r"}`, `"head_repository": {"full_name": "fork/r"}`, 1)
	return fakeArtifact{id: id, created: created, commit: commit, headRepository: 2, run: run}
}

// expiredArtifact is passed over without a request.
func expiredArtifact(id int64, created string) fakeArtifact {
	return fakeArtifact{id: id, created: created, expired: true, commit: strings.Repeat("e", 40), headRepository: 1}
}

// fetchFrom runs fetch against the API at api and returns the commit of the
// map it wrote, "" when it wrote none, and its error.
func fetchFrom(t *testing.T, api string) (string, error) {
	t.Helper()
	return fetchLogging(t, api, io.Discard)
}

// fetchLogging is fetchFrom with fetch's standard error written to stderr.
func fetchLogging(t *testing.T, api string, stderr io.Writer) (string, error) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "e2e.json.gz")
	getenv := func(name string) string {
		if name == tokenVariable {
			return "token-of-the-test"
		}
		return ""
	}
	err := run(context.Background(), withConfig([]string{"fetch", "-repo", "o/r", "-api", api, "-out", out}, fixtureConfigFile(t)), getenv, http.DefaultTransport, io.Discard, stderr)
	data, readErr := os.ReadFile(out)
	if errors.Is(readErr, fs.ErrNotExist) {
		return "", err
	}
	if readErr != nil {
		t.Fatalf("read the fetched map: %v", readErr)
	}
	m, mapErr := testimpact.ReadBytes(data)
	if mapErr != nil {
		t.Fatalf("read the fetched map: %v", mapErr)
	}
	return m.Commit, err
}

func serve(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

func TestFetchTakesATrustedMapBehindThirtyFiveRefusedOrExpiredOnes(t *testing.T) {
	t.Parallel()
	var listed []fakeArtifact
	for i := range 35 {
		if i%2 == 0 {
			listed = append(listed, pullRequestArtifact(int64(i+1), publishedAt(i)))
		} else {
			listed = append(listed, expiredArtifact(int64(i+1), publishedAt(i)))
		}
	}
	listed = append(listed,
		trustedArtifact(t, 36, publishedAt(35), commitOfTheMap),
		trustedArtifact(t, 37, publishedAt(36), strings.Repeat("a", 40)))
	server := serve(t, &fakeArtifacts{listed: listed})

	commit, err := fetchFrom(t, server.URL)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if commit != commitOfTheMap {
		t.Errorf("fetched the map of %q, want %q", commit, commitOfTheMap)
	}
}

func TestFetchFollowsTheLinkHeaderToTheLastPage(t *testing.T) {
	t.Parallel()
	var listed []fakeArtifact
	for i := range 205 {
		listed = append(listed, expiredArtifact(int64(i+1), publishedAt(i)))
	}
	listed = append(listed, trustedArtifact(t, 206, publishedAt(205), commitOfTheMap))
	fake := &fakeArtifacts{listed: listed}
	server := serve(t, fake)

	commit, err := fetchFrom(t, server.URL)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if commit != commitOfTheMap {
		t.Errorf("fetched the map of %q, want %q", commit, commitOfTheMap)
	}
	want := []string{
		"/repos/o/r/actions/artifacts?per_page=100&name=test-impact-map-e2e",
		"/repositories/1/actions/artifacts?per_page=100&name=test-impact-map-e2e&page=2",
		"/repositories/1/actions/artifacts?per_page=100&name=test-impact-map-e2e&page=3",
		"/repos/o/r/actions/runs/206?",
		"/repos/o/r/actions/artifacts/206/zip?",
	}
	if got := fake.requests(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("asked %q, want %q", got, want)
	}
}

func TestFetchReadsNoPageAfterTheLast(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name              string
		lastNamesPrevious bool
	}{
		{"the last page has no Link header", false},
		{"the last page's Link header names only the previous and the first page, as GitHub's does", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var listed []fakeArtifact
			for i := range 150 {
				listed = append(listed, expiredArtifact(int64(i+1), publishedAt(i)))
			}
			fake := &fakeArtifacts{listed: listed, lastNamesPrevious: c.lastNamesPrevious}
			server := serve(t, fake)

			commit, err := fetchFrom(t, server.URL)
			if !fail.Has(err, codeFetch) {
				t.Errorf("fetch: %v, want %s", err, codeFetch)
			}
			if commit != "" {
				t.Errorf("fetched the map of %q, want none", commit)
			}
			want := []string{
				"/repos/o/r/actions/artifacts?per_page=100&name=test-impact-map-e2e",
				"/repositories/1/actions/artifacts?per_page=100&name=test-impact-map-e2e&page=2",
			}
			if got := fake.requests(); strings.Join(got, " ") != strings.Join(want, " ") {
				t.Errorf("asked %q, want %q", got, want)
			}
		})
	}
}

func TestFetchLooksForNoMapPastTenPages(t *testing.T) {
	t.Parallel()
	var listed []fakeArtifact
	for i := range 1000 {
		listed = append(listed, expiredArtifact(int64(i+1), publishedAt(i)))
	}
	// The 1,001st artifact, on the eleventh page, is a trusted map.
	listed = append(listed, trustedArtifact(t, 1001, publishedAt(1000), commitOfTheMap))
	fake := &fakeArtifacts{listed: listed}
	server := serve(t, fake)

	commit, err := fetchFrom(t, server.URL)
	if !fail.Has(err, codeFetch) {
		t.Errorf("fetch: %v, want %s", err, codeFetch)
	}
	if commit != "" {
		t.Errorf("fetched the map of %q, want none", commit)
	}
	got := fake.requests()
	if len(got) != 10 {
		t.Fatalf("asked %d times (%q), want 10: the ten pages and nothing more", len(got), got)
	}
	if want := "/repositories/1/actions/artifacts?per_page=100&name=test-impact-map-e2e&page=10"; got[9] != want {
		t.Errorf("the last question was %q, want %q", got[9], want)
	}
}

func TestFetchTakesTheNewestTrustedMapOfThePagesItRead(t *testing.T) {
	t.Parallel()
	var listed []fakeArtifact
	// The first page: the five newest are a pull request's, the rest expired.
	for i := range 100 {
		if i < 5 {
			listed = append(listed, pullRequestArtifact(int64(i+1), publishedAt(i)))
		} else {
			listed = append(listed, expiredArtifact(int64(i+1), publishedAt(i)))
		}
	}
	// The second page lists an older trusted map before a newer one.
	listed = append(listed,
		trustedArtifact(t, 101, publishedAt(120), strings.Repeat("a", 40)),
		trustedArtifact(t, 102, publishedAt(110), commitOfTheMap))
	for i := 102; i < 200; i++ {
		listed = append(listed, expiredArtifact(int64(i+1), publishedAt(i+100)))
	}
	// The third page holds an older trusted map still.
	listed = append(listed, trustedArtifact(t, 201, publishedAt(300), strings.Repeat("b", 40)))
	fake := &fakeArtifacts{listed: listed}
	server := serve(t, fake)

	commit, err := fetchFrom(t, server.URL)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if commit != commitOfTheMap {
		t.Errorf("fetched the map of %q, want %q", commit, commitOfTheMap)
	}
	want := []string{
		"/repos/o/r/actions/artifacts?per_page=100&name=test-impact-map-e2e",
		"/repos/o/r/actions/runs/1?",
		"/repos/o/r/actions/runs/2?",
		"/repos/o/r/actions/runs/3?",
		"/repos/o/r/actions/runs/4?",
		"/repos/o/r/actions/runs/5?",
		"/repositories/1/actions/artifacts?per_page=100&name=test-impact-map-e2e&page=2",
		"/repos/o/r/actions/runs/102?",
		"/repos/o/r/actions/artifacts/102/zip?",
	}
	if got := fake.requests(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("asked %q, want %q", got, want)
	}
}

func TestFetchJudgesEveryArtifactNewestFirstAndWritesNoMapWhenAllAreRefused(t *testing.T) {
	t.Parallel()
	// Listed oldest first: the order of the list decides nothing.
	fake := &fakeArtifacts{listed: []fakeArtifact{
		pullRequestArtifact(1, publishedAt(2)),
		pullRequestArtifact(2, publishedAt(1)),
		pullRequestArtifact(3, publishedAt(0)),
	}}
	server := serve(t, fake)
	out := filepath.Join(t.TempDir(), "e2e.json.gz")
	getenv := func(name string) string {
		if name == tokenVariable {
			return "token-of-the-test"
		}
		return ""
	}
	var stdout, stderr bytes.Buffer

	err := run(context.Background(), withConfig([]string{"fetch", "-repo", "o/r", "-api", server.URL, "-out", out}, fixtureConfigFile(t)), getenv, http.DefaultTransport, &stdout, &stderr)
	if !fail.Has(err, codeFetch) {
		t.Errorf("fetch: %v, want %s", err, codeFetch)
	}
	if _, err := os.Stat(out); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the map: %v, want none written", err)
	}
	want := []string{
		"/repos/o/r/actions/artifacts?per_page=100&name=test-impact-map-e2e",
		"/repos/o/r/actions/runs/3?",
		"/repos/o/r/actions/runs/2?",
		"/repos/o/r/actions/runs/1?",
	}
	if got := fake.requests(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("asked %q, want %q", got, want)
	}
	// The gate keeps standard output as the line that names the map, or
	// nothing; each artifact passed over is a line of standard error.
	if stdout.Len() != 0 {
		t.Errorf("standard output %q, want nothing", stdout.String())
	}
	if got := strings.Count(stderr.String(), "\n"); got != 3 {
		t.Errorf("standard error holds %d lines (%q), want 3", got, stderr.String())
	}
}

func TestFetchSendsTheTokenToNoHostButTheAPIs(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var elsewhere []string
	other := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		elsewhere = append(elsewhere, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	var listed []fakeArtifact
	for i := range 150 {
		listed = append(listed, expiredArtifact(int64(i+1), publishedAt(i)))
	}
	server := serve(t, &fakeArtifacts{listed: listed, next: other.URL + "/repositories/1/actions/artifacts?page=2"})

	commit, err := fetchFrom(t, server.URL)
	if !fail.Has(err, codeFetch) {
		t.Errorf("fetch: %v, want %s", err, codeFetch)
	}
	if commit != "" {
		t.Errorf("fetched the map of %q, want none", commit)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(elsewhere) != 0 {
		t.Errorf("the other host was asked for %q, want nothing", elsewhere)
	}
}

func TestFetchPassesOverAForksArtifactsWithoutAskingForTheirRuns(t *testing.T) {
	t.Parallel()
	// More of them than the runs fetch asks about: none is asked about.
	var listed []fakeArtifact
	for i := range 21 {
		listed = append(listed, forkArtifact(int64(i+1), publishedAt(i)))
	}
	listed = append(listed, trustedArtifact(t, 22, publishedAt(21), commitOfTheMap))
	fake := &fakeArtifacts{listed: listed}
	server := serve(t, fake)
	var stderr bytes.Buffer

	commit, err := fetchLogging(t, server.URL, &stderr)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if commit != commitOfTheMap {
		t.Errorf("fetched the map of %q, want %q", commit, commitOfTheMap)
	}
	want := []string{
		"/repos/o/r/actions/artifacts?per_page=100&name=test-impact-map-e2e",
		"/repos/o/r/actions/runs/22?",
		"/repos/o/r/actions/artifacts/22/zip?",
	}
	if got := fake.requests(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("asked %q, want %q", got, want)
	}
	// Each is passed over with the line its run's answer would give.
	lines := strings.Split(strings.TrimSuffix(stderr.String(), "\n"), "\n")
	if len(lines) != 21 {
		t.Fatalf("standard error holds %d lines (%q), want 21", len(lines), stderr.String())
	}
	if want := "testimpact: passed over an artifact: testimpact.fetch: the newest artifact test-impact-map-e2e was made by a run of another repository"; lines[0] != want {
		t.Errorf("the first line is %q, want %q", lines[0], want)
	}
	if want := "testimpact: passed over an artifact: testimpact.fetch: the artifact test-impact-map-e2e published 2000-01-01T11:59:00Z was made by a run of another repository"; lines[1] != want {
		t.Errorf("the second line is %q, want %q", lines[1], want)
	}
}

func TestFetchLeavesAnArtifactWhoseListNamesNoHeadRepositoryToItsRun(t *testing.T) {
	t.Parallel()
	trusted := trustedArtifact(t, 1, publishedAt(0), commitOfTheMap)
	trusted.headRepository = 0
	fake := &fakeArtifacts{listed: []fakeArtifact{trusted}}
	server := serve(t, fake)

	commit, err := fetchFrom(t, server.URL)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if commit != commitOfTheMap {
		t.Errorf("fetched the map of %q, want %q", commit, commitOfTheMap)
	}
	want := []string{
		"/repos/o/r/actions/artifacts?per_page=100&name=test-impact-map-e2e",
		"/repos/o/r/actions/runs/1?",
		"/repos/o/r/actions/artifacts/1/zip?",
	}
	if got := fake.requests(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("asked %q, want %q", got, want)
	}
}

func TestFetchAsksAboutNoMoreThanTwentyRunsAndWritesNoMap(t *testing.T) {
	t.Parallel()
	var listed []fakeArtifact
	for i := range 22 {
		listed = append(listed, pullRequestArtifact(int64(i+1), publishedAt(i)))
	}
	// Behind them a trusted map, whose run would be the 23rd asked about.
	listed = append(listed, trustedArtifact(t, 23, publishedAt(22), commitOfTheMap))
	fake := &fakeArtifacts{listed: listed}
	server := serve(t, fake)

	commit, err := fetchFrom(t, server.URL)
	if !fail.Has(err, codeFetch) {
		t.Errorf("fetch: %v, want %s", err, codeFetch)
	}
	if commit != "" {
		t.Errorf("fetched the map of %q, want none", commit)
	}
	want := []string{
		"/repos/o/r/actions/artifacts?per_page=100&name=test-impact-map-e2e",
		"/repos/o/r/actions/runs/1?",
		"/repos/o/r/actions/runs/2?",
		"/repos/o/r/actions/runs/3?",
		"/repos/o/r/actions/runs/4?",
		"/repos/o/r/actions/runs/5?",
		"/repos/o/r/actions/runs/6?",
		"/repos/o/r/actions/runs/7?",
		"/repos/o/r/actions/runs/8?",
		"/repos/o/r/actions/runs/9?",
		"/repos/o/r/actions/runs/10?",
		"/repos/o/r/actions/runs/11?",
		"/repos/o/r/actions/runs/12?",
		"/repos/o/r/actions/runs/13?",
		"/repos/o/r/actions/runs/14?",
		"/repos/o/r/actions/runs/15?",
		"/repos/o/r/actions/runs/16?",
		"/repos/o/r/actions/runs/17?",
		"/repos/o/r/actions/runs/18?",
		"/repos/o/r/actions/runs/19?",
		"/repos/o/r/actions/runs/20?",
	}
	if got := fake.requests(); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("asked %q, want %q", got, want)
	}
}

// troubledAPI answers the first failures requests it gets with status, or,
// where status is 0, with an answer whose body breaks off, and hands every
// other request to api.
type troubledAPI struct {
	api      http.Handler
	status   int
	failures int

	mu    sync.Mutex
	asked int
}

func (h *troubledAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	h.asked++
	trouble := h.asked <= h.failures
	h.mu.Unlock()
	switch {
	case !trouble:
		h.api.ServeHTTP(w, r)
	case h.status == 0:
		// Fewer bytes than the length promised: the server closes the
		// connection, and the client's read of the body fails.
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, `{"artifacts": [`)
	default:
		w.WriteHeader(h.status)
	}
}

func (h *troubledAPI) requests() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.asked
}

// fetchWaiting runs fetch against the API at api on a fake clock, which it
// moves past each wait fetch makes, and returns the commit of the map it
// wrote ("" for none), how long each of its waits was, in order, and its
// error. With cancelAt above 0 it ends fetch's context at that wait instead
// of moving the clock past it.
func fetchWaiting(t *testing.T, api string, cancelAt int) (string, []time.Duration, error) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "e2e.json.gz")
	getenv := func(name string) string {
		if name == tokenVariable {
			return "token-of-the-test"
		}
		return ""
	}
	fake := clock.NewFake(theDay)
	var waits []time.Duration
	fake.OnMove(func(m clock.Move) {
		for _, f := range m.Fires {
			waits = append(waits, f.When.Sub(f.Armed))
		}
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	running, ended := context.WithCancel(t.Context())
	defer ended()
	done := make(chan error, 1)
	go func() {
		err := command(ctx, withConfig([]string{"fetch", "-repo", "o/r", "-api", api, "-out", out}, fixtureConfigFile(t)),
			world{getenv: getenv, transport: http.DefaultTransport, clock: fake}, io.Discard, io.Discard)
		ended()
		done <- err
	}()
	for n := 1; fake.WaitForWaiters(running, 1) == nil; n++ {
		if n == cancelAt {
			cancel()
			break
		}
		fake.Advance(time.Hour)
	}
	err := <-done
	data, readErr := os.ReadFile(out)
	if errors.Is(readErr, fs.ErrNotExist) {
		return "", waits, err
	}
	if readErr != nil {
		t.Fatalf("read the fetched map: %v", readErr)
	}
	m, mapErr := testimpact.ReadBytes(data)
	if mapErr != nil {
		t.Fatalf("read the fetched map: %v", mapErr)
	}
	return m.Commit, waits, err
}

func TestFetchAsksAgainAfterAShortWaitWhenGitHubAnswersOfItsOwnTrouble(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		status int
	}{
		{"500", http.StatusInternalServerError},
		{"502", http.StatusBadGateway},
		{"a body that broke off", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			fake := &fakeArtifacts{listed: []fakeArtifact{trustedArtifact(t, 1, publishedAt(0), commitOfTheMap)}}
			api := &troubledAPI{api: fake, status: c.status, failures: 1}
			server := serve(t, api)

			commit, waits, err := fetchWaiting(t, server.URL, 0)
			if err != nil {
				t.Fatalf("fetch: %v", err)
			}
			if commit != commitOfTheMap {
				t.Errorf("fetched the map of %q, want %q", commit, commitOfTheMap)
			}
			if want := []time.Duration{fetchBackoff}; !slices.Equal(waits, want) {
				t.Errorf("waited %v, want %v", waits, want)
			}
			// The list asked twice, the run and the archive once each.
			if n := api.requests(); n != 4 {
				t.Errorf("sent %d requests, want 4", n)
			}
		})
	}
}

func TestFetchGivesUpAfterThreeTriesOfGitHubsOwnTroubleAndSaysSo(t *testing.T) {
	t.Parallel()
	fake := &fakeArtifacts{listed: []fakeArtifact{trustedArtifact(t, 1, publishedAt(0), commitOfTheMap)}}
	api := &troubledAPI{api: fake, status: http.StatusInternalServerError, failures: 1000}
	server := serve(t, api)

	commit, waits, err := fetchWaiting(t, server.URL, 0)
	if !fail.Has(err, codeFetch) {
		t.Fatalf("fetch: %v, want %s", err, codeFetch)
	}
	for _, part := range []string{"asked GitHub 3 times", "GitHub answered 500"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("fetch: %v, want it to say %q", err, part)
		}
	}
	if commit != "" {
		t.Errorf("fetched the map of %q, want none", commit)
	}
	if want := []time.Duration{fetchBackoff, 2 * fetchBackoff}; !slices.Equal(waits, want) {
		t.Errorf("waited %v, want %v", waits, want)
	}
	if n := api.requests(); n != 3 {
		t.Errorf("sent %d requests, want 3", n)
	}
}

func TestFetchDoesNotAskAgainWhenGitHubRefusesTheQuestion(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusNotFound, http.StatusUnauthorized, http.StatusUnprocessableEntity} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			t.Parallel()
			fake := &fakeArtifacts{listed: []fakeArtifact{trustedArtifact(t, 1, publishedAt(0), commitOfTheMap)}}
			api := &troubledAPI{api: fake, status: status, failures: 1}
			server := serve(t, api)

			commit, waits, err := fetchWaiting(t, server.URL, 0)
			if !fail.Has(err, codeFetch) {
				t.Fatalf("fetch: %v, want %s", err, codeFetch)
			}
			if want := "GitHub answered " + strconv.Itoa(status); !strings.HasSuffix(err.Error(), want) || strings.Contains(err.Error(), "times") {
				t.Errorf("fetch: %v, want it to end in %q, of one try", err, want)
			}
			if commit != "" {
				t.Errorf("fetched the map of %q, want none", commit)
			}
			if len(waits) != 0 {
				t.Errorf("waited %v, want no wait", waits)
			}
			if n := api.requests(); n != 1 {
				t.Errorf("sent %d requests, want 1", n)
			}
		})
	}
}

func TestFetchStopsWaitingToAskAgainWhenItsContextEnds(t *testing.T) {
	t.Parallel()
	fake := &fakeArtifacts{listed: []fakeArtifact{trustedArtifact(t, 1, publishedAt(0), commitOfTheMap)}}
	api := &troubledAPI{api: fake, status: http.StatusInternalServerError, failures: 1000}
	server := serve(t, api)

	commit, waits, err := fetchWaiting(t, server.URL, 1)
	if !errors.Is(err, context.Canceled) || !fail.Has(err, codeFetch) {
		t.Fatalf("fetch: %v, want %s of %v", err, codeFetch, context.Canceled)
	}
	if !strings.Contains(err.Error(), "GitHub answered 500") {
		t.Errorf("fetch: %v, want it to say what GitHub answered", err)
	}
	if commit != "" {
		t.Errorf("fetched the map of %q, want none", commit)
	}
	if len(waits) != 0 {
		t.Errorf("waits ran out: %v, want none", waits)
	}
	if n := api.requests(); n != 1 {
		t.Errorf("sent %d requests, want 1", n)
	}
}
