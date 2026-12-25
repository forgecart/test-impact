// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"math/rand/v2"
	"path"
	"slices"
	"strings"
	"testing"
)

// opensEach is codeUnit.opens with every text held against every file, one after the
// other: the answer that opens has to give, whichever files it leaves out.
func opensEach(u *codeUnit, from string, o *openable) string {
	for _, f := range o.files {
		if !(f.db && u.setup) && slices.ContainsFunc(u.text.paths, func(p openPath) bool { return f.takenBy(from, from == u.dir, p) }) {
			return "may open " + f.path + ", which " + o.why[f]
		}
	}
	return ""
}

// The files that a text may be of are looked up, for a plan asks for every package with
// tests. What a unit opens stays what it is where each of its texts is held against each
// file: for a text of any form, for every kind of file, wherever the code runs, whether
// the unit lies there or elsewhere, and for the code that sets every database up too.
func TestAUnitOpensWhatItsTextsHeldAgainstEachFileSay(t *testing.T) {
	t.Parallel()
	files := []*usingFile{
		{path: "db/migrations/team/1_order.sql", db: true},
		{path: "db/seeds/rows.sql", db: true},
		{path: "libs/order/db/migrations/2.sql", owner: "libs/order"},
		{path: "libs/order/queries/order.sql", owner: "libs/order", typed: true},
		{path: "libs/order/seeds/rows.yaml", owner: "libs/order"},
		{path: "libs/order/testdata/rows.sql", owner: "libs/order"},
		{path: "libs/order/testdata/seeds/2.sql", owner: "libs/order"},
		{path: "libs/total/queries/total.sql", owner: "libs/total", typed: true},
		{path: "ops/seeds.d/3.sql"},
		{path: "ops/seeds/rows.sql"},
		{path: "root.sql"},
	}
	parts := []string{
		"", ".", "..", "*", "db", "libs", "migrations", "order", "ops", "queries", "seeds", "seeds.d", "team", "testdata", "total",
		"%s.sql", "*.sql", ".sql", "1_order.sql", "2.sql", "order.sql", "r?ws.sql", "read seeds", "root", "rows", "rows.sql", "rows.yaml",
	}
	dirs := []string{".", "db", "e2e/a", "libs/order", "libs/order/store", "libs/total", "ops"}
	// A plan asks each of these tables of files for every directory and unit.
	var tables []openable
	for _, counts := range []func(f *usingFile) bool{
		func(*usingFile) bool { return true },
		func(f *usingFile) bool { return f.db },
		func(f *usingFile) bool { return f.typed },
		func(f *usingFile) bool { return !f.db && !f.typed },
		func(f *usingFile) bool { return strings.HasSuffix(f.path, "2.sql") || f.owner == "" && !f.db },
	} {
		tables = append(tables, newOpenable(files, func(f *usingFile) string {
			if counts(f) {
				return "names " + path.Base(f.path)
			}
			return ""
		}))
	}
	r := rand.New(rand.NewPCG(1, 2))
	some := func(from []string) string { return from[r.IntN(len(from))] }
	text := func() openPath {
		elems := make([]string, 1+r.IntN(5))
		for i := range elems {
			elems[i] = some(parts)
		}
		p := newOpenPath(strings.Join(elems, "/"))
		p.base = r.IntN(4) == 0
		return p
	}
	opened, none := map[string]int{}, 0
	for range 200_000 {
		u := &codeUnit{dir: some(dirs), setup: r.IntN(4) == 0}
		for range r.IntN(4) {
			u.text.paths = append(u.text.paths, text())
		}
		from, o := some(dirs), &tables[r.IntN(len(tables))]
		if r.IntN(2) == 0 {
			from = u.dir
		}
		got, want := u.opens(from, o), opensEach(u, from, o)
		if got != want {
			var texts []string
			for _, p := range u.text.paths {
				texts = append(texts, p.text)
			}
			t.Fatalf("code of %s (setup %v) with the texts %q, run in %s: opens = %q, want %q", u.dir, u.setup, texts, from, got, want)
		}
		if got == "" {
			none++
			continue
		}
		opened[strings.TrimSuffix(strings.Fields(got)[2], ",")]++
	}
	for _, f := range files {
		if opened[f.path] < 100 {
			t.Errorf("%d of the made-up units open %s, want 100 or more: else nothing is held against it", opened[f.path], f.path)
		}
	}
	if none < 1000 {
		t.Errorf("%d of the made-up units open no file, want 1000 or more", none)
	}
}
