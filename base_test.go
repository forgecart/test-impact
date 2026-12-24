// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// TestOnlyTheChangeFromItsBaseIsJudged holds the three commits of a
// selection apart: the map's, the change's base and the tree under test.
// The files that landed between the map and the base (Since) are no part
// of the change; they mark the records that are older than their code.
func TestOnlyTheChangeFromItsBaseIsJudged(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	const decide = "package gate\n\nimport \"example.com/repo/libs/host/api\"\n\nfunc Decide() int { return api.Limit + 1 }\n\nfunc Never() {}\n"
	cases := []struct {
		name string
		// since are the files that landed between the map and the base,
		// change those of the change; each with its body in the tree under
		// test and its status as from the map's commit.
		since, change map[string]string
		status        map[string]byte
		wantMode      string
		want          []string
		wantUnreached []string
	}{
		{
			name:     "a workflow changed only before the base runs no test by itself",
			since:    map[string]string{".github/workflows/ci.yml": "on: push"},
			change:   map[string]string{"libs/host/gate/decider.go": decide},
			wantMode: testimpact.ModePicked,
			want:     []string{"e2e/host TestHold"},
		},
		{
			name:     "a workflow the change itself touches runs every test",
			change:   map[string]string{".github/workflows/ci.yml": "on: push", "libs/host/gate/decider.go": decide},
			wantMode: testimpact.ModeFull,
		},
		{
			name:     "a module file changed only before the base runs no test by itself",
			since:    map[string]string{"libs/host/go.mod": "module m"},
			change:   map[string]string{"libs/host/gate/decider.go": decide},
			wantMode: testimpact.ModePicked,
			want:     []string{"e2e/host TestHold"},
		},
		{
			// TestTask's binary links libs/host/gate through apps/boot, and its
			// record, older than the board, does not reach Decide: it is
			// trusted as it stands.
			name:     "a test whose record is older than its code does not run for a change its record does not reach in a package its binary links",
			since:    map[string]string{"libs/team/board/board.go": "package board\n\nimport hostapi \"example.com/repo/libs/host/api\"\n\nfunc Board(h hostapi.Hold) int { return h.ID + 1 }\n"},
			change:   map[string]string{"libs/host/gate/decider.go": decide},
			wantMode: testimpact.ModePicked,
			want:     []string{"e2e/host TestHold"},
		},
		{
			name:          "a file of a package an older record's binary links that no record reaches stays unreached",
			since:         map[string]string{"libs/team/board/board.go": "package board\n\nimport hostapi \"example.com/repo/libs/host/api\"\n\nfunc Board(h hostapi.Hold) int { return h.ID + 1 }\n"},
			change:        map[string]string{"libs/host/gate/decider.go": "package gate\n\nimport \"example.com/repo/libs/host/api\"\n\nfunc Decide() int { return api.Limit }\n\nfunc Never() { println() }\n"},
			wantMode:      testimpact.ModeEmpty,
			wantUnreached: []string{"libs/host/gate/decider.go"},
		},
		{
			name:          "a test whose record is older than its code does not run for a change no binary links",
			since:         map[string]string{"libs/team/board/board.go": "package board\n\nimport hostapi \"example.com/repo/libs/host/api\"\n\nfunc Board(h hostapi.Hold) int { return h.ID + 1 }\n"},
			change:        map[string]string{"docs/notes.md": "another plan"},
			wantMode:      testimpact.ModeEmpty,
			wantUnreached: []string{"docs/notes.md"},
		},
		{
			name: "code of a package that came after the map counts as reached",
			since: map[string]string{
				"libs/team/board/board.go": "package board\n\nimport (\n\tholdapi \"example.com/repo/libs/host/api\"\n\t\"example.com/repo/libs/fresh\"\n)\n\nfunc Board(h hostapi.Hold) int { return h.ID + fresh.One() }\n",
				"libs/fresh/doc.go":        "// Package fresh is new.\npackage fresh\n",
			},
			change:   map[string]string{"libs/fresh/fresh.go": "package fresh\n\nfunc One() int { return 2 }\n"},
			status:   map[string]byte{"libs/fresh/doc.go": 'A', "libs/fresh/fresh.go": 'A'},
			wantMode: testimpact.ModePicked,
			want:     []string{"e2e/host TestHold", "e2e/team TestBoot", "e2e/team TestTask"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests, tree := fixture()
			updated := map[string]string{}
			for file, body := range tree {
				updated[file] = body
			}
			changes := func(files map[string]string) []testimpact.Change {
				var list []testimpact.Change
				for file, body := range files {
					updated[file] = body
					status := byte('M')
					if s, ok := c.status[file]; ok {
						status = s
					}
					list = append(list, testimpact.Change{Path: file, Status: status})
				}
				return list
			}
			in := testimpact.Input{Config: cfg, Map: m, Tests: tests, Since: changes(c.since), Changes: changes(c.change)}
			in.Source = source{old: tree, updated: updated}
			plan := selectPlan(t, in)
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
			if !slices.Equal(plan.Unreached, c.wantUnreached) {
				t.Errorf("unreached = %q, want %q", plan.Unreached, c.wantUnreached)
			}
		})
	}
}

// baseSource is three trees held in memory: the map's commit (old), the
// change's base and the tree under test (updated).
type baseSource struct {
	source
	base map[string]string
}

// Base reads the change's base (testimpact.BaseSource).
func (s baseSource) Base(file string) []byte { return content(s.base, file) }

// A file that changed both before the change's base (a landing) and in the
// change itself is judged by what the change did to it. What only the
// landing changed there is no part of the change: it marks the records
// older than their code, as the landing's change to any other file does.
// What the change touched is judged from the map's commit, and picks as
// before: a function both changed reaches its tests. Where what the change
// did cannot be told (the base holds no such file, or holds one that does
// not parse, or the change makes a name of the file mean something else),
// the file is judged from the map's commit as a whole.
func TestWhatLandedBeforeTheBaseInAFileTheChangeTouchesIsNoPartOfTheChange(t *testing.T) {
	t.Parallel()
	const (
		file  = "e2e/support/git.go"
		tests = "e2e/flows/flows_test.go"
		// at is the file as the map's commit has it.
		at = "package support\n\nimport \"strings\"\n\ntype shell struct {\n\tdir string\n}\n\nfunc init() { register(\"git\") }\n\n" +
			"func (g shell) Run(args ...string) string { return g.dir + strings.Join(args, \" \") }\n\n" +
			"func Message(msg string) string { return \"git commit -m \" + msg }\n\n" +
			"func Other() int { return 1 }\n\nfunc register(string) {}\n"
		testsAt = "package flows\n\nimport \"testing\"\n\nfunc TestRun(t *testing.T) { t.Log(1) }\n\nfunc TestMessage(t *testing.T) { t.Log(1) }\n\n" +
			"func TestBoth(t *testing.T) {}\n\nfunc TestOther(t *testing.T) {}\n"
	)
	// edit makes the edits of pairs, each an old text and its new one, in
	// order.
	edit := func(text string, pairs ...string) string {
		for at := 0; at < len(pairs); at += 2 {
			if !strings.Contains(text, pairs[at]) {
				t.Fatalf("%q is not in the text it edits", pairs[at])
			}
			text = strings.Replace(text, pairs[at], pairs[at+1], 1)
		}
		return text
	}
	// landRun is the landing's edit of shell.Run, ownMessage the change's
	// of Message.
	landRun := []string{"g.dir + strings", "g.dir + \"/\" + strings"}
	ownMessage := []string{"\"git commit -m \"", "\"git commit --allow-empty -m \""}
	m := testimpact.Build("c0", "e2e", []string{file + "#register"}, []testimpact.Recorded{
		passedTest("e2e/flows", "TestRun", 10, []string{file + "#init", file + "#shell.Run"}),
		passedTest("e2e/flows", "TestMessage", 10, []string{file + "#init", file + "#Message"}),
		passedTest("e2e/flows", "TestBoth", 10, []string{file + "#init", file + "#shell.Run", file + "#Message"}),
		passedTest("e2e/flows", "TestOther", 10, []string{file + "#init", file + "#Other"}),
	}, map[string]testimpact.Package{"e2e/support": {}, "e2e/flows": {Imports: []string{"e2e/support"}}})
	const (
		message = "executed " + file + " Message, which changed"
		run     = "executed " + file + " shell.Run, which changed"
	)
	landed := edit(at, landRun...)
	noinline := edit(at, "func Other", "//go:noinline\nfunc Other")
	cases := []struct {
		name string
		// base and head are the files as the change's base and the tree
		// under test have them, where they differ from the map's commit;
		// gone are those the base does not hold.
		base, head map[string]string
		gone       []string
		// since and change are the files that differ between the map's
		// commit and the base, and those of the change, each with its
		// status as from the map's commit.
		since, change []testimpact.Change
		want          []string
		// reasons are the reasons of a pick, by test, where they matter;
		// note is the plan's note of what landed in the file.
		reasons map[string][]string
		note    string
	}{
		{
			name:    "a function only the landing changed",
			base:    map[string]string{file: landed},
			head:    map[string]string{file: edit(landed, ownMessage...)},
			since:   []testimpact.Change{{Path: file, Status: 'M'}},
			change:  []testimpact.Change{{Path: file, Status: 'M'}},
			want:    []string{"e2e/flows TestBoth", "e2e/flows TestMessage"},
			reasons: map[string][]string{"e2e/flows TestBoth": {message}, "e2e/flows TestMessage": {message}},
			note:    file + " changed before the change's base too: what the change left as the base has it (shell.Run) landed there, and only marks the records older than their code",
		},
		{
			name:   "a function only the landing removed",
			base:   map[string]string{file: edit(at, "func Other() int { return 1 }\n\n", "")},
			head:   map[string]string{file: edit(at, "func Other() int { return 1 }\n\n", "", ownMessage[0], ownMessage[1])},
			since:  []testimpact.Change{{Path: file, Status: 'M'}},
			change: []testimpact.Change{{Path: file, Status: 'M'}},
			want:   []string{"e2e/flows TestBoth", "e2e/flows TestMessage"},
			note:   file + " changed before the change's base too: what the change left as the base has it (Other) landed there, and only marks the records older than their code",
		},
		{
			// A package new to the file brings its initialisation into every
			// process that links the file's package: the landing's import.
			name: "an import only the landing added",
			base: map[string]string{file: edit(at, "import \"strings\"\n", "import (\n\t\"os\"\n\t\"strings\"\n)\n", "g.dir + strings", "os.Getenv(g.dir) + strings")},
			head: map[string]string{file: edit(at, "import \"strings\"\n", "import (\n\t\"os\"\n\t\"strings\"\n)\n", "g.dir + strings", "os.Getenv(g.dir) + strings",
				ownMessage[0], ownMessage[1])},
			since:  []testimpact.Change{{Path: file, Status: 'M'}},
			change: []testimpact.Change{{Path: file, Status: 'M'}},
			want:   []string{"e2e/flows TestBoth", "e2e/flows TestMessage"},
			note:   file + " changed before the change's base too: what the change left as the base has it (import \"os\", shell.Run) landed there, and only marks the records older than their code",
		},
		{
			name:   "a //go: directive only the landing brought",
			base:   map[string]string{file: noinline},
			head:   map[string]string{file: edit(noinline, ownMessage...)},
			since:  []testimpact.Change{{Path: file, Status: 'M'}},
			change: []testimpact.Change{{Path: file, Status: 'M'}},
			want:   []string{"e2e/flows TestBoth", "e2e/flows TestMessage"},
			note:   file + " changed before the change's base too: what the change left as the base has it (its //go: directives) landed there, and only marks the records older than their code",
		},
		{
			name:   "a //go: directive the landing brought and the change moved to another function",
			base:   map[string]string{file: noinline},
			head:   map[string]string{file: edit(noinline, "//go:noinline\n", "", "func Message", "//go:noinline\nfunc Message")},
			since:  []testimpact.Change{{Path: file, Status: 'M'}},
			change: []testimpact.Change{{Path: file, Status: 'M'}},
			want:   []string{"e2e/flows TestBoth", "e2e/flows TestMessage", "e2e/flows TestOther", "e2e/flows TestRun"},
		},
		{
			name:   "an old build constraint only the landing brought",
			base:   map[string]string{file: "// +build linux\n\n" + at},
			head:   map[string]string{file: "// +build linux\n\n" + edit(at, ownMessage...)},
			since:  []testimpact.Change{{Path: file, Status: 'M'}},
			change: []testimpact.Change{{Path: file, Status: 'M'}},
			want:   []string{"e2e/flows TestBoth", "e2e/flows TestMessage"},
			note:   file + " changed before the change's base too: what the change left as the base has it (its build constraints) landed there, and only marks the records older than their code",
		},
		{
			name:   "an old build constraint the landing brought and the change changed",
			base:   map[string]string{file: "// +build linux\n\n" + at},
			head:   map[string]string{file: "// +build !windows\n\n" + at},
			since:  []testimpact.Change{{Path: file, Status: 'M'}},
			change: []testimpact.Change{{Path: file, Status: 'M'}},
			want:   []string{"e2e/flows TestBoth", "e2e/flows TestMessage", "e2e/flows TestOther", "e2e/flows TestRun"},
		},
		{
			name:    "a function both the landing and the change changed",
			base:    map[string]string{file: landed},
			head:    map[string]string{file: edit(landed, append(slices.Clone(ownMessage), "strings.Join(args, \" \")", "strings.Join(args, \",\")")...)},
			since:   []testimpact.Change{{Path: file, Status: 'M'}},
			change:  []testimpact.Change{{Path: file, Status: 'M'}},
			want:    []string{"e2e/flows TestBoth", "e2e/flows TestMessage", "e2e/flows TestRun"},
			reasons: map[string][]string{"e2e/flows TestRun": {run}},
		},
		{
			// The methods of shell name it: the landing's field reaches
			// them by the rule of changed declarations, the change does not.
			name:   "a type only the landing changed",
			base:   map[string]string{file: edit(at, "\tdir string\n", "\tdir string\n\tenv []string\n")},
			head:   map[string]string{file: edit(at, "\tdir string\n", "\tdir string\n\tenv []string\n", ownMessage[0], ownMessage[1])},
			since:  []testimpact.Change{{Path: file, Status: 'M'}},
			change: []testimpact.Change{{Path: file, Status: 'M'}},
			want:   []string{"e2e/flows TestBoth", "e2e/flows TestMessage"},
			note:   file + " changed before the change's base too: what the change left as the base has it (shell) landed there, and only marks the records older than their code",
		},
		{
			// Every process that links the package runs an init function:
			// the landing's reaches every test, the change's edit does not.
			name:   "an init function only the landing changed",
			base:   map[string]string{file: edit(at, "register(\"git\")", "register(\"pod\")")},
			head:   map[string]string{file: edit(at, "register(\"git\")", "register(\"pod\")", ownMessage[0], ownMessage[1])},
			since:  []testimpact.Change{{Path: file, Status: 'M'}},
			change: []testimpact.Change{{Path: file, Status: 'M'}},
			want:   []string{"e2e/flows TestBoth", "e2e/flows TestMessage"},
			note:   file + " changed before the change's base too: what the change left as the base has it (init) landed there, and only marks the records older than their code",
		},
		{
			// e2e/fresh came after the map's commit, and the change adds a
			// file to it: every test whose record is older than its code
			// runs for it, TestRun among them for what landed in the file.
			name: "what only the landing changed still marks the records older than their code",
			base: map[string]string{file: landed, "e2e/fresh/doc.go": "// Package fresh is new.\npackage fresh\n"},
			head: map[string]string{
				file: edit(landed, ownMessage...), "e2e/fresh/doc.go": "// Package fresh is new.\npackage fresh\n", "e2e/fresh/fresh.go": "package fresh\n\nfunc One() int { return 1 }\n",
			},
			since:  []testimpact.Change{{Path: file, Status: 'M'}, {Path: "e2e/fresh/doc.go", Status: 'A'}},
			change: []testimpact.Change{{Path: file, Status: 'M'}, {Path: "e2e/fresh/fresh.go", Status: 'A'}},
			want:   []string{"e2e/flows TestBoth", "e2e/flows TestMessage", "e2e/flows TestRun"},
			reasons: map[string][]string{
				"e2e/flows TestRun": {"its record is older than the code it runs (" + run + ", since the map's commit), and the change touches e2e/fresh/fresh.go in e2e/fresh, a package that came after the map's commit"},
			},
			note: file + " changed before the change's base too: what the change left as the base has it (shell.Run) landed there, and only marks the records older than their code",
		},
		{
			name:   "a test function only the landing changed, in a test file the change touches too",
			base:   map[string]string{tests: edit(testsAt, "TestRun(t *testing.T) { t.Log(1) }", "TestRun(t *testing.T) { t.Log(2) }")},
			head:   map[string]string{tests: edit(testsAt, "TestRun(t *testing.T) { t.Log(1) }", "TestRun(t *testing.T) { t.Log(2) }", "TestMessage(t *testing.T) { t.Log(1) }", "TestMessage(t *testing.T) { t.Log(2) }")},
			since:  []testimpact.Change{{Path: tests, Status: 'M'}},
			change: []testimpact.Change{{Path: tests, Status: 'M'}},
			want:   []string{"e2e/flows TestMessage"},
		},
		{
			// The change brings back what the landing took away, Other among
			// it: every test whose record is older than its code runs.
			name:   "a base that does not hold the file",
			gone:   []string{file},
			head:   map[string]string{file: edit(landed, ownMessage...)},
			since:  []testimpact.Change{{Path: file, Status: 'D'}},
			change: []testimpact.Change{{Path: file, Status: 'M'}},
			want:   []string{"e2e/flows TestBoth", "e2e/flows TestMessage", "e2e/flows TestOther", "e2e/flows TestRun"},
		},
		{
			name:   "a base that does not parse",
			base:   map[string]string{file: "package support\n\nfunc {"},
			head:   map[string]string{file: edit(landed, ownMessage...)},
			since:  []testimpact.Change{{Path: file, Status: 'M'}},
			change: []testimpact.Change{{Path: file, Status: 'M'}},
			want:   []string{"e2e/flows TestBoth", "e2e/flows TestMessage", "e2e/flows TestRun"},
		},
		{
			// The landing brought a dot import that shell.Run names Base
			// of; the change takes it away and declares a Base of its own,
			// which shell.Run, as written at the base, now calls. That the
			// import is gone takes back what landed: every record is older
			// than that.
			name:   "a change that takes away an import a landing brought, whose name a function still names",
			base:   map[string]string{file: edit(at, "import \"strings\"\n", "import (\n\t. \"path\"\n\t\"strings\"\n)\n", "g.dir + strings", "Base(g.dir) + strings")},
			head:   map[string]string{file: edit(at, "g.dir + strings", "Base(g.dir) + strings") + "\nfunc Base(dir string) string { return dir }\n"},
			since:  []testimpact.Change{{Path: file, Status: 'M'}},
			change: []testimpact.Change{{Path: file, Status: 'M'}},
			want:   []string{"e2e/flows TestBoth", "e2e/flows TestMessage", "e2e/flows TestOther", "e2e/flows TestRun"},
		},
		{
			// A dot import may give any name of the file another meaning:
			// every function of it counts, as from the map's commit.
			name:   "a change that makes a name of the file mean something else",
			base:   map[string]string{file: landed},
			head:   map[string]string{file: edit(landed, "import \"strings\"\n", "import (\n\t. \"path\"\n\t\"strings\"\n)\n", "\" + msg", "\" + Base(msg)")},
			since:  []testimpact.Change{{Path: file, Status: 'M'}},
			change: []testimpact.Change{{Path: file, Status: 'M'}},
			want:   []string{"e2e/flows TestBoth", "e2e/flows TestMessage", "e2e/flows TestOther", "e2e/flows TestRun"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old := map[string]string{file: at, tests: testsAt}
			base, updated := maps.Clone(old), maps.Clone(old)
			maps.Copy(base, c.base)
			for _, gone := range c.gone {
				delete(base, gone)
			}
			maps.Copy(updated, c.head)
			in := testimpact.Input{
				Config: fixtureConfig(t), Map: m, Tests: map[string][]string{"e2e/flows": {"TestBoth", "TestMessage", "TestOther", "TestRun"}},
				Source: baseSource{source: source{old: old, updated: updated}, base: base}, Since: c.since, Changes: c.change, Blocks: true,
			}
			plan := selectPlan(t, in)
			got := attributed(t, plan)
			if ids := slices.Sorted(maps.Keys(got)); !slices.Equal(ids, c.want) {
				t.Errorf("picked %q, want %q", ids, c.want)
			}
			for id, want := range c.reasons {
				if all := got[id][0]; !slices.Equal(all, want) {
					t.Errorf("%s: reasons %q, want %q", id, all, want)
				}
			}
			var notes []string
			for _, note := range plan.Notes {
				if strings.HasPrefix(note, file+" changed before") {
					notes = append(notes, note)
				}
			}
			if want := []string{c.note}; (c.note == "" && len(notes) > 0) || (c.note != "" && !slices.Equal(notes, want)) {
				t.Errorf("notes %q, want %q", notes, c.note)
			}
		})
	}
}
