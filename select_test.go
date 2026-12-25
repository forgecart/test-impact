// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// source is two trees held in memory.
type source struct {
	old, updated map[string]string
}

func (s source) Old(file string) []byte { return content(s.old, file) }
func (s source) New(file string) []byte { return content(s.updated, file) }

func content(tree map[string]string, file string) []byte {
	if body, ok := tree[file]; ok {
		return []byte(body)
	}
	return nil
}

// GoFiles lists the Go files of a directory, "" for the root as the
// command's source has it.
func (s source) GoFiles(dir string) []string {
	var files []string
	for file := range s.updated {
		if filepath.ToSlash(filepath.Dir(file)) == cmp.Or(dir, ".") && strings.HasSuffix(file, ".go") && !strings.HasSuffix(file, "_test.go") {
			files = append(files, file)
		}
	}
	slices.Sort(files)
	return files
}

// The fixture: three recorded tests of two packages, and what each did.
//
//	TestHold  executed the hold decider, its query GetHold and its proto code, and opened a fixture
//	TestTask  executed the task board, which uses hold's api, and listed the fixtures' directory
//	TestBoot  executed only what every process executes: the init functions
func fixture() (*testimpact.Map, map[string][]string, map[string]string) {
	rec := func(pkg, name string, funcs []string, read ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: pkg, Name: name, Passed: true, Millis: 1000, Read: read}, Funcs: funcs}
	}
	inits := []string{"apps/boot/wire.go#init", "libs/host/api/gen/v1/host.pb.go#init", "libs/host/api/gen/v1/host.pb.go#file_host_proto_init", "db/embed.go#Migrations", "libs/clustertest/clustertest.go#Main"}
	m := testimpact.Build("c0", "e2e", []string{"libs/host/gate/decider.go#Never", "libs/host/store/gen/holds.sql.go#Queries.Unused"}, []testimpact.Recorded{
		rec("e2e/host", "TestHold", append([]string{
			"libs/host/gate/decider.go#Decide", "libs/host/store/gen/holds.sql.go#Queries.GetHold", "libs/host/api/gen/v1/host.pb.go#Hold.GetID",
		}, inits...), "db/fixtures/host.sql"),
		rec("e2e/team", "TestTask", append([]string{"libs/team/board/board.go#Board"}, inits...), "db/fixtures/"),
		rec("e2e/team", "TestBoot", inits),
	}, map[string]testimpact.Package{
		"libs/host/api":   {},
		"libs/host/gate":  {Imports: []string{"libs/host/api"}},
		"libs/team/board": {Imports: []string{"libs/host/api"}},
		"db":              {Embeds: []string{"db/migrations/0001.sql"}},
		"apps/boot":       {Imports: []string{"libs/host/gate", "libs/team/board"}},
		"e2e/host":        {Imports: []string{"apps/boot", "db"}},
		"e2e/team":        {Imports: []string{"apps/boot", "db"}},
	})
	tests := map[string][]string{"e2e/host": {"TestHold"}, "e2e/team": {"TestBoot", "TestTask"}}
	tree := map[string]string{
		"libs/host/gate/decider.go":         "package gate\n\nimport \"example.com/repo/libs/host/api\"\n\nfunc Decide() int { return api.Limit }\n\nfunc Never() {}\n",
		"libs/host/api/api.go":              "package api\n\nconst Limit = 5\n\ntype Hold struct {\n\tID int\n}\n",
		"libs/team/board/board.go":          "package board\n\nimport hostapi \"example.com/repo/libs/host/api\"\n\nfunc Board(h hostapi.Hold) int { return h.ID }\n",
		"libs/host/store/queries/holds.sql": "-- name: GetHold :one\nSELECT 1;\n\n-- name: Unused :one\nSELECT 2;\n",
		"proto/host.proto":                  "option go_package = \"example.com/repo/libs/host/api/gen/v1;hostv1\";\nmessage Hold {}\n",
		"apps/boot/wire.go":                 "package boot\n\nfunc init() { register(1) }\n",
		"e2e/host/host_test.go":             "package host\n\nfunc helper() {}\n\nfunc TestHold(t *testing.T) { helper() }\n",
		"e2e/team/team_test.go":             "package team\n\nfunc TestTask(t *testing.T) {}\n\nfunc TestBoot(t *testing.T) {}\n",
		"e2e/team/testdata/case.json":       "{}",
		"docs/notes.md":                     "plan",
	}
	return m, tests, tree
}

func TestATestRunsOnlyForAReasonThatNamesIt(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	cases := []struct {
		name string
		// edit changes the tree under test; it returns the changes.
		file, body string
		status     byte
		wantMode   string
		want       []string
		wantReason string
	}{
		{
			"a function one test executed", "libs/host/gate/decider.go", "package gate\n\nimport \"example.com/repo/libs/host/api\"\n\nfunc Decide() int { return api.Limit + 1 }\n\nfunc Never() {}\n", 'M',
			testimpact.ModePicked,
			[]string{"e2e/host TestHold"},
			"executed libs/host/gate/decider.go Decide, which changed",
		},
		{
			"a function no test executed", "libs/host/gate/decider.go", "package gate\n\nimport \"example.com/repo/libs/host/api\"\n\nfunc Decide() int { return api.Limit }\n\nfunc Never() { println() }\n", 'M',
			testimpact.ModeEmpty, nil, "",
		},
		{
			"a comment", "libs/host/gate/decider.go", "package gate\n\nimport \"example.com/repo/libs/host/api\"\n\n// Decide decides.\nfunc Decide() int { return api.Limit }\n\nfunc Never() {}\n", 'M',
			testimpact.ModeEmpty, nil, "",
		},
		{
			"an init function, which every process runs", "apps/boot/wire.go", "package boot\n\nfunc init() { register(2) }\n", 'M',
			testimpact.ModePicked,
			[]string{"e2e/host TestHold", "e2e/team TestBoot", "e2e/team TestTask"},
			"executed apps/boot/wire.go init, which changed",
		},
		{
			"a new file with an init function", "apps/boot/wire_new.go", "package boot\n\nfunc init() { register(3) }\n", 'A',
			testimpact.ModePicked,
			[]string{"e2e/host TestHold", "e2e/team TestBoot", "e2e/team TestTask"},
			"its binary links the package apps/boot, which gets a new init function in apps/boot/wire_new.go",
		},
		{
			"a new file without one", "apps/boot/helper.go", "package boot\n\nfunc helper() {}\n", 'A',
			testimpact.ModeEmpty, nil, "",
		},
		{
			"a constant another package's function uses", "libs/host/api/api.go", "package api\n\nconst Limit = 6\n\ntype Hold struct {\n\tID int\n}\n", 'M',
			testimpact.ModePicked,
			[]string{"e2e/host TestHold"},
			"executed libs/host/gate/decider.go Decide, which uses Limit, changed in libs/host/api/api.go",
		},
		{
			"a field an importing package's function reads", "libs/host/api/api.go", "package api\n\nconst Limit = 5\n\ntype Hold struct {\n\tID int64\n}\n", 'M',
			testimpact.ModePicked,
			[]string{"e2e/team TestTask"},
			"executed libs/team/board/board.go Board, which uses Hold, ID, changed in libs/host/api/api.go",
		},
		{
			"one query of a query file", "libs/host/store/queries/holds.sql", "-- name: GetHold :one\nSELECT 3;\n\n-- name: Unused :one\nSELECT 2;\n", 'M',
			testimpact.ModePicked,
			[]string{"e2e/host TestHold"},
			"executed the query GetHold of libs/host/store/queries/holds.sql, which changed",
		},
		{
			"a query no test executed", "libs/host/store/queries/holds.sql", "-- name: GetHold :one\nSELECT 1;\n\n-- name: Unused :one\nSELECT 4;\n", 'M',
			testimpact.ModeEmpty, nil, "",
		},
		{
			"a proto file: its code beyond the registration", "proto/host.proto", "option go_package = \"example.com/repo/libs/host/api/gen/v1;hostv1\";\nmessage Hold { int64 id = 1; }\n", 'M',
			testimpact.ModePicked,
			[]string{"e2e/host TestHold"},
			"executed libs/host/api/gen/v1/host.pb.go Hold.GetID, generated from proto/host.proto, which changed in Hold",
		},
		{
			"a new embedded file", "db/migrations/0002.sql", "CREATE TABLE t ();", 'A',
			testimpact.ModePicked,
			[]string{"e2e/host TestHold", "e2e/team TestBoot", "e2e/team TestTask"},
			"executed the package db, which embeds from db/migrations/, under which db/migrations/0002.sql changed",
		},
		{
			"a file one test opened", "db/fixtures/host.sql", "INSERT;", 'M',
			testimpact.ModePicked,
			[]string{"e2e/host TestHold"},
			"opened db/fixtures/host.sql, which changed",
		},
		{
			"a file added to a directory one test listed", "db/fixtures/new.sql", "INSERT;", 'A',
			testimpact.ModePicked,
			[]string{"e2e/team TestTask"},
			"opened the directory db/fixtures/, under which db/fixtures/new.sql was added or removed",
		},
		{
			"a tool behind one package", "tools/kubeenv.sh", "#!/bin/sh", 'M',
			testimpact.ModeEmpty, nil, "",
		},
		{
			"only a test function of a test file", "e2e/team/team_test.go", "package team\n\nfunc TestTask(t *testing.T) { t.Log() }\n\nfunc TestBoot(t *testing.T) {}\n", 'M',
			testimpact.ModePicked,
			[]string{"e2e/team TestTask"},
			"its test function changed in e2e/team/team_test.go",
		},
		{
			"a helper of a test file", "e2e/host/host_test.go", "package host\n\nfunc helper() { println() }\n\nfunc TestHold(t *testing.T) { helper() }\n", 'M',
			testimpact.ModePicked,
			[]string{"e2e/host TestHold"},
			"references helper of e2e/host/host_test.go, which changed",
		},
		{
			"test data no recorded test opened", "e2e/team/testdata/case.json", "{\"a\": 1}", 'M',
			testimpact.ModePicked,
			[]string{"e2e/team TestBoot", "e2e/team TestTask"},
			"e2e/team/testdata/case.json under its package changed, and no recorded test opened it",
		},
		{"a document", "docs/notes.md", "another plan", 'M', testimpact.ModeEmpty, nil, ""},
		{"a module file", "libs/host/go.mod", "module m", 'M', testimpact.ModeFull, nil, ""},
		{"the selector", "tools/selector/select.go", "package testimpact", 'M', testimpact.ModeFull, nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests, tree := fixture()
			updated := map[string]string{}
			for file, body := range tree {
				updated[file] = body
			}
			updated[c.file] = c.body
			plan := selectPlan(t, testimpact.Input{Config: cfg,
				Map: m, Tests: tests, Source: source{old: tree, updated: updated},
				Changes: []testimpact.Change{{Path: c.file, Status: c.status}},
			})
			if plan.Mode != c.wantMode {
				t.Fatalf("mode = %q (%v), want %q", plan.Mode, plan.Full, c.wantMode)
			}
			var got []string
			for _, pick := range plan.Picks {
				got = append(got, pick.Package+" "+pick.Name)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
			if len(plan.Picks) > 0 && plan.Picks[0].Reason != c.wantReason {
				t.Errorf("reason = %q, want %q", plan.Picks[0].Reason, c.wantReason)
			}
			if c.wantMode == testimpact.ModeEmpty && !slices.Equal(plan.Unreached, []string{c.file}) {
				t.Errorf("unreached = %q, want [%s]", plan.Unreached, c.file)
			}
		})
	}
}

func TestAToolReachesTheTestsThatExecutedItsPackage(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestCluster", Passed: true}, Funcs: []string{"libs/pkg/k8s/clustertest/main.go#Main"}},
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestPlain", Passed: true}, Funcs: []string{"libs/x/x.go#X"}},
	}, nil)
	plan := selectPlan(t, testimpact.Input{Config: cfg,
		Map: m, Tests: map[string][]string{"e2e/a": {"TestCluster", "TestPlain"}}, Source: source{},
		Changes: []testimpact.Change{{Path: "tools/pins/kubeenv/go.mod", Status: 'M'}},
	})
	if plan.Mode != testimpact.ModePicked || len(plan.Picks) != 1 || plan.Picks[0].Name != "TestCluster" {
		t.Errorf("plan = %s %+v, want TestCluster alone picked", plan.Mode, plan.Picks)
	}
}

func TestATestTheMapCannotAnswerForAlwaysRuns(t *testing.T) {
	t.Parallel()
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestGreen", Passed: true}},
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestRed", Passed: false}},
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestBusy", Passed: true, ReadsLost: true}},
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestParent", Passed: true, ChildLost: true}},
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestGone", Passed: false}},
	}, nil)
	tests := map[string][]string{"e2e/a": {"TestBusy", "TestGreen", "TestNew", "TestParent", "TestRed"}, "e2e/b": {"TestOfANewPackage"}}
	plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests, Source: source{}})
	var got []string
	for _, pick := range plan.Picks {
		got = append(got, pick.Name+": "+pick.Reason)
	}
	want := []string{
		"TestBusy: it opened more files than the recording could follow",
		"TestNew: the map does not hold it: new, or never recorded",
		"TestParent: a process of its test binary that it started left no coverage when it was recorded, so not all that it executes is known",
		"TestRed: it failed when it was recorded, so what it executes is not known",
		"TestOfANewPackage: the map does not hold it: new, or never recorded",
	}
	if !slices.Equal(got, want) {
		t.Errorf("picked %q, want %q", got, want)
	}

	none := selectPlan(t, testimpact.Input{Config: fixtureConfig(t), MapProblem: "none published yet", Module: "e2e", Tests: tests})
	if none.Mode != testimpact.ModeFull || !slices.Equal(none.Full, []string{"no map: none published yet"}) {
		t.Errorf("without a map: %s %q, want full, for the missing map", none.Mode, none.Full)
	}
}

func TestAGoTestCallRunsExactlyThePickedTests(t *testing.T) {
	t.Parallel()
	tests := map[string][]string{"e2e/a": {"TestOne", "TestShared"}, "e2e/b": {"TestShared", "TestTwo"}, "e2e/c": {"TestThree"}}
	plan := testimpact.Plan{Module: "e2e", Picks: []testimpact.Pick{
		{Package: "e2e/a", Name: "TestOne"}, {Package: "e2e/b", Name: "TestShared"}, {Package: "e2e/c", Name: "TestThree"},
	}}
	got := plan.GoRuns(tests)
	want := []testimpact.Run{
		{Packages: []string{"./a", "./c"}, Pattern: "^(TestOne|TestThree)$"},
		{Packages: []string{"./b"}, Pattern: "^(TestShared)$"},
	}
	if len(got) != len(want) {
		t.Fatalf("runs = %+v, want %+v", got, want)
	}
	for i := range want {
		if !slices.Equal(got[i].Packages, want[i].Packages) || got[i].Pattern != want[i].Pattern {
			t.Errorf("run %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestThePlanPrintsEveryPickWithItsReason(t *testing.T) {
	t.Parallel()
	plan := testimpact.Plan{
		Module: "e2e", MapCommit: "c0", Mode: testimpact.ModePicked, Changed: 2, Tests: 9, Millis: 9000, PickedMillis: 2000,
		Picks:     []testimpact.Pick{{Package: "e2e/a", Name: "TestOne", Reason: "executed x.go F, which changed", More: 2}},
		Unreached: []string{"docs/a.md"},
	}
	var out bytes.Buffer
	plan.Print(&out)
	const want = "testimpact: e2e: map of c0, 2 changed files since\n" +
		"testimpact: e2e: 1 of 9 tests run (2 s of 9 s as recorded, each test in a process of its own)\n" +
		"  e2e/a\n" +
		"    TestOne: executed x.go F, which changed (and 2 more reasons)\n" +
		"testimpact: 1 changed files reach no test of e2e:\n" +
		"  docs/a.md\n"
	if out.String() != want {
		t.Errorf("printed:\n%s\nwant:\n%s", out.String(), want)
	}
}

// The rules against the repository itself.

// A plan of every test for a file no map can follow keeps what the other
// rules picked for the changes since the map's commit: a recording of every
// test is held against it.
func TestAPlanOfEveryTestKeepsThePlanItReplaced(t *testing.T) {
	t.Parallel()
	m, tests, tree := fixture()
	updated := map[string]string{}
	for file, body := range tree {
		updated[file] = body
	}
	updated["libs/host/gate/decider.go"] = strings.Replace(tree["libs/host/gate/decider.go"], "return api.Limit", "return api.Limit + 1", 1)
	plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t),
		Map: m, Tests: tests, Source: source{old: tree, updated: updated},
		Changes: []testimpact.Change{{Path: "go.work", Status: 'M'}, {Path: "libs/host/gate/decider.go", Status: 'M'}},
	})
	if plan.Mode != testimpact.ModeFull || len(plan.Picks) != 0 {
		t.Fatalf("plan = %s with %d picks, want every test", plan.Mode, len(plan.Picks))
	}
	if plan.Instead == nil || plan.Instead.Since != "c0" || plan.Instead.Mode != testimpact.ModePicked || !slices.Equal(plan.Instead.Picks, []string{"e2e/host TestHold"}) {
		t.Errorf("the plan it replaced = %+v, want TestHold picked since c0", plan.Instead)
	}
}

// go test runs more than Test functions: the seed corpus of every fuzz
// target, and every example that says what it prints. A selection that
// knew only Test functions would stop running them.
func TestFuzzTargetsAndExamplesWithOutputAreTests(t *testing.T) {
	t.Parallel()
	const src = `package p

func TestPlain(t *testing.T) {}

func TestMain(m *testing.M) {}

func Testify() {}

func FuzzParse(f *testing.F) {}

func Fuzzy() {}

func ExamplePrint() {
	fmt.Println("x")
	// Output: x
}

func Example_unordered() {
	fmt.Println("x")
	// Unordered output:
	// x
}

func ExampleSilent() {
	fmt.Println("go test compiles it and does not run it")
}

func BenchmarkFast(b *testing.B) {}

func (s *suite) TestMethod(t *testing.T) {}
`
	got := testimpact.TestsOf([]byte(src))
	if want := []string{"TestPlain", "FuzzParse", "ExamplePrint", "Example_unordered"}; !slices.Equal(got, want) {
		t.Errorf("TestsOf = %q, want %q", got, want)
	}
}

// A changed fuzz target is its own test, like a changed test function.
func TestAChangedFuzzTargetIsPicked(t *testing.T) {
	t.Parallel()
	const file = "libs/p/p_test.go"
	old := "package p\n\nfunc TestA(t *testing.T) {}\n\nfunc FuzzB(f *testing.F) { f.Add(1) }\n"
	m := testimpact.Build("c0", "libs/p", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "libs/p", Name: "TestA", Passed: true}},
		{Test: testimpact.Test{Package: "libs/p", Name: "FuzzB", Passed: true}},
	}, nil)
	plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t),
		Map: m, Tests: map[string][]string{"libs/p": {"FuzzB", "TestA"}}, Changes: []testimpact.Change{{Path: file, Status: 'M'}},
		Source: source{old: map[string]string{file: old}, updated: map[string]string{file: strings.Replace(old, "f.Add(1)", "f.Add(2)", 1)}},
	})
	if len(plan.Picks) != 1 || plan.Picks[0].Name != "FuzzB" {
		t.Errorf("picked %+v, want FuzzB alone: its own function changed", plan.Picks)
	}
}

// go test runs an example's output comment as what the example checks:
// the last comment of its body, when it starts with "Output:" or
// "Unordered output:" (go/doc). Comments are no code otherwise, so a change
// to that comment alone is the only one of the file that runs the example,
// and it runs that example alone. What go test compares is the output
// trimmed of the space around it, its lines sorted where their order does
// not count: a change to neither runs nothing.
func TestAnExamplesOutputCommentIsWhatItChecks(t *testing.T) {
	t.Parallel()
	const file = "libs/p/p_test.go"
	const old = `package p

import "fmt"

func TestA(t *testing.T) {}

// ExampleOrdered prints two lines.
func ExampleOrdered() {
	// Print both.
	fmt.Println("one")
	fmt.Println("two")
	// Output:
	// one
	// two
}

func ExampleUnordered() {
	fmt.Println("x")
	fmt.Println("y")
	// Unordered output:
	// x
	// y
}

func ExampleSilent() {
	fmt.Println("go test compiles it and does not run it")
}
`
	const checks = "the output its example checks changed in " + file
	m := testimpact.Build("c0", "libs/p", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "libs/p", Name: "TestA", Passed: true}},
		{Test: testimpact.Test{Package: "libs/p", Name: "ExampleOrdered", Passed: true}},
		{Test: testimpact.Test{Package: "libs/p", Name: "ExampleUnordered", Passed: true}},
	}, nil)
	edit := func(src string, pairs ...string) string {
		t.Helper()
		for i := 0; i < len(pairs); i += 2 {
			if strings.Count(src, pairs[i]) != 1 {
				t.Fatalf("%q is not once in the source", pairs[i])
			}
			src = strings.Replace(src, pairs[i], pairs[i+1], 1)
		}
		return src
	}
	cases := []struct {
		name string
		// base is the file at the change's base where a landing changed
		// it too; "" where none did.
		base, updated string
		want          []string
		wantReason    string
	}{
		{
			name:       "the text of an output",
			updated:    edit(old, "// one\n\t// two", "// one\n\t// three"),
			want:       []string{"ExampleOrdered"},
			wantReason: checks,
		},
		{
			name:       "the order of an output whose order counts",
			updated:    edit(old, "// one\n\t// two", "// two\n\t// one"),
			want:       []string{"ExampleOrdered"},
			wantReason: checks,
		},
		{
			name:    "the order of an unordered output",
			updated: edit(old, "// x\n\t// y", "// y\n\t// x"),
		},
		{
			name:       "the text of an unordered output",
			updated:    edit(old, "// x\n\t// y", "// x\n\t// z"),
			want:       []string{"ExampleUnordered"},
			wantReason: checks,
		},
		{
			name:       "an output that stops counting its order",
			updated:    edit(old, "// Output:", "// Unordered output:"),
			want:       []string{"ExampleOrdered"},
			wantReason: checks,
		},
		{
			name:       "a space inside a line of an output",
			updated:    edit(old, "// two\n", "//  two\n"),
			want:       []string{"ExampleOrdered"},
			wantReason: checks,
		},
		{
			// The first line of the output starts where the space around
			// it ends: go test trims it away.
			name:    "the space around an output",
			updated: edit(old, "// Output:\n\t// one", "// Output:\n\t//\n\t//  one", "// two\n", "// two   \n\t//\n"),
		},
		{
			name:    "an output that moves to the line of its prefix",
			updated: edit(old, "// Output:\n\t// one", "// Output: one"),
		},
		{
			name:    "a comment of an example that is not its output",
			updated: edit(old, "// Print both.", "// Print both lines."),
		},
		{
			name:    "the doc comment of an example",
			updated: edit(old, "// ExampleOrdered prints two lines.", "// ExampleOrdered prints one line, then another."),
		},
		{
			// It is a test now: the map does not hold it.
			name:       "an output added to an example that had none",
			updated:    edit(old, "does not run it\")\n", "does not run it\")\n\t// Output: go test compiles it and does not run it\n"),
			want:       []string{"ExampleSilent"},
			wantReason: "the map does not hold it: new, or never recorded",
		},
		{
			// It is no test any more: there is nothing to run.
			name:    "the output of an example taken away",
			updated: edit(old, "\t// Unordered output:\n\t// x\n\t// y\n", ""),
		},
		{
			name:       "a new example with an output",
			updated:    old + "\nfunc ExampleNew() {\n\tfmt.Println(1)\n\t// Output: 1\n}\n",
			want:       []string{"ExampleNew"},
			wantReason: "the map does not hold it: new, or never recorded",
		},
		{
			name:       "the output and the code of an example",
			updated:    edit(old, "\"one\")", "\"three\")", "// one\n\t// two", "// three\n\t// two"),
			want:       []string{"ExampleOrdered"},
			wantReason: "its test function changed in " + file,
		},
		{
			// What the change did to the file counts: the landing before
			// its base answered for the other output.
			name:       "an output a landing changed, in a test file the change changes too",
			base:       edit(old, "// one\n\t// two", "// one\n\t// three"),
			updated:    edit(old, "// one\n\t// two", "// one\n\t// three", "// x\n\t// y", "// x\n\t// z"),
			want:       []string{"ExampleUnordered"},
			wantReason: checks,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			base := old
			var since []testimpact.Change
			if c.base != "" {
				base = c.base
				since = []testimpact.Change{{Path: file, Status: 'M'}}
			}
			plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t),
				Map: m, Tests: map[string][]string{"libs/p": testimpact.TestsOf([]byte(c.updated))},
				Since: since, Changes: []testimpact.Change{{Path: file, Status: 'M'}},
				Source: baseSource{source: source{old: map[string]string{file: old}, updated: map[string]string{file: c.updated}}, base: map[string]string{file: base}},
			})
			var got []string
			for _, pick := range plan.Picks {
				got = append(got, pick.Name)
			}
			if !slices.Equal(got, c.want) {
				t.Fatalf("picked %q, want %q (%+v)", got, c.want, plan.Picks)
			}
			if len(c.want) > 0 && plan.Picks[0].Reason != c.wantReason {
				t.Errorf("reason = %q, want %q", plan.Picks[0].Reason, c.wantReason)
			}
			if len(c.want) == 0 && !slices.Equal(plan.Unreached, []string{file}) {
				t.Errorf("unreached = %q, want [%s]", plan.Unreached, file)
			}
		})
	}
}

// A module without a test has no selection to print: its job's log is not
// told that all of no tests run.
func TestAPlanOfAModuleWithoutTestsPrintsNothing(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	testimpact.Plan{Module: "apps/printer", Mode: testimpact.ModeFull, Full: []string{"no map"}}.Print(&out)
	if out.Len() != 0 {
		t.Errorf("printed %q, want nothing", out.String())
	}
	testimpact.Plan{Module: "libs/a", Mode: testimpact.ModeFull, Tests: 2, Full: []string{"no map"}}.Print(&out)
	if !strings.Contains(out.String(), "ALL 2 tests run") {
		t.Errorf("printed %q, want the line of a module with tests", out.String())
	}
}

// No code names the blank identifier: a blank variable whose declaration
// names a changed one leads to no other code, and a function that assigns
// to _ or ranges over _ uses nothing that changed.
func TestTheBlankIdentifierIsNoNameToFollow(t *testing.T) {
	t.Parallel()
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestUses", Passed: true}, Funcs: []string{"libs/p/p.go#Use"}},
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestBlank", Passed: true}, Funcs: []string{"libs/p/q.go#Sum"}},
	}, map[string]testimpact.Package{"libs/p": {}, "e2e/a": {Imports: []string{"libs/p"}}})
	tree := map[string]string{
		"libs/p/p.go": "package p\n\ntype T struct{ A int }\n\nfunc Use(t T) int { return t.A }\n",
		"libs/p/q.go": "package p\n\ntype I interface{ M() }\n\nvar _ I = T{}\n\nfunc Sum(xs []int) (n int) {\n\tfor _, x := range xs {\n\t\tn += x\n\t}\n\treturn n\n}\n",
	}
	updated := map[string]string{"libs/p/p.go": strings.Replace(tree["libs/p/p.go"], "A int", "A int64", 1), "libs/p/q.go": tree["libs/p/q.go"]}
	plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t),
		Map: m, Tests: map[string][]string{"e2e/a": {"TestBlank", "TestUses"}}, Source: source{old: tree, updated: updated},
		Changes: []testimpact.Change{{Path: "libs/p/p.go", Status: 'M'}},
	})
	var got []string
	for _, pick := range plan.Picks {
		got = append(got, pick.Name+": "+pick.Reason)
	}
	if want := []string{"TestUses: executed libs/p/p.go Use, which uses T, A, changed in libs/p/p.go"}; !slices.Equal(got, want) {
		t.Errorf("picked %q, want %q", got, want)
	}
}

// attributed returns each pick of a plan as "<package> <name>" with every
// reason it was picked for and every reason the files since the map's
// commit gave it, read through the plan's reasons.
func attributed(t *testing.T, plan testimpact.Plan) map[string][2][]string {
	t.Helper()
	got := map[string][2][]string{}
	text := func(at int) string {
		if at < 0 || at >= len(plan.PickReasons) {
			t.Fatalf("a pick names reason %d of %d", at, len(plan.PickReasons))
		}
		return plan.PickReasons[at]
	}
	for _, pick := range plan.Picks {
		var all, stale []string
		for _, at := range pick.All {
			all = append(all, text(at))
		}
		for _, at := range pick.Stale {
			stale = append(stale, text(at))
		}
		if len(all) == 0 || all[0] != pick.Reason || len(all) != pick.More+1 {
			t.Errorf("%s %s: All %q with Reason %q and More %d, want the reason first and More+1 of them", pick.Package, pick.Name, all, pick.Reason, pick.More)
		}
		got[pick.Package+" "+pick.Name] = [2][]string{all, stale}
	}
	return got
}

func TestAPickListsEveryReasonInTheOrderFound(t *testing.T) {
	t.Parallel()
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestBoth", Passed: true}, Funcs: []string{"libs/p/p.go#F", "libs/q/q.go#G"}},
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestOne", Passed: true}, Funcs: []string{"libs/p/p.go#F"}},
	}, nil)
	old := map[string]string{"libs/p/p.go": "package p\n\nfunc F() int { return 1 }\n", "libs/q/q.go": "package q\n\nfunc G() int { return 1 }\n"}
	updated := map[string]string{"libs/p/p.go": "package p\n\nfunc F() int { return 2 }\n", "libs/q/q.go": "package q\n\nfunc G() int { return 2 }\n"}
	plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t),
		Map: m, Tests: map[string][]string{"e2e/a": {"TestBoth", "TestOne"}}, Source: source{old: old, updated: updated},
		Changes: []testimpact.Change{{Path: "libs/q/q.go", Status: 'M'}, {Path: "libs/p/p.go", Status: 'M'}},
	})
	want := []string{"executed libs/p/p.go F, which changed", "executed libs/q/q.go G, which changed"}
	if !slices.Equal(plan.PickReasons, want) {
		t.Errorf("reasons = %q, want %q", plan.PickReasons, want)
	}
	got := attributed(t, plan)
	if all := got["e2e/a TestBoth"][0]; !slices.Equal(all, want) {
		t.Errorf("TestBoth: All = %q, want %q", all, want)
	}
	if all := got["e2e/a TestOne"][0]; !slices.Equal(all, want[:1]) {
		t.Errorf("TestOne: All = %q, want %q", all, want[:1])
	}
	if len(plan.Picks) != 2 || !slices.Equal(plan.Picks[0].All[:1], plan.Picks[1].All) {
		t.Errorf("picks %+v, want the reason both share at one place", plan.Picks)
	}
}

func TestAStalePickListsEveryReasonTheLandingsGave(t *testing.T) {
	t.Parallel()
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestOld", Passed: true}, Funcs: []string{"libs/p/p.go#F", "libs/p/q.go#G"}},
		{Test: testimpact.Test{Package: "e2e/b", Name: "TestApart", Passed: true}, Funcs: []string{"libs/z/z.go#Z"}},
	}, map[string]testimpact.Package{"e2e/a": {Imports: []string{"libs/p"}}, "e2e/b": {Imports: []string{"libs/z"}}, "libs/p": {}, "libs/z": {}})
	old := map[string]string{"libs/p/p.go": "package p\n\nfunc F() int { return 1 }\n", "libs/p/q.go": "package p\n\nfunc G() int { return 1 }\n"}
	// libs/n came after the map's commit, and the change adds a file to it:
	// every test whose record is older than its code runs for it.
	updated := map[string]string{
		"libs/p/p.go": "package p\n\nfunc F() int { return 2 }\n", "libs/p/q.go": "package p\n\nfunc G() int { return 2 }\n",
		"libs/n/n.go": "package n\n\nfunc N() int { return 1 }\n", "libs/n/r.go": "package n\n\nfunc H() {}\n",
	}
	plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t),
		Map: m, Tests: map[string][]string{"e2e/a": {"TestOld"}, "e2e/b": {"TestApart"}}, Source: source{old: old, updated: updated},
		Changes: []testimpact.Change{{Path: "libs/n/r.go", Status: 'A'}},
		Since:   []testimpact.Change{{Path: "libs/p/q.go", Status: 'M'}, {Path: "libs/p/p.go", Status: 'M'}, {Path: "libs/n/n.go", Status: 'A'}},
	})
	got := attributed(t, plan)
	if len(got) != 1 {
		t.Fatalf("picked %v, want TestOld alone", got)
	}
	wantAll := []string{"its record is older than the code it runs (executed libs/p/p.go F, which changed, since the map's commit), and the change touches libs/n/r.go in libs/n, a package that came after the map's commit"}
	wantStale := []string{"executed libs/p/p.go F, which changed", "executed libs/p/q.go G, which changed"}
	if all, stale := got["e2e/a TestOld"][0], got["e2e/a TestOld"][1]; !slices.Equal(all, wantAll) || !slices.Equal(stale, wantStale) {
		t.Errorf("TestOld: All %q, Stale %q; want %q and %q", all, stale, wantAll, wantStale)
	}
}

// A test whose record is older than the code it runs runs for that only
// where a file of the change says what no record can answer: a migration, a
// fixture or the roles, or a file of a package that came after the map's
// commit. For any other file the record is trusted as it stands: the test
// runs where its record reaches the file, by that rule's reason alone, and
// that its binary links the file's package picks nothing.
func TestAnOlderRecordRunsOnlyForTheDatabaseOrAPackageThatCame(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	// TestOld executed F, which a landing since the map's commit changed,
	// and G; TestApart executed Z. Both binaries link libs/q, whose H no
	// test executed.
	m := testimpact.Build("c0", "e2e", []string{"libs/q/q.go#H"}, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestOld", Passed: true}, Funcs: []string{"libs/p/p.go#F", "libs/q/q.go#G"}},
		{Test: testimpact.Test{Package: "e2e/b", Name: "TestApart", Passed: true}, Funcs: []string{"libs/z/z.go#Z"}},
	}, map[string]testimpact.Package{
		"e2e/a": {Imports: []string{"libs/p", "libs/q"}}, "e2e/b": {Imports: []string{"libs/q", "libs/z"}}, "libs/p": {}, "libs/q": {}, "libs/z": {},
	})
	const (
		landed    = "executed libs/p/p.go F, which changed"
		older     = "its record is older than the code it runs (" + landed + ", since the map's commit), and the change touches "
		byDB      = ", which reaches a test by what its record says it used of its database, and what its code can come to now is not known: the tree under test holds no Go file of the package e2e/a"
		executedG = "executed libs/q/q.go G, which changed"
		migration = "db/migrations/team/2.sql"
	)
	q := func(g, h int) string {
		return fmt.Sprintf("package q\n\nfunc G() int { return %d }\n\nfunc H() int { return %d }\n", g, h)
	}
	old := map[string]string{
		"libs/p/p.go": "package p\n\nfunc F() int { return 1 }\n", "libs/q/q.go": q(1, 1), "libs/z/z.go": "package z\n\nfunc Z() {}\n",
		"db/roles.sql": "CREATE ROLE app_runtime;\n",
	}
	cases := []struct {
		name string
		// change are the files of the change, each with its body in the
		// tree under test; since the files that landed after the map's
		// commit beside libs/p/p.go, each added.
		change, since map[string]string
		// want are the picks, each with every reason it was picked for and
		// every reason the landings gave it (attributed).
		want          map[string][2][]string
		wantUnreached []string
	}{
		{
			name:          "a function of a package its binary links that no record executed",
			change:        map[string]string{"libs/q/q.go": q(1, 2)},
			wantUnreached: []string{"libs/q/q.go"},
		},
		{
			name:   "a function its record executed runs it by that rule alone",
			change: map[string]string{"libs/q/q.go": q(2, 1)},
			want:   map[string][2][]string{"e2e/a TestOld": {{executedG}, nil}},
		},
		{
			name:   "a migration",
			change: map[string]string{migration: "CREATE TABLE marks (id int PRIMARY KEY);\n"},
			want:   map[string][2][]string{"e2e/a TestOld": {{older + migration + byDB}, {landed}}},
		},
		{
			name:   "a fixture",
			change: map[string]string{"db/fixtures/team/2.sql": "INSERT INTO marks VALUES (1);\n"},
			want:   map[string][2][]string{"e2e/a TestOld": {{older + "db/fixtures/team/2.sql" + byDB}, {landed}}},
		},
		{
			name:   "the roles",
			change: map[string]string{"db/roles.sql": "CREATE ROLE app_runtime;\nCREATE ROLE app_more;\n"},
			want:   map[string][2][]string{"e2e/a TestOld": {{older + "db/roles.sql" + byDB}, {landed}}},
		},
		{
			name:   "a file of a package that came after the map's commit",
			since:  map[string]string{"libs/n/n.go": "package n\n\nfunc N() int { return 1 }\n"},
			change: map[string]string{"libs/n/m.go": "package n\n\nfunc M() int { return N() }\n"},
			want:   map[string][2][]string{"e2e/a TestOld": {{older + "libs/n/m.go in libs/n, a package that came after the map's commit"}, {landed}}},
		},
		{
			name:   "a migration beside a function its record executed",
			change: map[string]string{migration: "CREATE TABLE marks (id int PRIMARY KEY);\n", "libs/q/q.go": q(2, 1)},
			want:   map[string][2][]string{"e2e/a TestOld": {{executedG, older + migration + byDB}, {landed}}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			updated := maps.Clone(old)
			updated["libs/p/p.go"] = "package p\n\nfunc F() int { return 2 }\n"
			in := testimpact.Input{Config: cfg,
				Map: m, Tests: map[string][]string{"e2e/a": {"TestOld"}, "e2e/b": {"TestApart"}},
				Since: []testimpact.Change{{Path: "libs/p/p.go", Status: 'M'}},
			}
			for file, body := range c.since {
				updated[file] = body
				in.Since = append(in.Since, testimpact.Change{Path: file, Status: 'A'})
			}
			for file, body := range c.change {
				updated[file] = body
				status := byte('A')
				if _, ok := old[file]; ok {
					status = 'M'
				}
				in.Changes = append(in.Changes, testimpact.Change{Path: file, Status: status})
			}
			in.Source = source{old: old, updated: updated}
			plan := selectPlan(t, in)
			got := attributed(t, plan)
			if len(got) != len(c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
			for test, want := range c.want {
				if all, stale := got[test][0], got[test][1]; !slices.Equal(all, want[0]) || !slices.Equal(stale, want[1]) {
					t.Errorf("%s: All %q, Stale %q; want %q and %q", test, all, stale, want[0], want[1])
				}
			}
			if !slices.Equal(plan.Unreached, c.wantUnreached) {
				t.Errorf("unreached = %q, want %q", plan.Unreached, c.wantUnreached)
			}
		})
	}
}

// A package the map does not know came after the map's commit only where
// the repository held no Go file of it there. The map's packages are those
// its module's tests build with: a library module's map does not know an
// application package beside it, however long it stood, and a file added
// to that package since the map's commit leaves every record of the
// library's tests trusted for a change to it, at the widest level of the
// rule and at stale=came. A package that did come still picks them.
func TestAPackageThatStoodAtTheMapsCommitDidNotComeAfterIt(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	// TestLib executed F, which a landing since the map's commit changed;
	// no test of the library builds with apps/web.
	m := testimpact.Build("c0", "libs/core", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "libs/core", Name: "TestLib", Passed: true}, Funcs: []string{"libs/core/core.go#F"}},
	}, map[string]testimpact.Package{"libs/core": {}})
	const (
		landed = "executed libs/core/core.go F, which changed"
		came   = "its record is older than the code it runs (" + landed + ", since the map's commit), and the change touches apps/web/web.go in apps/web, a package that came after the map's commit"
	)
	cases := []struct {
		name string
		// old are the files of apps/web at the map's commit; since the
		// files that landed after it beside libs/core/core.go, each with its
		// body: one added, or one removed where the body is empty.
		old   map[string]string
		since map[string]string
		// status is that of apps/web/web.go, which the change touches.
		status byte
		want   []string
	}{
		{
			name:   "a package that stood at the map's commit",
			old:    map[string]string{"apps/web/web.go": "package web\n\nfunc Serve() int { return 1 }\n"},
			since:  map[string]string{"apps/web/routes.go": "package web\n\nfunc Routes() {}\n"},
			status: 'M',
		},
		{
			name: "a package whose every file at the map's commit went since",
			old:  map[string]string{"apps/web/main.go": "package web\n\nfunc Main() {}\n"},
			since: map[string]string{
				"apps/web/main.go":   "",
				"apps/web/routes.go": "package web\n\nfunc Routes() {}\n",
			},
			status: 'A',
		},
		{
			name: "a package that held only test files at the map's commit",
			old:  map[string]string{"apps/web/web_test.go": "package web\n\nfunc TestWeb(t *testing.T) {}\n"},
			since: map[string]string{
				"apps/web/routes.go": "package web\n\nfunc Routes() {}\n",
			},
			status: 'A',
			want:   []string{"TestLib: " + came},
		},
		{
			name:   "a package that came after the map's commit",
			since:  map[string]string{"apps/web/routes.go": "package web\n\nfunc Routes() {}\n"},
			status: 'A',
			want:   []string{"TestLib: " + came},
		},
	}
	for _, c := range cases {
		for _, levels := range []testimpact.Levels{{}, {Stale: "came"}} {
			name := c.name + " at the widest level"
			if levels.Stale != "" {
				name = c.name + " at " + levels.String()
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				old := map[string]string{"libs/core/core.go": "package core\n\nfunc F() int { return 1 }\n"}
				maps.Copy(old, c.old)
				updated := maps.Clone(old)
				updated["libs/core/core.go"] = "package core\n\nfunc F() int { return 2 }\n"
				updated["apps/web/web.go"] = "package web\n\nfunc Serve() int { return 2 }\n"
				in := testimpact.Input{Config: cfg, Levels: levels,
					Map: m, Tests: map[string][]string{"libs/core": {"TestLib"}},
					Changes: []testimpact.Change{{Path: "apps/web/web.go", Status: c.status}},
					Since:   []testimpact.Change{{Path: "libs/core/core.go", Status: 'M'}},
				}
				for file, body := range c.since {
					status := byte('A')
					if body == "" {
						status = 'D'
						delete(updated, file)
					} else {
						updated[file] = body
					}
					in.Since = append(in.Since, testimpact.Change{Path: file, Status: status})
				}
				in.Source = source{old: old, updated: updated}
				plan := selectPlan(t, in)
				var got []string
				for _, pick := range plan.Picks {
					got = append(got, pick.Name+": "+pick.Reason)
				}
				if !slices.Equal(got, c.want) {
					t.Errorf("picked %q, want %q", got, c.want)
				}
			})
		}
	}
}

// A package comes with its first Go file that is no test file, and that the
// tests are built with: only then may code of another package run it. So a test
// file that lands in a directory brings none, whatever the change touches below
// it; and one that held test files alone, or files no build of the tests takes,
// holds no package before that, whether the map knows its tests or not.
func TestAPackageComesWithItsFirstFileThatAnotherMayRun(t *testing.T) {
	t.Parallel()
	const (
		tests  = "package web\n\nfunc TestWeb(t *testing.T) {}\n"
		routes = "package web\n\nfunc Routes() int { return 1 }\n"
	)
	cases := []struct {
		name string
		// own is set where the map holds a test of apps/web, which the change
		// reaches anyhow, and linked where the binary of TestLib links apps/web.
		own, linked bool
		// old are files of apps/web at the map's commit, and since those that
		// landed; touched is what the change touches.
		old, since map[string]string
		touched    string
		came       bool
	}{
		{name: "a test file in a directory of test files", old: map[string]string{"web_test.go": tests}, since: map[string]string{"more_test.go": tests}, touched: "testdata/README.md"},
		{name: "a test file in a directory of test files that the map knows", own: true, old: map[string]string{"web_test.go": tests}, since: map[string]string{"more_test.go": tests}, touched: "testdata/README.md"},
		{name: "a directory of test files", since: map[string]string{"web_test.go": tests, "testdata/README.md": "a"}, touched: "testdata/README.md"},
		{name: "a directory of data", since: map[string]string{"web.json": "{}"}, touched: "web.json"},
		{name: "a file for the tests' system beside test files", old: map[string]string{"web_test.go": tests}, since: map[string]string{"web_" + runtime.GOOS + ".go": routes}, touched: "web_" + runtime.GOOS + ".go", came: true},
		{name: "the first other file of a directory of test files that the map knows", own: true, old: map[string]string{"web_test.go": tests}, since: map[string]string{"routes.go": routes}, touched: "routes.go", came: true},
		{name: "the first file that is no program of its own", old: map[string]string{"gen.go": "//go:build ignore\n\npackage main\n"}, since: map[string]string{"routes.go": routes}, touched: "routes.go", came: true},
		{name: "the first file for the tests' system", old: map[string]string{"web_plan9.go": routes}, since: map[string]string{"routes.go": routes}, touched: "routes.go", came: true},
		{name: "a second file", old: map[string]string{"web.go": "package web\n"}, since: map[string]string{"routes.go": routes}, touched: "routes.go"},
		{name: "a second file beside one that a variant alone builds", old: map[string]string{"slow.go": "//go:build gate && slow\n\npackage web\n"}, since: map[string]string{"routes.go": routes}, touched: "routes.go"},
		{name: "a second file beside one that no variant builds", old: map[string]string{"fast.go": "//go:build gate && !slow\n\npackage web\n"}, since: map[string]string{"routes.go": routes}, touched: "routes.go"},
		{name: "a second file of a package that the map knows by its own tests", own: true, old: map[string]string{"web.go": "package web\n", "web_test.go": tests}, since: map[string]string{"routes.go": routes}, touched: "routes.go"},
		{name: "the first file beside generated code that no commit holds, which the test links", linked: true, since: map[string]string{"routes.go": routes}, touched: "routes.go"},
		{name: "a Go file among the test data, which is no test file of a package", since: map[string]string{"testdata/x_test.go": routes, "testdata/y.txt": "a"}, touched: "testdata/y.txt", came: true},
	}
	for _, c := range cases {
		for _, constraints := range []testimpact.Constraints{testimpact.ConstraintsGate, testimpact.ConstraintsAll} {
			t.Run(c.name+" with "+string(constraints), func(t *testing.T) {
				t.Parallel()
				cfg := fixtureConfig(t)
				cfg.Build.Constraints, cfg.Build.Tags = constraints, []string{"gate"}
				cfg.Variants = []testimpact.Variant{{Name: "slow", Tags: []string{"slow"}}}
				recs := []testimpact.Recorded{{Test: testimpact.Test{Package: "libs/core", Name: "TestLib", Passed: true}, Funcs: []string{"libs/core/core.go#F"}}}
				packages := map[string]testimpact.Package{"libs/core": {}}
				if c.linked {
					packages["libs/core"], packages["apps/web"] = testimpact.Package{Imports: []string{"apps/web"}}, testimpact.Package{}
				}
				if c.own {
					recs = append(recs, testimpact.Recorded{Test: testimpact.Test{Package: "apps/web", Name: "TestWeb", Passed: true}})
					packages["apps/web"] = testimpact.Package{}
				}
				in := testimpact.Input{
					Config: cfg, Map: testimpact.Build("c0", "libs/core", nil, recs, packages), Tests: map[string][]string{"libs/core": {"TestLib"}, "apps/web": {"TestWeb"}},
					Changes: []testimpact.Change{{Path: "apps/web/" + c.touched, Status: 'M'}}, Since: []testimpact.Change{{Path: "libs/core/core.go", Status: 'M'}},
				}
				old, updated := map[string]string{"libs/core/core.go": "package core\n\nfunc F() int { return 1 }\n"}, map[string]string{"libs/core/core.go": "package core\n\nfunc F() int { return 2 }\n"}
				for name, text := range c.old {
					old["apps/web/"+name], updated["apps/web/"+name] = text, text
				}
				for name, text := range c.since {
					updated["apps/web/"+name] = text
					in.Since = append(in.Since, testimpact.Change{Path: "apps/web/" + name, Status: 'A'})
				}
				in.Source = source{old: old, updated: updated}
				var got []string
				for _, pick := range selectPlan(t, in).Picks {
					if pick.Name == "TestLib" {
						got = append(got, pick.Reason)
					}
				}
				var want []string
				if dir := path.Dir("apps/web/" + c.touched); c.came {
					want = []string{"its record is older than the code it runs (executed libs/core/core.go F, which changed, since the map's commit), and the change touches apps/web/" + c.touched + " in " + dir + ", a package that came after the map's commit"}
				}
				if !slices.Equal(got, want) {
					t.Errorf("TestLib picked for %q, want %q", got, want)
				}
			})
		}
	}
}

// Without attribution a plan is written as it was before attribution came:
// the first reason of each pick and the count of the others.
func TestAPlanWithoutAttributionCarriesTheFirstReasonAlone(t *testing.T) {
	t.Parallel()
	plan := testimpact.Plan{
		Module: "e2e", MapCommit: "c0", Mode: testimpact.ModePicked,
		Picks: []testimpact.Pick{
			{Package: "e2e/a", Name: "TestOne", Reason: "a", More: 1, Millis: 5, All: []int{0, 1}},
			{Package: "e2e/a", Name: "TestTwo", Reason: "c", All: []int{2}, Stale: []int{1}},
		},
		PickReasons: []string{"a", "b", "c"},
	}
	plan.DropAttribution()
	got, err := json.Marshal(plan.Picks)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	const want = `[{"Package":"e2e/a","Name":"TestOne","Reason":"a","More":1,"Millis":5},{"Package":"e2e/a","Name":"TestTwo","Reason":"c","More":0,"Millis":0}]`
	if string(got) != want || plan.PickReasons != nil {
		t.Errorf("picks %s and reasons %q, want %s and none", got, plan.PickReasons, want)
	}
}

func TestThePrintedPlanIsUnchangedByAttribution(t *testing.T) {
	t.Parallel()
	plan := testimpact.Plan{
		Module: "e2e", MapCommit: "c0", Mode: testimpact.ModePicked, Changed: 2, Tests: 9, Millis: 9000, PickedMillis: 2000,
		Picks: []testimpact.Pick{
			{Package: "e2e/a", Name: "TestOne", Reason: "executed x.go F, which changed", More: 1, All: []int{0, 1}},
			{Package: "e2e/a", Name: "TestTwo", Reason: "its record is older than the code it runs (y, since the map's commit), and the change touches x.go in libs/x, a package that came after the map's commit", All: []int{2}, Stale: []int{3}},
		},
		PickReasons: []string{
			"executed x.go F, which changed", "executed x.go G, which changed",
			"its record is older than the code it runs (y, since the map's commit), and the change touches x.go in libs/x, a package that came after the map's commit", "y",
		},
	}
	var out bytes.Buffer
	plan.Print(&out)
	const want = "testimpact: e2e: map of c0, 2 changed files since\n" +
		"testimpact: e2e: 2 of 9 tests run (2 s of 9 s as recorded, each test in a process of its own)\n" +
		"  e2e/a\n" +
		"    TestOne: executed x.go F, which changed (and 1 more reasons)\n" +
		"    TestTwo: its record is older than the code it runs (y, since the map's commit), and the change touches x.go in libs/x, a package that came after the map's commit\n"
	if out.String() != want {
		t.Errorf("printed:\n%s\nwant:\n%s", out.String(), want)
	}
}

// A change to a real function reaches exactly the test a map says executed
// it: the module's own select.go stands for a file of the example
// repository's module tools, and the tests of this file for that module's
// tests.
func TestAChangeToARealFunctionPicksTheTestThatExecutedIt(t *testing.T) {
	t.Parallel()
	src, err := os.ReadFile("select.go")
	if err != nil {
		t.Fatalf("read select.go: %v", err)
	}
	const file = "tools/selector/select.go"
	const signature = "func contains(values []string, value string) bool {"
	if !bytes.Contains(src, []byte(signature)) {
		t.Fatalf("select.go no longer declares %q; name another real function here", signature)
	}
	own, err := os.ReadFile("select_test.go")
	if err != nil {
		t.Fatalf("read this test file: %v", err)
	}
	names := testimpact.TestsOf(own)
	const executes, other = "TestAChangeToARealFunctionPicksTheTestThatExecutedIt", "TestATestRunsOnlyForAReasonThatNamesIt"
	if !slices.Contains(names, executes) || !slices.Contains(names, other) {
		t.Fatalf("TestsOf(select_test.go) = %q, want %s and %s among them", names, executes, other)
	}
	m := testimpact.Build("c0", "tools", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "tools/selector", Name: executes, Passed: true}, Funcs: []string{file + "#contains"}},
		{Test: testimpact.Test{Package: "tools/selector", Name: other, Passed: true}, Funcs: []string{file + "#sortedKeys"}},
	}, nil)
	edited := bytes.Replace(src, []byte(signature), []byte(signature+"\n\t_ = value"), 1)
	plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t),
		Map: m, Tests: map[string][]string{"tools/selector": {executes, other}},
		Source:  source{old: map[string]string{file: string(src)}, updated: map[string]string{file: string(edited)}},
		Changes: []testimpact.Change{{Path: file, Status: 'M'}},
	})
	if plan.Mode != testimpact.ModePicked || len(plan.Picks) != 1 || plan.Picks[0].Name != executes {
		t.Errorf("plan = %s %+v, want %s alone picked", plan.Mode, plan.Picks, executes)
	}
	if want := "executed " + file + " contains, which changed"; len(plan.Picks) == 1 && plan.Picks[0].Reason != want {
		t.Errorf("reason = %q, want %q", plan.Picks[0].Reason, want)
	}
}
