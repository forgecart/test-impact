// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// commandDesk is a registry of commands: init functions register them, Open
// puts each under its name as the program starts, Names lists them, and one
// runs only for a caller that names it.
const commandDesk = `package desk

import (
	"fmt"
	"slices"
	"sync"
)

type Command struct {
	Name string
	Run  func() int
}

var commands struct {
	mu   sync.Mutex
	list []Command
}

func Register(c Command) {
	commands.mu.Lock()
	defer commands.mu.Unlock()
	commands.list = append(commands.list, c)
}

func all() []Command {
	commands.mu.Lock()
	defer commands.mu.Unlock()
	return slices.Clone(commands.list)
}

func Open() (map[string]Command, error) {
	table := map[string]Command{}
	for _, c := range all() {
		if _, taken := table[c.Name]; taken || c.Run == nil {
			return nil, fmt.Errorf("the command %s is registered twice, or runs nothing", c.Name)
		}
		table[c.Name] = c
	}
	return table, nil
}

func Names() []string {
	var names []string
	for _, c := range all() {
		names = append(names, c.Name)
	}
	slices.Sort(names)
	return names
}
`

const commandConfig = `registries:
  - package: libs/desk
    var: commands
    writers: [Register]
    readers: [libs/desk/desk.go#all, libs/desk/desk.go#Open]
    acts: on-call
    enumerators: [libs/desk/desk.go#Names]
    why: "a command runs only for a caller that names it"
github: {trunk: main, mapWorkflow: .github/workflows/map.yml, gateWorkflow: .github/workflows/ci.yml}
trust: {mode: on, ladders: {registration: [readers+probe, readers, on-call]}}
`

// commandModule is a module of a shop whose tests ask the desk for commands by
// their names, but for one that lists them, one that runs each of them, and
// one whose own code opens the desk. Five tests of each package that asks take
// part, so that the few cheapest that show that the program starts are not
// all of them.
func commandModule() map[string]string {
	files := reachedModule(commandConfig)
	imports := libsImport("desk") + "\t_" + libsImport("orders")[len("\t"):]
	asks := func(pkg string) string {
		body := "package " + pkg + "\n\nimport (\n" + imports + "\t\"testing\"\n)\n\nfunc ask(t *testing.T, name string) int {\n\ttable, err := desk.Serve()\n\tif err != nil {\n\t\tt.Fatal(err)\n\t}\n\treturn table(name)\n}\n"
		for at := range 5 {
			body += fmt.Sprintf("\nfunc TestAsk%d(t *testing.T) {\n\tif got := ask(t, \"order\"); got != 1 {\n\t\tt.Fatal(got)\n\t}\n}\n", at)
		}
		return body
	}
	maps.Copy(files, map[string]string{
		"libs/desk/desk.go": commandDesk,
		// Serve is what a program does with the desk: it asks for one command.
		"libs/desk/serve.go":     "package desk\n\nfunc Serve() (func(name string) int, error) {\n\ttable, err := Open()\n\treturn func(name string) int { return table[name].Run() }, err\n}\n",
		"libs/orders/orders.go":  "package orders\n\nimport \"" + fixturePrefix + "libs/desk\"\n\nfunc init() { desk.Register(desk.Command{Name: \"order\", Run: order}) }\n\nfunc order() int { return 1 }\n",
		"libs/orders/total.go":   "package orders\n\nimport \"" + fixturePrefix + "libs/desk\"\n\nfunc init() { desk.Register(desk.Command{Name: \"total\", Run: total}) }\n\nfunc total() int { return 2 }\n",
		"libs/shop/shop_test.go": asks("shop"),
		"libs/till/till_test.go": asks("till"),
		"libs/till/list_test.go": calls("till", "\t\"strings\"\n"+libsImport("desk"), "TestList", "strings.Join(desk.Names(), \" \")", "\"order total\""),
		"libs/till/open_test.go": "package till\n\nimport (\n" + libsImport("desk") + "\t\"testing\"\n)\n\nfunc size() int {\n\ttable, _ := desk.Open()\n\treturn len(table)\n}\n\nfunc TestOpen(t *testing.T) {\n\tif size() > 2 {\n\t\tt.Fatal(size())\n\t}\n}\n",
		"libs/walk/walk.go":      "package walk\n\nimport \"" + fixturePrefix + "libs/desk\"\n\n// Lowest asks for each command and returns the least that one answers.\nfunc Lowest() int {\n\tleast := 9\n\ttable, _ := desk.Open()\n\tfor _, name := range desk.Names() {\n\t\tleast = min(least, table[name].Run())\n\t}\n\treturn least\n}\n",
		"libs/walk/walk_test.go": calls("walk", "\t_"+libsImport("orders")[len("\t"):], "TestEach", "Lowest()", "1"),
	})
	return files
}

// A new command reaches the tests that go through the commands, and of the
// others a few that show that a program still starts. Each plan at
// registration=on-call is held against the go command: a test that the change
// breaks is picked or, where the program does not start any more, another one
// of its binary that breaks alike.
func TestANewCommandRunsNoTestThatAsksForAnother(t *testing.T) {
	t.Parallel()
	w := newRealWorkspace(t, commandModule())
	base := w.git("rev-parse", "HEAD")
	before, recorded := w.results(), w.record()
	if len(before) != 13 || slices.Contains(slices.Collect(maps.Values(before)), "fail") {
		t.Fatalf("the tests end so before any change: %v", before)
	}
	levels := filepath.Join(w.dir, "levels.json")
	if err := os.WriteFile(levels, []byte(`{"format": 1, "module": "libs", "mapCommit": "`+base+`", "levels": {"libs": {"registration": {"level": "on-call"}}}}`), 0o600); err != nil {
		t.Fatalf("write the levels: %v", err)
	}
	registers := func(pkg, name, run string) string {
		return "package " + pkg + "\n\nimport \"" + fixturePrefix + "libs/desk\"\n\nfunc init() { desk.Register(desk.Command{Name: \"" + name + "\", Run: " + run + "}) }\n"
	}
	looks := []string{"libs/till TestList", "libs/till TestOpen", "libs/walk TestEach"}
	var asks []string
	for _, pkg := range []string{"shop", "till"} {
		for at := range 5 {
			asks = append(asks, fmt.Sprintf("libs/%s TestAsk%d", pkg, at))
		}
	}
	for _, c := range []struct {
		name   string
		change map[string]string
		// breaks are the tests that the change breaks, and alike says that
		// they fail as the program starts; picks is the most that the plan
		// may pick.
		breaks []string
		alike  bool
		picks  int
	}{
		{"a new command", map[string]string{"libs/orders/refund.go": registers("orders", "refund", "refund") + "\nfunc refund() int { return 3 }\n"}, []string{"libs/till TestList", "libs/till TestOpen"}, false, 9},
		{"a new command that answers less than any other", map[string]string{"libs/orders/refund.go": registers("orders", "refund", "refund") + "\nfunc refund() int { return 0 }\n"}, looks, false, 9},
		{"a second command of an init function", map[string]string{"libs/orders/total.go": "package orders\n\nimport \"" + fixturePrefix + "libs/desk\"\n\nfunc init() {\n\tdesk.Register(desk.Command{Name: \"total\", Run: total})\n\tdesk.Register(desk.Command{Name: \"refund\", Run: total})\n}\n\nfunc total() int { return 2 }\n"}, []string{"libs/till TestList", "libs/till TestOpen"}, false, 9},
		{"a package that nothing linked brings one", map[string]string{"libs/extra/extra.go": registers("extra", "extra", "func() int { return 0 }"), "libs/orders/orders.go": "package orders\n\nimport (\n\t\"" + fixturePrefix + "libs/desk\"\n\t_ \"" + fixturePrefix + "libs/extra\"\n)\n\nfunc init() { desk.Register(desk.Command{Name: \"order\", Run: order}) }\n\nfunc order() int { return 1 }\n"}, looks, false, 9},
		{"a new command whose name is taken", map[string]string{"libs/orders/again.go": registers("orders", "order", "total")}, slices.Concat(asks, looks[:1], looks[2:]), true, 9},
		{"a new command that runs nothing", map[string]string{"libs/orders/none.go": registers("orders", "none", "nil")}, slices.Concat(asks, looks[:1], looks[2:]), true, 9},
		{"a command that answers something else", map[string]string{"libs/orders/orders.go": "package orders\n\nimport \"" + fixturePrefix + "libs/desk\"\n\nfunc init() { desk.Register(desk.Command{Name: \"order\", Run: total}) }\n"}, slices.Concat(asks, looks[2:]), false, 13},
		{"a command that goes", map[string]string{"libs/orders/total.go": ""}, []string{"libs/till TestList"}, false, 13},
	} {
		w.commit(c.change)
		var broke []string
		for test, ended := range w.results() {
			if ended == "fail" {
				broke = append(broke, test)
			}
		}
		slices.Sort(broke)
		if want := slices.Sorted(slices.Values(c.breaks)); !slices.Equal(broke, want) {
			t.Errorf("%s: the change breaks %q, want %q", c.name, broke, want)
		}
		plan := w.plan(recorded, base, "-levels", levels)
		if plan.Mode != testimpact.ModePicked || plan.Levels == nil || plan.Levels.Effective[testimpact.RuleRegistration] != "on-call" {
			t.Fatalf("%s: a plan %s at %+v, want one that picks tests at registration=on-call", c.name, plan.Mode, plan.Levels)
		}
		var picks []string
		for _, pick := range plan.Picks {
			picks = append(picks, pick.Package+" "+pick.Name)
		}
		if len(picks) > c.picks {
			t.Errorf("%s: the plan picks %q, want no more than %d", c.name, picks, c.picks)
		}
		for _, test := range broke {
			pkg, _, _ := strings.Cut(test, " ")
			shown := slices.ContainsFunc(picks, func(pick string) bool {
				return pick == test || c.alike && strings.HasPrefix(pick, pkg+" ") && slices.Contains(broke, pick)
			})
			if !shown {
				t.Errorf("%s: the change breaks %s, and the plan picks %q", c.name, test, picks)
			}
		}
		if wide := w.picks(recorded, base); len(wide) < len(picks) || len(wide) != 13 {
			t.Errorf("%s: at the widest levels the plan picks %q, want every test", c.name, wide)
		}
		w.git("reset", "-q", "--hard", base)
	}
}
