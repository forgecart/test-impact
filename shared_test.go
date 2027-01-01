// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The first test process on a database server builds the template every
// later one copies: only its recording holds the code that migrates. A
// change to that code reaches every test that stands on the template.
func TestWhatOneProcessBuildsForAllReachesAll(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	const (
		dbtest  = "libs/pkg/dbtest/dbtest.go"
		pool    = "libs/pkg/dbtest/pool.go"
		migrate = "libs/pkg/db/migrate.go"
		expand  = "libs/pkg/db/migrate_expand.go"
		other   = "libs/host/store/store.go"
		reader  = "db/read.go"
	)
	rec := func(name string, funcs ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: "e2e/a", Name: name, Passed: true}, Funcs: funcs}
	}
	m := testimpact.Build("c0", "e2e", []string{expand + "#Expand", pool + "#sweep"}, []testimpact.Recorded{
		rec("TestBuilder", dbtest+"#server.makeTemplate", migrate+"#Migrate", "db/embed.go#Open", reader+"#ReadAll", other+"#InTenant"),
		rec("TestSecond", dbtest+"#server.makeTemplate", other+"#InTenant"),
		rec("TestThird", dbtest+"#server.makeTemplate"),
		rec("TestNoDatabase", "libs/z/z.go#Z"),
	}, nil)
	tests := map[string][]string{"e2e/a": {"TestBuilder", "TestNoDatabase", "TestSecond", "TestThird"}}
	body := func(fn, value string) string { return "package p\n\nfunc " + fn + "() int { return " + value + " }\n" }
	all := []string{"TestBuilder", "TestSecond", "TestThird"}
	cases := []struct {
		name, file, fn string
		want           []string
	}{
		{"the migrator, which the builder alone executed", migrate, "Migrate", all},
		{"a file of the database package no test executed", expand, "Expand", all},
		{"the pool of the test databases", pool, "sweep", all},
		// The migrator reads them through an fs.FS value: no name leads
		// the guard's walk from the builders to this file.
		{"the migrations' files as the builder hands them to the migrator", "db/embed.go", "Open", all},
		{"what the builder executed on its way, outside the listed paths", reader, "ReadAll", []string{"TestBuilder"}},
		{"what tests execute for themselves", other, "InTenant", []string{"TestBuilder", "TestSecond"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			plan := selectPlan(t, testimpact.Input{Config: cfg,
				Map: m, Tests: tests, Changes: []testimpact.Change{{Path: c.file, Status: 'M'}},
				Source: source{old: map[string]string{c.file: body(c.fn, "1")}, updated: map[string]string{c.file: body(c.fn, "2")}},
			})
			var got []string
			for _, pick := range plan.Picks {
				got = append(got, pick.Name)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
		})
	}
}

// What a test executes differs from run to run. A function seen in one
// recording of a test and not in another is marked, and a change to it
// reaches every test that executed its package: the flicker seen in one
// test stands for the others.
func TestAFunctionATestExecutesOnlySometimesIsMarked(t *testing.T) {
	t.Parallel()
	rec := func(name string, funcs ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: "e2e/a", Name: name, Passed: true}, Funcs: funcs}
	}
	// Late was in the binaries of the recording before, and TestF did not
	// execute it then.
	before := testimpact.Build("c0", "e2e", []string{"libs/p/p.go#Late"}, []testimpact.Recorded{
		rec("TestF", "libs/p/p.go#Always", "libs/p/p.go#Pass", "libs/p/old.go#Moved"),
		rec("TestG", "libs/p/q.go#Other"),
		rec("TestH", "libs/z/z.go#Z"),
	}, nil)
	fresh := testimpact.Build("c1", "e2e", nil, []testimpact.Recorded{rec("TestF", "libs/p/p.go#Always", "libs/p/p.go#Late")}, nil)
	head := map[string][]string{"e2e/a": {"TestF", "TestG", "TestH"}}
	// The landing moved Moved out of old.go.
	gone := func(key string) bool { return key == "libs/p/old.go#Moved" }
	m, err := testimpact.Carry(fixtureConfig(t), before, fresh, false, head, gone, nil)
	if err != nil {
		t.Fatalf("carry: %v", err)
	}
	var marked []string
	for _, at := range m.Sometimes {
		marked = append(marked, m.Funcs[at])
	}
	if want := []string{"libs/p/p.go#Late", "libs/p/p.go#Pass"}; !slices.Equal(marked, want) {
		t.Errorf("marked %q, want %q: seen in one recording of TestF and not in the other", marked, want)
	}
	pick := func(m *testimpact.Map, file, fn string) []string {
		body := func(value string) string { return "package p\n\nfunc " + fn + "() int { return " + value + " }\n" }
		plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t),
			Map: m, Tests: head, Changes: []testimpact.Change{{Path: file, Status: 'M'}},
			Source: source{old: map[string]string{file: body("1")}, updated: map[string]string{file: body("2")}},
		})
		var got []string
		for _, p := range plan.Picks {
			got = append(got, p.Name)
		}
		return got
	}
	if got, want := pick(m, "libs/p/p.go", "Pass"), []string{"TestF", "TestG"}; !slices.Equal(got, want) {
		t.Errorf("a change to a marked function picked %q, want %q: every test that executed its package", got, want)
	}
	if got, want := pick(m, "libs/p/p.go", "Always"), []string{"TestF"}; !slices.Equal(got, want) {
		t.Errorf("a change to a function without a mark picked %q, want %q", got, want)
	}
	// The marks are kept by a carry that records other tests.
	later := testimpact.Build("c2", "e2e", nil, []testimpact.Recorded{rec("TestH", "libs/z/z.go#Z")}, nil)
	carried := func(m *testimpact.Map) *testimpact.Map {
		m2, err := testimpact.Carry(fixtureConfig(t), m, later, false, head, func(string) bool { return false }, nil)
		if err != nil {
			t.Fatalf("carry: %v", err)
		}
		return m2
	}
	if got, want := pick(carried(m), "libs/p/p.go", "Pass"), []string{"TestF", "TestG"}; !slices.Equal(got, want) {
		t.Errorf("after another carry a change to the marked function picked %q, want %q", got, want)
	}
	// A function the tree no longer has under its old name cannot be matched to
	// its new one. The recording says what the test executes now where it ran it
	// to its end; where the test failed, the test stays picked for the package
	// the function was in, and for the one a function of its name is in now.
	for _, passed := range []bool{true, false} {
		var want []string
		if !passed {
			fresh.Tests[0].Passed, want = false, []string{"TestF"}
		}
		maps := map[string]*testimpact.Map{}
		for name, known := range map[string][]string{"went": nil, "moved": {"libs/q/moved.go#Moved"}} {
			m, err := testimpact.Carry(fixtureConfig(t), before, fresh, false, head, gone, known)
			if err != nil {
				t.Fatalf("carry: %v", err)
			}
			maps[name] = m
		}
		if got := pick(maps["went"], "libs/p/new.go", "Moved"); !slices.Equal(got, want) {
			t.Errorf("TestF passed: %t: a change in the package a lost function was in picked %q, want %q", passed, got, want)
		}
		if got := pick(maps["moved"], "libs/q/other.go", "Else"); !slices.Equal(got, want) {
			t.Errorf("TestF passed: %t: a change in the package the lost function moved to picked %q, want %q", passed, got, want)
		}
		if got := pick(carried(maps["went"]), "libs/p/new.go", "Moved"); !slices.Equal(got, want) {
			t.Errorf("TestF passed: %t: after another carry a change in the lost function's package picked %q, want %q", passed, got, want)
		}
	}
}

// The tree of the builders' tests: the template's builder makeTemplate
// calls prepare, which calls quote of another file, and the migrator of
// another package, which calls apply; guardText and Unused are reached by
// no builder of the template, and stamp only as a value a test file takes.
// makeShared, the builder of another share, calls guardText.
const (
	builderFile = "libs/pkg/dbtest/dbtest.go"
	guardsFile  = "libs/pkg/dbtest/guards.go"
	migrateFile = "libs/pkg/db/migrate.go"
	builderSrc  = `package dbtest

import "example.com/repo/libs/pkg/db"

type server struct{ name string }

func (s *server) makeTemplate() error {
	return db.Migrate(s.name, prepare(s.name))
}

func prepare(name string) string { return quote(name) }

func (s *server) makeShared() string { return guardText(s.name) }
`
	guardsSrc = `package dbtest

var limit = 3

func quote(name string) string { return "'" + name + "'" }

func guardText(name string) string { return "guard " + name }

func stamp(name string) string { return "stamp " + name }
`
	migrateSrc = `package db

func Migrate(name, stmt string) error { return apply(stmt) }

func apply(stmt string) error { return nil }

func Unused() string { return "" }
`
	exportSrc = `package dbtest

var Stamp = stamp
`
)

// A change to the bodies of functions alone under the paths of a share
// with builders reaches every test that stands on what was built only
// where a builder reaches a changed function by name, directly or through
// others; otherwise its tests are judged by what each executed. Anything
// else, and a share without builders, reaches them all as before.
func TestAChangeNoBuilderReachesIsJudgedByTheTestsThatExecutedIt(t *testing.T) {
	t.Parallel()
	const entry = builderFile + "#server.makeTemplate"
	rec := func(name string, funcs ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: "e2e/a", Name: name, Passed: true}, Funcs: funcs}
	}
	m := testimpact.Build("c0", "e2e", []string{migrateFile + "#Unused", guardsFile + "#stamp"}, []testimpact.Recorded{
		rec("TestBuilder", entry, builderFile+"#prepare", guardsFile+"#quote", migrateFile+"#Migrate", migrateFile+"#apply"),
		rec("TestSecond", entry),
		rec("TestGuard", entry, guardsFile+"#guardText"),
		rec("TestNoDatabase", "libs/z/z.go#Z"),
	}, nil)
	tests := map[string][]string{"e2e/a": {"TestBuilder", "TestGuard", "TestNoDatabase", "TestSecond"}}
	tree := map[string]string{builderFile: builderSrc, guardsFile: guardsSrc, migrateFile: migrateSrc, "libs/pkg/dbtest/export_test.go": exportSrc}
	share := testimpact.Share{
		Paths: []string{"libs/pkg/dbtest/", "libs/pkg/db/"}, Package: "libs/pkg/dbtest", Entry: entry,
		Builders: []string{entry}, Why: "the template every test process copies",
	}
	all := []string{"TestBuilder", "TestGuard", "TestSecond"}
	cases := []struct {
		name, file, from, to string
		builders             []string
		want                 []string
		noted, held          bool
	}{
		{"a function no builder reaches", guardsFile, `"guard "`, `"guard: "`, share.Builders, []string{"TestGuard"}, true, false},
		{"a function of another package no builder reaches, which no test executed", migrateFile, `return ""`, `return "x"`, share.Builders, nil, true, false},
		{"the builder itself", builderFile, "s.name, prepare", "s.name+\"\", prepare", share.Builders, all, false, false},
		{"a function the builder calls", builderFile, "return quote(name)", "return quote(name + \"\")", share.Builders, all, false, false},
		{"a function of another file the builder reaches through another", guardsFile, `"'" + name`, `"\"" + name`, share.Builders, all, false, false},
		{"a function of another package the builder reaches through another", migrateFile, "return nil", "return error(nil)", share.Builders, all, false, false},
		{"a function a test file of its package takes as a value", guardsFile, `"stamp "`, `"stamp: "`, share.Builders, all, false, false},
		{"a package-level variable", guardsFile, "limit = 3", "limit = 4", share.Builders, all, false, false},
		{"a function no builder reaches, of a share without builders", guardsFile, `"guard "`, `"guard: "`, nil, all, false, false},
		{"a function no builder reaches, of a share whose builder neither tree declares", guardsFile, `"guard "`, `"guard: "`, []string{builderFile + "#server.gone"}, all, false, false},
		// The holders' records judge a held fixture (held.go); this map
		// holds none.
		{"a function no builder reaches, of a held share", guardsFile, `"guard "`, `"guard: "`, share.Builders, all, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cfg := fixtureConfig(t)
			sh := share
			sh.Builders, sh.Held = c.builders, c.held
			cfg.Shared = []testimpact.Share{sh}
			updated := map[string]string{}
			for file, src := range tree {
				updated[file] = src
			}
			if !strings.Contains(tree[c.file], c.from) {
				t.Fatalf("%s holds no %q", c.file, c.from)
			}
			updated[c.file] = strings.Replace(tree[c.file], c.from, c.to, 1)
			plan := selectPlan(t, testimpact.Input{Config: cfg,
				Map: m, Tests: tests, Changes: []testimpact.Change{{Path: c.file, Status: 'M'}},
				Source: source{old: tree, updated: updated},
			})
			var got []string
			for _, pick := range plan.Picks {
				got = append(got, pick.Name)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
			noted := slices.ContainsFunc(plan.Notes, func(note string) bool {
				return strings.Contains(note, "its builders reach none of the functions that changed")
			})
			if noted != c.noted {
				t.Errorf("notes %q: a note that the builders reach no changed function is %t, want %t", plan.Notes, noted, c.noted)
			}
		})
	}
}

// What a builder meets as it builds is in no test's record. So a method that
// a type under the paths of a share gains reaches every test that stands on
// what was built, as any change beyond the bodies of functions does, though
// nothing asks for a method of its name, the builder names nothing of the type
// and the holder executed nothing that changed.
func TestAMethodThatATypeOfASharesCodeGainsReachesAllThatStandOnIt(t *testing.T) {
	t.Parallel()
	const (
		file = "libs/p/p.go"
		src  = "package p\n\ntype Step struct{ n int }\n\nfunc (s Step) Serve() int { return s.n }\n\nfunc Take() {}\n\nfunc build() {}\n"
	)
	rec := func(name string, funcs ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: "e2e/a", Name: name, Passed: true, Millis: int64(len(name))}, Funcs: funcs, Holder: name == ""}
	}
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		rec("", file+"#Take", file+"#build"), rec("TestOne", file+"#Take"), rec("TestOther", file+"#Take"), rec("TestNoDatabase", "libs/z/z.go#Z"),
	}, map[string]testimpact.Package{"e2e/a": {Imports: []string{"libs/p", "libs/z"}}, "libs/p": {}, "libs/z": {}})
	m.Methods = &testimpact.Methods{Version: testimpact.MethodsVersion}
	for name, share := range map[string]testimpact.Share{"builders": {Builders: []string{file + "#build"}}, "a holder": {Held: true}} {
		share.Paths, share.Package, share.Entry, share.Why = []string{"libs/p/"}, "libs/p", file+"#Take", "the database every test copies"
		cfg := fixtureConfig(t)
		cfg.Shared = []testimpact.Share{share}
		plan := selectPlan(t, testimpact.Input{Config: cfg,
			Map: m, Tests: map[string][]string{"e2e/a": {"TestNoDatabase", "TestOne", "TestOther"}}, Changes: []testimpact.Change{{Path: file, Status: 'M'}},
			Source: source{old: map[string]string{file: src}, updated: map[string]string{file: src + "\nfunc (s Step) Half() int { return s.n / 2 }\n"}},
		})
		var got []string
		for _, pick := range plan.Picks {
			got = append(got, pick.Name)
		}
		if want := []string{"TestOne", "TestOther"}; !slices.Equal(got, want) {
			t.Errorf("a share with %s: picked %q, want %q; notes %q", name, got, want, plan.Notes)
		}
	}
}

// A file under the paths of two shares is judged by each: a change only
// the second's builders reach picks the tests that stand on its state, and
// not those that stand on the first's.
func TestAFileOfTwoSharesIsJudgedByEach(t *testing.T) {
	t.Parallel()
	const (
		template = builderFile + "#server.makeTemplate"
		shared   = builderFile + "#server.makeShared"
	)
	rec := func(name string, funcs ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: "e2e/a", Name: name, Passed: true}, Funcs: funcs}
	}
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		rec("TestTemplate", template),
		rec("TestShared", shared),
		rec("TestGuard", template, guardsFile+"#guardText"),
	}, nil)
	tests := map[string][]string{"e2e/a": {"TestGuard", "TestShared", "TestTemplate"}}
	tree := map[string]string{builderFile: builderSrc, guardsFile: guardsSrc, migrateFile: migrateSrc}
	updated := map[string]string{builderFile: builderSrc, guardsFile: strings.Replace(guardsSrc, `"guard "`, `"guard: "`, 1), migrateFile: migrateSrc}
	cfg := fixtureConfig(t)
	cfg.Shared = []testimpact.Share{
		{Paths: []string{"libs/pkg/dbtest/"}, Package: "libs/pkg/dbtest", Entry: template, Builders: []string{template}, Why: "the template"},
		{Paths: []string{"libs/pkg/dbtest/"}, Package: "libs/pkg/dbtest", Entry: shared, Builders: []string{shared}, Why: "the shared database"},
	}
	plan := selectPlan(t, testimpact.Input{Config: cfg,
		Map: m, Tests: tests, Changes: []testimpact.Change{{Path: guardsFile, Status: 'M'}},
		Source: source{old: tree, updated: updated},
	})
	var got []string
	for _, pick := range plan.Picks {
		got = append(got, pick.Name)
	}
	if want := []string{"TestGuard", "TestShared"}; !slices.Equal(got, want) {
		t.Errorf("picked %q, want %q", got, want)
	}
}

// The builders' reach is read in both trees: the code of the map's commit built
// what the recorded tests stood on. A call that the change takes out of a
// package outside the share's paths still led a builder to what changed with
// it.
func TestWhatABuilderReachedAtTheMapsCommitCounts(t *testing.T) {
	t.Parallel()
	const (
		entry  = builderFile + "#server.makeTemplate"
		quotes = "libs/quotes/quotes.go"
	)
	rec := func(name string, funcs ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: "e2e/a", Name: name, Passed: true}, Funcs: funcs}
	}
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		rec("TestBuilder", entry, builderFile+"#prepare", quotes+"#Quote", migrateFile+"#Unused"),
		rec("TestSecond", entry),
		rec("TestNoDatabase", "libs/z/z.go#Z"),
	}, nil)
	cfg := fixtureConfig(t)
	cfg.Shared = []testimpact.Share{{
		Paths: []string{"libs/pkg/dbtest/", "libs/pkg/db/"}, Package: "libs/pkg/dbtest", Entry: entry,
		Builders: []string{entry}, Why: "the template every test process copies",
	}}
	old := map[string]string{
		builderFile: strings.NewReplacer("libs/pkg/db\"", "libs/pkg/db\"\nimport \"example.com/repo/libs/quotes\"", "quote(name)", "quotes.Quote(name)").Replace(builderSrc),
		quotes:      "package quotes\n\nimport \"example.com/repo/libs/pkg/db\"\n\nfunc Quote(name string) string { return name + db.Unused() }\n",
		migrateFile: migrateSrc,
	}
	updated := treeWith(old, map[string]string{
		quotes:      "package quotes\n\nfunc Quote(name string) string { return name }\n",
		migrateFile: edit(t, migrateSrc, `return ""`, `return "x"`),
	})
	got, reasons := picked(selectPlan(t, testimpact.Input{
		Config: cfg, Map: m, Tests: map[string][]string{"e2e/a": {"TestBuilder", "TestNoDatabase", "TestSecond"}},
		Source: source{old: old, updated: updated}, Changes: changesBetween(old, updated),
	}))
	if want := []string{"TestBuilder", "TestSecond"}; !slices.Equal(got, want) {
		t.Errorf("picked %q (%q), want %q", got, reasons, want)
	}
}
