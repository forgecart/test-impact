// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The plan finds the configs of sqlc among the files git lists of the tree
// under test, the working tree's or the commit's, and follows a changed
// query file beside one into the package it generates, which the tree
// does not hold.
func TestPlanFindsTheConfigsOfSqlcInTheTree(t *testing.T) {
	t.Parallel()
	const (
		config  = "version: \"2\"\nsql:\n  - engine: postgresql\n    queries: items.sql\n    gen: {go: {package: itemsdb, out: gen/itemsdb}}\n"
		before  = "-- name: GetItem :one\nSELECT 1;\n\n-- name: CountItems :one\nSELECT 2;\n"
		after   = "-- name: GetItem :one\nSELECT 11;\n\n-- name: CountItems :one\nSELECT 2;\n"
		tracked = "libs/s/store/sqlc.yaml\x00libs/s/store/items.sql\x00e2e/a/a_test.go\x00"
	)
	c := newClone(t)
	c.config = filepath.Join(t.TempDir(), "sqlc.testimpact.yaml")
	if err := os.WriteFile(c.config, []byte(fixtureConfigText+"generated:\n  sqlc: {configFiles: [\"**/sqlc.yaml\"]}\n"), 0o600); err != nil {
		t.Fatalf("write the config: %v", err)
	}
	c.commits = []string{firstCommit, "trunk", secondCommit}
	c.ancestors = []string{firstCommit + " trunk"}
	c.history = []string{firstCommit, secondCommit}
	c.blobs[firstCommit+":libs/s/store/sqlc.yaml"] = config
	c.blobs[firstCommit+":libs/s/store/items.sql"] = before
	c.blobs[firstCommit+":e2e/a/a_test.go"] = testsOfA
	c.write("libs/s/store/sqlc.yaml", config)
	c.write("libs/s/store/items.sql", after)
	c.write("e2e/a/a_test.go", testsOfA)
	c.changed, c.tracked = "M\x00libs/s/store/items.sql\x00", tracked
	m := testimpact.Build(firstCommit, "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestF", Passed: true}, Funcs: []string{"libs/s/store/gen/itemsdb/items.sql.go#Queries.GetItem"}},
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestG", Passed: true}, Funcs: []string{"libs/s/store/gen/itemsdb/items.sql.go#Queries.CountItems"}},
	}, nil)
	file := c.writeMap("e2e.json.gz", m)

	p, _ := c.plan("-module", "e2e", "-map", file, "-trunk", "trunk")
	if p.Mode != testimpact.ModePicked || !slices.Equal(names(p.Picks), []string{"TestF"}) {
		t.Errorf("working tree: plan = %s %q (%q), want TestF alone picked: GetItem changed", p.Mode, names(p.Picks), p.Full)
	}
	if !slices.Contains(c.calls, "git ls-files -z") || !slices.Contains(c.calls, "git ls-files --others --exclude-standard -z") {
		t.Errorf("working tree: git was asked %q, want its tracked and untracked files listed", c.calls)
	}

	c.calls = nil
	c.blobs[secondCommit+":libs/s/store/sqlc.yaml"] = config
	c.blobs[secondCommit+":libs/s/store/items.sql"] = after
	c.blobs[secondCommit+":e2e/a/a_test.go"] = testsOfA
	out := filepath.Join(t.TempDir(), "plan.json")
	if err := c.do(io.Discard, "plan", "-root", c.root, "-module", "e2e", "-map", file, "-head", secondCommit, "-out", out); err != nil {
		t.Fatalf("plan -head: %v", err)
	}
	headPlan, _, err := readPlan(out)
	if err != nil {
		t.Fatalf("read the plan: %v", err)
	}
	if headPlan.Mode != testimpact.ModePicked || !slices.Equal(names(headPlan.Picks), []string{"TestF"}) {
		t.Errorf("-head: plan = %s %q (%q), want TestF alone picked", headPlan.Mode, names(headPlan.Picks), headPlan.Full)
	}
	if want := "git ls-tree -r --name-only -z " + secondCommit; !slices.Contains(c.calls, want) {
		t.Errorf("-head: git was asked %q, want %q among it", c.calls, want)
	}
	// A commit is listed once, whichever directories the plan asks for.
	lists := slices.DeleteFunc(slices.Clone(c.calls), func(call string) bool { return !strings.HasPrefix(call, "git ls-tree ") })
	if len(lists) != 1 {
		t.Errorf("-head: git listed the commit's files %d times (%q), want once", len(lists), lists)
	}
}
