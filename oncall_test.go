// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"maps"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The desk: libs/desk holds the commands that packages register from their
// init functions, and a command runs only for a caller that names it. Open
// puts each under its name as the program starts, and Names lists them.
const (
	commandFile  = "libs/desk/desk.go"
	commandAll   = commandFile + "#commandList.all"
	commandOpen  = commandFile + "#Open"
	commandNames = commandFile + "#Names"
)

const deskSource = `package desk

import (
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
)

// Command is what a caller asks the desk for by its name.
type Command struct {
	Name string
	Run  func() int
}

type entry struct {
	Command
	file string
}

type commandList struct {
	mu        sync.Mutex
	entries   []entry
	greetings []string
}

var commands commandList

func Register(c Command) { commands.add(c, callerFile()) }

func (l *commandList) add(c Command, file string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, entry{Command: c, file: file})
}

func callerFile() string {
	_, file, _, ok := runtime.Caller(2)
	if !ok {
		return ""
	}
	return filepath.Base(file)
}

func (l *commandList) all() []entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.entries)
}

func Open() (map[string]Command, error) {
	table := map[string]Command{}
	for _, e := range commands.all() {
		if _, taken := table[e.Name]; taken {
			return nil, fmt.Errorf("%s registers %s again", e.file, e.Name)
		}
		table[e.Name] = e.Command
	}
	return table, nil
}

func Names() []string {
	var names []string
	for _, e := range commands.all() {
		names = append(names, e.Name)
	}
	return names
}
`

// deskConfig is a config that lists the desk's registry, its entries acting on
// call.
func deskConfig(t *testing.T) *testimpact.Config {
	t.Helper()
	cfg := fixtureConfig(t)
	cfg.Registries = []testimpact.Registry{{
		Package: "libs/desk", Var: "commands", Writers: []string{"Register"}, Readers: []string{commandAll, commandOpen},
		OnCall: true, Enumerators: []string{commandNames}, Why: "a command runs only for a caller that names it",
	}}
	return cfg
}

// ordering is a file of the package libs/i that registers commands of the
// names given.
func ordering(names ...string) string {
	body := "package i\n\nimport \"example.com/repo/libs/desk\"\n\nfunc init() {\n"
	for _, name := range names {
		body += "\tdesk.Register(desk.Command{Name: \"" + name + "\", Run: answer})\n"
	}
	return body + "}\n"
}

// deskTree is the map's commit: libs/i registers the command order into the
// desk, beside another init function, which gives it its place among the
// packages that start. libs/apart does nothing at start, and libs/z does. Files
// of extra are added or replaced.
func deskTree(extra map[string]string) map[string]string {
	tree := map[string]string{
		commandFile:           deskSource,
		"libs/apart/apart.go": "package apart\n\nfunc Apart() int { return 1 }\n",
		"libs/i/i.go":         "package i\n\nfunc answer() int { return 1 }\n",
		"libs/i/k.go":         "package i\n\nfunc init() { println() }\n",
		"libs/i/w.go":         ordering("order"),
		"libs/z/z.go":         "package z\n\nfunc init() { println() }\n\nfunc Last() int { return 9 }\n",
	}
	maps.Copy(tree, extra)
	return tree
}

// deskMap holds the tests of three binaries. e2e/a and e2e/b link every package
// of deskTree, and each of their tests runs the init function of libs/i.
//
//	e2e/a TestCheap   5 ms: opens no desk
//	e2e/a TestOrder  20 ms: opens the desk, the cheapest of e2e/a that does
//	e2e/a TestTotal  30 ms: opens the desk
//	e2e/a TestNames  40 ms: lists the commands
//	e2e/b TestSame   10 ms: opens the desk, the cheapest of e2e/b
//	e2e/b TestOther  50 ms: opens the desk
//	e2e/c TestApart   1 ms: links libs/apart alone
func deskMap() *testimpact.Map {
	started := "libs/i/w.go#init"
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		passedTest("e2e/a", "TestCheap", 5, []string{started}),
		passedTest("e2e/a", "TestOrder", 20, []string{started, commandAll, commandOpen}),
		passedTest("e2e/a", "TestTotal", 30, []string{started, commandAll, commandOpen}),
		passedTest("e2e/a", "TestNames", 40, []string{started, commandAll, commandNames}),
		passedTest("e2e/b", "TestSame", 10, []string{started, commandAll, commandOpen}),
		passedTest("e2e/b", "TestOther", 50, []string{started, commandAll, commandOpen}),
		passedTest("e2e/c", "TestApart", 1, []string{"libs/apart/apart.go#Apart"}),
	}, nil)
	linked := []string{mp + "libs/apart", mp + "libs/desk", mp + "libs/i", mp + "libs/z", "fmt", "path/filepath", "runtime", "slices", "sync"}
	m.SetLinked(map[string][]string{"e2e/a": linked, "e2e/b": linked, "e2e/c": {mp + "libs/apart"}})
	return m
}

// deskInput is what differs between two trees over deskMap.
func deskInput(t *testing.T, old, updated map[string]string) testimpact.Input {
	t.Helper()
	m := deskMap()
	return testimpact.Input{Config: deskConfig(t), Map: m, Tests: testsOf(m), Source: source{old: old, updated: updated}, Changes: changesBetween(old, updated)}
}

// onCall is in at the level registration=on-call.
func onCall(in testimpact.Input) testimpact.Input {
	in.Levels = testimpact.Levels{}.With(testimpact.RuleRegistration, "on-call")
	return in
}

// plannedPicks plans in, which may pick no plan of every test, and returns its
// picks, sorted.
func plannedPicks(t *testing.T, in testimpact.Input) ([]string, testimpact.Plan) {
	t.Helper()
	plan := selectPlan(t, in)
	if plan.Mode == testimpact.ModeFull {
		t.Fatalf("a plan of every test: %q", plan.Full)
	}
	var got []string
	for _, pick := range plan.Picks {
		got = append(got, pick.Package+" "+pick.Name)
	}
	slices.Sort(got)
	return got, plan
}

var (
	// everyDesk are the tests whose binary links libs/i.
	everyDesk = []string{"e2e/a TestCheap", "e2e/a TestNames", "e2e/a TestOrder", "e2e/a TestTotal", "e2e/b TestOther", "e2e/b TestSame"}
	// readsDesk are those that executed a reader of the desk.
	readsDesk = []string{"e2e/a TestNames", "e2e/a TestOrder", "e2e/a TestTotal", "e2e/b TestOther", "e2e/b TestSame"}
	// newCommand are those that a new command reaches at registration=on-call:
	// the one that lists the commands, the cheapest of each binary, and the
	// cheapest of each that opens the desk.
	newCommand = []string{"e2e/a TestCheap", "e2e/a TestNames", "e2e/a TestOrder", "e2e/b TestSame"}
)

// registration=on-call: a new entry of a registry whose entries act on call
// reaches the tests that go through the entries, and one test of each binary
// for each way in which the program may fail as it starts, no longer every test
// that starts it. Each reason that only this level gives ends with its tag.
func TestANewEntryThatActsOnCallReachesWhoGoesThroughTheEntries(t *testing.T) {
	t.Parallel()
	first := map[string]string{"libs/f/f.go": "package f\n\nimport \"example.com/repo/libs/desk\"\n\nfunc init() { desk.Register(desk.Command{Name: \"first\"}) }\n",
		"libs/i/i.go": "package i\n\nimport _ \"example.com/repo/libs/f\"\n\nfunc answer() int { return 1 }\n"}
	dropped := []string{"e2e/a TestTotal", "e2e/b TestOther"}
	for _, k := range []knob{
		{name: "a new file that registers", in: deskInput(t, deskTree(nil), deskTree(map[string]string{"libs/i/v.go": ordering("total", "refund")})), dropped: dropped, controls: []string{"e2e/a TestCheap", "e2e/a TestNames"}},
		{name: "a statement that comes into an init function", in: deskInput(t, deskTree(nil), deskTree(map[string]string{"libs/i/w.go": ordering("refund", "order", "total")})), dropped: dropped, controls: []string{"e2e/a TestCheap", "e2e/a TestNames"}},
		{name: "a file of the registry's own package", in: deskInput(t, deskTree(map[string]string{"libs/desk/kinds.go": "package desk\n\nfunc init() { Register(Command{Name: \"kinds\"}) }\n"}),
			deskTree(map[string]string{"libs/desk/kinds.go": "package desk\n\nfunc init() { Register(Command{Name: \"kinds\"}) }\n", "libs/desk/total.go": "package desk\n\nfunc init() { Register(Command{Name: \"total\"}) }\n"})), dropped: dropped, controls: []string{"e2e/a TestCheap", "e2e/a TestNames"}},
		{name: "a package that is linked for the first time", in: deskInput(t, deskTree(nil), deskTree(first)), dropped: dropped},
	} {
		t.Run(k.name, func(t *testing.T) {
			t.Parallel()
			wide, narrow := checkKnob(t, testimpact.RuleRegistration, "on-call", k)
			if got := pickedIDs(narrow); !slices.Equal(slices.Sorted(maps.Keys(got)), newCommand) {
				t.Errorf("picked %q, want %q", slices.Sorted(maps.Keys(got)), newCommand)
			}
			if got := pickedIDs(wide); !slices.Equal(slices.Sorted(maps.Keys(got)), everyDesk) {
				t.Errorf("at the widest: picked %q, want %q", slices.Sorted(maps.Keys(got)), everyDesk)
			}
		})
	}
}

func TestTheReasonsOfANewEntryThatActsOnCall(t *testing.T) {
	t.Parallel()
	_, plan := plannedPicks(t, onCall(deskInput(t, deskTree(nil), deskTree(map[string]string{"libs/i/v.go": ordering("total")}))))
	const into = "into which the init function of libs/i/v.go, new or changed, only registers"
	probe := "the cheapest test of its binary, which links the package libs/i: the init function of libs/i/v.go, new or changed, runs when the binary starts, and a failure there fails every test of the binary alike"
	reads := func(show string) string {
		return "the cheapest test of its binary that executed " + show + ", which reads commands, " + into + ": an entry acts only on call, and one that is wrong fails where it is read as the program starts, in every such test alike [level registration=on-call]"
	}
	for test, want := range map[string][]string{
		"e2e/a TestCheap": {probe},
		"e2e/a TestNames": {"executed libs/desk/desk.go Names, which goes through the entries of commands, " + into},
		"e2e/a TestOrder": {reads("libs/desk/desk.go commandList.all"), reads("libs/desk/desk.go Open")},
		"e2e/b TestSame":  {reads("libs/desk/desk.go commandList.all"), reads("libs/desk/desk.go Open"), probe},
	} {
		if got := allOf(plan, test); !slices.Equal(got, want) {
			t.Errorf("%s: reasons %q, want %q", test, got, want)
		}
	}
}

// At registration=on-call everything but a new entry stays as it is at
// registration=readers: an entry that changes, goes or moves reaches the
// readers' tests, and so does a new one of a registry whose entries act at
// start.
func TestWhatIsNoNewEntryThatActsOnCallReachesTheReadersTests(t *testing.T) {
	t.Parallel()
	atStart := func(cfg *testimpact.Config) {
		cfg.Registries[0].OnCall, cfg.Registries[0].Enumerators = false, nil
	}
	// A registry whose entries act at start takes no composite literal: its
	// writer takes the name alone.
	named := strings.Replace(deskSource, "func Register(c Command) { commands.add(c, callerFile()) }", "func Register(name string) { commands.add(Command{Name: name}, callerFile()) }", 1)
	names := func(names ...string) string {
		body := "package i\n\nimport \"example.com/repo/libs/desk\"\n\nfunc init() {\n"
		for _, name := range names {
			body += "\tdesk.Register(\"" + name + "\")\n"
		}
		return body + "}\n"
	}
	for _, c := range []struct {
		name         string
		old, updated map[string]string
		with         func(cfg *testimpact.Config)
		want         []string
	}{
		// Every test of the binaries executed the init function that changed.
		{"an entry that changes", nil, map[string]string{"libs/i/w.go": strings.Replace(ordering("order"), "Run: answer", "Run: nil", 1)}, nil, everyDesk},
		{"an entry that goes", map[string]string{"libs/i/w.go": ordering("order", "total")}, map[string]string{"libs/i/w.go": ordering("order")}, nil, everyDesk},
		{"an entry that goes as another comes", nil, map[string]string{"libs/i/w.go": ordering("total")}, nil, everyDesk},
		{"entries that change places", map[string]string{"libs/i/w.go": ordering("order", "total")}, map[string]string{"libs/i/w.go": ordering("total", "order")}, nil, everyDesk},
		// The init function of a file that went is in no other test's way: only
		// what it registered.
		{"a file that goes", map[string]string{"libs/i/v.go": ordering("total")}, map[string]string{"libs/i/v.go": ""}, nil, everyDesk},
		{"a new entry that acts at start", map[string]string{commandFile: named, "libs/i/w.go": names("order")}, map[string]string{commandFile: named, "libs/i/w.go": names("order"), "libs/i/v.go": names("total")}, atStart, readsDesk},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old := deskTree(c.old)
			updated := maps.Clone(old)
			maps.Copy(updated, c.updated)
			maps.DeleteFunc(updated, func(_, body string) bool { return body == "" })
			in := deskInput(t, old, updated)
			if c.with != nil {
				c.with(in.Config)
			}
			if got, plan := plannedPicks(t, onCall(in)); !slices.Equal(got, c.want) {
				t.Errorf("picked %q (%q), want %q", got, reasonsOf(plan), c.want)
			}
		})
	}
}

// handing is the desk whose writer takes the name of a command and the function
// that it runs, and handed a file of the package libs/i that registers one so.
var handing = strings.Replace(deskSource, "func Register(c Command) { commands.add(c, callerFile()) }", "func Register(name string, run func() int) { commands.add(Command{Name: name, Run: run}, callerFile()) }", 1)

func handed(name, run string) string {
	apart := ""
	if strings.HasPrefix(run, "apart.") {
		apart = "\t\"example.com/repo/libs/apart\"\n"
	}
	return "package i\n\nimport (\n" + apart + "\t\"example.com/repo/libs/desk\"\n)\n\nfunc init() {\n\tdesk.Register(\"" + name + "\", " + run + ")\n}\n"
}

// The program may call a function that is an entry as it starts, to add what
// the entry stands for. One that may do more there, for its package's variables
// or a goroutine, keeps the readers' tests, and the reason says what it does.
func TestANewEntryThatMayActAsTheProgramStartsReachesTheReadersTests(t *testing.T) {
	t.Parallel()
	const asked = "package i\n\nvar asked int\n\n"
	for _, c := range []struct{ name, run, answers, more string }{
		{"a function that makes a value", "answer", "package i\n\nfunc answer() int { return more(1) }\n\nfunc more(n int) int { return n + 1 }\n", ""},
		{"what it adds names a variable once it is called", "answer", asked + "type route struct{ serve func() int }\n\nvar _ = route{}\n\nfunc answer() int {\n\tadd(route{serve: func() int { asked++; return asked }}, map[string]func() int{\"next\": next})\n\treturn 1\n}\n\nfunc next() int { return asked }\n\nfunc add(route, map[string]func() int) {}\n", ""},
		{"it adds to what it makes", "answer", "package i\n\ntype list struct{ names []string }\n\nfunc answer() int {\n\tl := list{}\n\tl.names = append(l.names, \"total\")\n\tkeep(&l, map[string]int{})\n\treturn len(l.names)\n}\n\nfunc keep(l *list, places map[string]int) {\n\tl.names = append(l.names, \"refund\")\n\tplaces[\"refund\"] = 1\n}\n", ""},
		{"a variable that holds a function", "reply", "package i\n\nvar reply = answer\n\nfunc answer() int { return 1 }\n", ""},
		{"a variable of its own has the name", "answer", asked + "func answer() int {\n\tasked := 1\n\treturn asked\n}\n", ""},
		{"it names a variable", "answer", asked + "func answer() int { return asked }\n", "answer names asked, a variable of its package"},
		{"a function that it calls does", "answer", asked + "func answer() int { return next[int](1) }\n\nfunc next[T any](n T) int {\n\tasked++\n\treturn asked\n}\n", "answer calls next, which names asked, a variable of its package"},
		{"a method that it calls does", "answer", asked + "type teller struct{}\n\nfunc (teller) tell() int { return asked }\n\nfunc answer() int { return teller{}.tell() }\n", "answer calls teller.tell, which names asked, a variable of its package"},
		{"it starts a goroutine", "answer", "package i\n\nfunc answer() int {\n\tgo println()\n\treturn 1\n}\n", "answer starts a goroutine"},
		{"a function that it runs at once does", "answer", asked + "func answer() int { return func() int { asked++; return asked }() }\n", "answer names asked, a variable of its package"},
		{"a function that it holds does", "answer", asked + "func answer() int {\n\tnext := func() int { return asked }\n\treturn next()\n}\n", "answer names asked, a variable of its package"},
		{"it defers one that does", "answer", asked + "func answer() int {\n\tdefer func() { asked++ }()\n\treturn 1\n}\n", "answer names asked, a variable of its package"},
		{"it hands one that does to another", "answer", asked + "func answer() int { return run(func() int { return asked }) }\n\nfunc run(f func() int) int { return 1 }\n", "answer names asked, a variable of its package"},
		{"it hands a method that does to another", "answer", asked + "type teller struct{}\n\nfunc (teller) tell() int { return asked }\n\nfunc answer() int { return run(teller{}.tell) }\n\nfunc run(f func() int) int { return 1 }\n", "answer names teller.tell, which names asked, a variable of its package"},
		{"it takes away what was there", "answer", "package i\n\nfunc answer() int { return drop(map[string]int{}) }\n\nfunc drop(places map[string]int) int {\n\tdelete(places, \"order\")\n\treturn 1\n}\n", "answer calls drop, which calls delete"},
		{"it calls what a function of its package gives", "answer", "package i\n\nfunc answer() int {\n\tnext := made()\n\treturn next()\n}\n\nfunc made() func() int { return nil }\n", "answer calls next, a function that it is handed or holds"},
		{"it calls a function in a field of what it is handed", "answer", "package i\n\ntype deps struct{ Go func() }\n\nfunc answer() int { return start(deps{}) }\n\nfunc start(d deps) int {\n\td.Go()\n\treturn 1\n}\n", "answer calls start, which calls d.Go, a function that it is handed"},
		{"it changes what it is handed", "answer", "package i\n\ntype deps struct{ limit int }\n\nfunc answer() int { return start(&deps{}) }\n\nfunc start(d *deps) int {\n\td.limit = 9\n\treturn d.limit\n}\n", "answer calls start, which sets d.limit"},
		{"it sends", "answer", "package i\n\nfunc answer() int {\n\ttold := make(chan int, 1)\n\ttold <- 1\n\treturn 1\n}\n", "answer sends to a channel"},
		{"a variable that holds a function that does", "reply", asked + "var reply = answer\n\nfunc answer() int { return asked }\n", "answer, which the variable reply holds, names asked, a variable of its package"},
		{"a variable that holds one that is written there", "reply", asked + "var reply = func() int { return asked }\n\nfunc answer() int { return 1 }\n", "the function that the variable reply holds names asked, a variable of its package"},
		{"a variable that other code gives a function", "reply", "package i\n\nvar reply func() int\n\nfunc answer() int { return 1 }\n", "the variable reply holds what other code gives it"},
		{"a variable of another package that holds what a call gives", "apart.Reply", "package i\n\nfunc answer() int { return 1 }\n", "the variable Reply holds what made() gives"},
		{"a function that is written there", "func() int { return asked }", asked + "func answer() int { return 1 }\n", "its function names asked, a variable of its package"},
		{"a function of another package", "apart.Apart", "package i\n\nfunc answer() int { return 1 }\n", "Apart names asked, a variable of its package"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old := deskTree(map[string]string{commandFile: handing, "libs/i/i.go": c.answers, "libs/i/w.go": handed("order", "answer"), "libs/apart/apart.go": "package apart\n\nvar asked int\n\nfunc Apart() int { return asked }\n\nvar Reply = made()\n\nfunc made() func() int { return Apart }\n"})
			updated := maps.Clone(old)
			updated["libs/i/v.go"] = handed("total", c.run)
			want, why := newCommand, "the cheapest test of its binary, which links the package libs/i: the init function of libs/i/v.go, new or changed, runs when the binary starts, and a failure there fails every test of the binary alike"
			if c.more != "" {
				want, why = readsDesk, "executed libs/desk/desk.go Open, a reader of commands, into which the init function of libs/i/v.go, new or changed, only registers (what came may act as the program starts: "+c.more+")"
			}
			got, plan := plannedPicks(t, onCall(deskInput(t, old, updated)))
			if all := allOf(plan, "e2e/b TestSame"); !slices.Equal(got, want) || !slices.Contains(all, why) {
				t.Errorf("picked %q, want %q; e2e/b TestSame for %q, want %q among them", got, want, all, why)
			}
		})
	}
}

// refusedDesk plans a new command over a desk whose source is changed by the
// pairs of edits, each a text and what stands for it, and with more files; of
// them libs/i/v.go is the one that registers the command.
func refusedDesk(t *testing.T, edits []string, more map[string]string, with func(r *testimpact.Registry)) ([]string, testimpact.Plan) {
	t.Helper()
	src := deskSource
	for at := 0; at < len(edits); at += 2 {
		if !strings.Contains(src, edits[at]) {
			t.Fatalf("the desk holds no %q", edits[at])
		}
		src = strings.Replace(src, edits[at], edits[at+1], 1)
	}
	old := deskTree(map[string]string{commandFile: src})
	maps.Copy(old, more)
	updated := maps.Clone(old)
	updated["libs/i/v.go"] = ordering("total")
	if registers, ok := more["libs/i/v.go"]; ok {
		delete(old, "libs/i/v.go")
		updated["libs/i/v.go"] = registers
	}
	in := deskInput(t, old, updated)
	if with != nil {
		with(&in.Config.Registries[0])
	}
	return plannedPicks(t, onCall(in))
}

// The setting says that an entry acts only on call, and the selector holds it
// against the source of the registry: a writer that does more than store what
// it is handed, and a function that comes to the entries and is not listed,
// have it refused by name, and the new entry reaches every test whose binary
// links it, as if no registry were listed.
func TestASettingThatTheRegistrysCodeDoesNotKeepIsRefusedByName(t *testing.T) {
	t.Parallel()
	const (
		register = "func Register(c Command) { commands.add(c, callerFile()) }"
		append_  = "l.entries = append(l.entries, entry{Command: c, file: file})\n"
		more     = "its writer Register does more than store what it is handed: it "
	)
	writer := func(body string) []string { return []string{register, "func Register(c Command) {\n" + body + "}"} }
	adds := func(body string) []string { return []string{append_, body} }
	of := func(edits []string, declared string) []string {
		return append(slices.Clone(edits), "type entry struct", declared+"\n\ntype entry struct")
	}
	keyed := func(set string) []string {
		return of(writer("\tbyName.mu.Lock()\n\tdefer byName.mu.Unlock()\n"+set), "var byName struct {\n\tmu sync.Mutex\n\tm  map[string]Command\n}")
	}
	onKeys := func(r *testimpact.Registry) { r.Var = "byName" }
	for _, c := range []struct {
		name  string
		edits []string
		more  map[string]string
		with  func(r *testimpact.Registry)
		why   string
	}{
		{"a writer calls what it is handed", of(writer("\tcommands.add(c, callerFile())\n\tcheck(c.Run)\n"), "func check(run func() int) { run() }"), nil, nil, more + "calls check, which calls run, which it is handed"},
		{"a writer calls a method of what it is handed", writer("\tcommands.add(c, callerFile())\n\tc.Run()\n"), nil, nil, more + "calls c.Run"},
		{"a writer starts a goroutine", writer("\tcommands.add(c, callerFile())\n\tgo func() {}()\n"), nil, nil, more + "starts a goroutine"},
		{"a writer defers more than the unlock", writer("\tdefer c.Run()\n\tcommands.add(c, callerFile())\n"), nil, nil, more + "defers a call of c.Run"},
		{"a writer prints", writer("\tfmt.Println(c.Name)\n\tcommands.add(c, callerFile())\n"), nil, nil, more + "calls fmt.Println"},
		{"a writer writes another variable", of(writer("\tlast = c.Name\n\tcommands.add(c, callerFile())\n"), "var last string"), nil, nil, more + "writes last"},
		{"a writer counts in another variable", of(writer("\tcount++\n\tcommands.add(c, callerFile())\n"), "var count int"), nil, nil, more + "holds a statement that is not known to do no more"},
		{"what a writer calls sends", of(adds(append_+"\ttold <- c.Name\n"), "var told chan string"), nil, nil, more + "calls commands.add, which sends to a channel"},
		{"what a writer calls waits", of(adds(append_+"\tif <-told == c.Name {\n\t\treturn\n\t}\n"), "var told chan string"), nil, nil, more + "calls commands.add, which waits for a channel"},
		{"a writer drops the entries that were there", adds("l.entries = []entry{{Command: c, file: file}}\n"), nil, nil, more + "calls commands.add, which sets l.entries to another value"},
		{"a writer deletes one", of(writer("\tdelete(byName, c.Name)\n"), "var byName = map[string]Command{}"), nil, onKeys, more + "calls delete"},
		{"a writer sets an entry in place", adds("l.entries[0] = entry{Command: c, file: file}\n"), nil, nil, more + "calls commands.add, which sets l.entries[0] without a look that ends where the key is taken: a new entry may replace one that was there"},
		{"a writer sets a key without a look", keyed("\tbyName.m[c.Name] = c\n"), nil, onKeys, more + "sets byName.m[c.Name] without a look that ends where the key is taken: a new entry may replace one that was there"},
		{"a writer looks and goes on", keyed("\tif _, taken := byName.m[c.Name]; taken {\n\t\t_ = c\n\t}\n\tbyName.m[c.Name] = c\n"), nil, onKeys, "without a look that ends where the key is taken"},
		{"a writer looks up another key", keyed("\tif _, taken := byName.m[c.Name+\"s\"]; taken {\n\t\tpanic(c.Name)\n\t}\n\tbyName.m[c.Name] = c\n"), nil, onKeys, "without a look that ends where the key is taken"},
		{"a writer changes the key after the look", keyed("\tname := c.Name\n\tif _, taken := byName.m[name]; taken {\n\t\tpanic(name)\n\t}\n\tname = \"all\"\n\tbyName.m[name] = c\n"), nil, onKeys, "without a look that ends where the key is taken"},
		{"a writer looks only sometimes", keyed("\tif c.Run != nil {\n\t\tif _, taken := byName.m[c.Name]; taken {\n\t\t\tpanic(c.Name)\n\t\t}\n\t}\n\tbyName.m[c.Name] = c\n"), nil, onKeys, "without a look that ends where the key is taken"},
		{"a writer keeps the first of two entries", keyed("\tif _, taken := byName.m[c.Name]; taken {\n\t\treturn\n\t}\n\tbyName.m[c.Name] = c\n"), nil, onKeys, more + "returns, and does not fail, by what byName holds: of two entries of one name the first stays, and that may be the new one"},
		{"a writer keeps the first of two that a loop finds", adds("for _, e := range l.entries {\n\t\tif e.Name == c.Name {\n\t\t\treturn\n\t\t}\n\t}\n\t" + append_), nil, nil, more + "calls commands.add, which returns, and does not fail, by what commands holds"},
		{"a writer stores where a name it kept is free", adds("free := true\n\tfor _, e := range l.entries {\n\t\tfree = free && e.Name != c.Name\n\t}\n\tif free {\n\t\t" + append_ + "\t}\n"), nil, nil, more + "calls commands.add, which stores into l.entries only where what commands holds allows it: of two entries of one name the first stays"},
		{"a writer calls the one that stores only sometimes", writer("\tif len(commands.entries) < 9 {\n\t\tcommands.add(c, callerFile())\n\t}\n"), nil, nil, more + "calls commands.add only where what commands holds allows it"},
		{"a writer numbers the entries", adds("l.entries = append(l.entries, entry{Command: c, file: fmt.Sprint(len(l.entries))})\n"), nil, nil, more + "calls commands.add, which stores into l.entries with what commands holds, which a new entry changes for those after it"},
		{"a writer hands the entries out", []string{register, "func Register(c Command) []entry {\n\tcommands.add(c, callerFile())\n\treturn commands.entries\n}"}, nil, nil, more + "returns a value, which may say what commands holds"},
		{"a writer puts a function away that reads the entries", writer("\tcommands.add(Command{Name: c.Name, Run: func() int { return len(commands.entries) }}, callerFile())\n"), nil, nil, more + "makes a function that names commands"},
		{"a writer says whether the name was free", of([]string{register, "func Register(c Command) bool {\n\tif _, taken := byName[c.Name]; taken {\n\t\treturn false\n\t}\n\tbyName[c.Name] = c\n\treturn true\n}"}, "var byName = map[string]Command{}"), nil, onKeys, more + "returns a value, which may say what byName holds"},
		{"a writer puts a function away that keeps what it read", writer("\tn := len(commands.entries)\n\tcommands.add(Command{Name: c.Name, Run: func() int { return n }}, callerFile())\n"), nil, nil, more + "makes a function that names n, a variable of its own"},
		{"a writer whose name the package does not declare", nil, nil, func(r *testimpact.Registry) { r.Writers = append(r.Writers, "RegisterAll") }, "its package does not declare its writer RegisterAll"},
		{"writers that call each other", of(writer("\tagain(c)\n"), "func again(c Command) {\n\tcommands.add(c, \"\")\n\tif c.Name == \"\" {\n\t\tRegister(c)\n\t}\n}"), nil, nil, more + "calls again, which calls Register, which calls itself"},
		{"a function that is not listed reads the variable", nil, map[string]string{"libs/desk/count.go": "package desk\n\nfunc Count() int { return len(commands.entries) }\n"}, nil, "its entries are read by libs/desk/count.go Count, which it lists neither as a reader nor as an enumerator"},
		{"functions that are not listed call a reader", nil, map[string]string{"libs/desk/count.go": "package desk\n\nfunc Count() int { return len(commands.all()) }\n\nfunc (l *commandList) first() string { return l.all()[0].Name }\n"}, nil, "its entries are read by libs/desk/count.go Count, libs/desk/count.go commandList.first, which it lists"},
		{"a function that is not listed calls one that hands the entries on", nil, map[string]string{"libs/desk/count.go": "package desk\n\nfunc list() []entry { return commands.all() }\n\nfunc sorted() []entry { return list() }\n\nfunc Count() int { return len(sorted()) }\n"}, func(r *testimpact.Registry) {
			r.Readers = append(r.Readers, "libs/desk/count.go#list", "libs/desk/count.go#sorted")
		}, "its entries are read by libs/desk/count.go Count, which it lists"},
		{"a function that is not listed is told each entry", nil, map[string]string{"libs/desk/count.go": "package desk\n\nfunc each(tell func(entry)) {\n\tfor _, e := range commands.all() {\n\t\ttell(e)\n\t}\n}\n\nfunc Count() (n int) {\n\teach(func(entry) { n++ })\n\treturn n\n}\n"}, func(r *testimpact.Registry) {
			r.Readers = append(r.Readers, "libs/desk/count.go#each")
		}, "its entries are read by libs/desk/count.go Count, which it lists"},
		{"a function takes the variable by another name", nil, map[string]string{"libs/desk/count.go": "package desk\n\nfunc Count() int {\n\tlist := &commands\n\treturn len(list.entries)\n}\n"}, nil, "its entries are read by libs/desk/count.go Count, which it lists"},
		{"an init function reads the entries", nil, map[string]string{"libs/desk/count.go": "package desk\n\nvar counted int\n\nfunc init() { counted = len(commands.entries) }\n", "libs/desk/kinds.go": "package desk\n\nfunc init() { println() }\n"}, nil, "its entries are read by libs/desk/count.go init, which it lists"},
		{"an initialiser names the variable", nil, map[string]string{"libs/desk/count.go": "package desk\n\nvar every = commands.all\n"}, nil, "the initialiser of every in libs/desk/count.go names the variable"},
		{"another variable holds the entries too", []string{"var commands commandList", "var every commandList\n\nvar commands = &every"}, nil, nil, "its initialiser names every, by which code may come to the entries as well"},
		{"a function that makes the registry keeps it", []string{"var commands commandList", "var every *commandList\n\nfunc made() *commandList { return kept() }\n\nfunc kept() *commandList {\n\tevery = &commandList{}\n\treturn every\n}\n\nvar commands = made()"}, nil, nil, "its initialiser names every, by which code may come to the entries as well"},
		{"a link directive", nil, map[string]string{"libs/desk/link.go": "package desk\n\nimport _ \"unsafe\"\n\n//go:linkname now runtime.nanotime\nfunc now() int64\n"}, nil, "libs/desk/link.go of the package has a //go:linkname directive"},
		{"a file that does not parse", nil, map[string]string{"libs/desk/half.go": "package desk\n\nfunc {\n"}, nil, "libs/desk/half.go of its package does not parse"},
		{"a variable the package does not declare", nil, nil, func(r *testimpact.Registry) { r.Var = "orders" }, "its package declares the variable 0 times"},
		{"an exported variable", nil, nil, func(r *testimpact.Registry) { r.Var = "Commands" }, "the variable is exported, and code of any package may come to its entries"},
		{"an enumerator that is not there", nil, nil, func(r *testimpact.Registry) { r.Enumerators = []string{commandFile + "#List"} }, "the tree under test does not declare its enumerator libs/desk/desk.go List"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, plan := refusedDesk(t, c.edits, c.more, c.with)
			if !slices.Equal(got, everyDesk) {
				t.Fatalf("picked %q, want %q", got, everyDesk)
			}
			const refused = "its binary links the package libs/i, whose init function in libs/i/v.go registers into "
			if all := allOf(plan, "e2e/a TestTotal"); !slices.ContainsFunc(all, func(reason string) bool {
				return strings.HasPrefix(reason, refused) && strings.Contains(reason, " of libs/desk, whose entries act on call, is refused: ") && strings.Contains(reason, c.why)
			}) {
				t.Errorf("reasons %q, want one that says %q", all, c.why)
			}
		})
	}
}

// The shapes of a registry that keep the setting: whatever writes and reads it
// so, a new entry reaches the same tests.
func TestARegistryThatOnlyStoresKeepsItsSetting(t *testing.T) {
	t.Parallel()
	const register = "func Register(c Command) { commands.add(c, callerFile()) }"
	writer := func(body, declared string) []string {
		return []string{register, "func Register(c Command) {\n" + body + "}", "type entry struct", declared + "\n\ntype entry struct"}
	}
	// The readers and the enumerator of the other variable have the names of
	// the desk's, which the map holds.
	with := func(r *testimpact.Registry) { r.Var = "byName" }
	reads := []string{"for _, e := range commands.all() {\n\t\tif _, taken", "for _, e := range entriesOf(byName) {\n\t\tif _, taken", "for _, e := range commands.all() {\n\t\tnames", "for _, e := range entriesOf(byName) {\n\t\tnames"}
	const entriesOf = "func entriesOf(m map[string]Command) []entry {\n\tvar list []entry\n\tfor _, c := range m {\n\t\tlist = append(list, entry{Command: c})\n\t}\n\treturn list\n}\n\n"
	for _, c := range []struct {
		name  string
		edits []string
		more  map[string]string
		with  func(r *testimpact.Registry)
	}{
		{"a duplicate that a loop finds", []string{"l.entries = append(", "for _, e := range l.entries {\n\t\tif e.Name == c.Name {\n\t\t\tpanic(fmt.Sprintf(\"%s registers %s again\", file, c.Name))\n\t\t}\n\t}\n\tl.entries = append("}, nil, nil},
		{"a map whose key is looked up", slices.Concat(writer("\tif _, taken := byName[c.Name]; taken || c.Name == \"\" {\n\t\tpanic(\"taken: \" + c.Name)\n\t}\n\tbyName[c.Name] = c\n", entriesOf+"var byName = map[string]Command{}"), reads), nil, with},
		{"a look in a statement of its own", slices.Concat(writer("\tregisterMu.Lock()\n\tdefer registerMu.Unlock()\n\tname := c.Name\n\t_, taken := byName[name]\n\tif taken {\n\t\tpanic(name)\n\t}\n\tbyName[name] = Command{Name: name, Run: c.Run}\n", entriesOf+"var (\n\tregisterMu sync.RWMutex\n\tbyName     = make(map[string]Command)\n)"), reads), nil, with},
		{"a writer that ends by what it is handed", writer("\tif c.Run == nil {\n\t\treturn\n\t}\n\tcommands.add(c, callerFile())\n", ""), nil, nil},
		{"a function that hands nothing on ends the chain", nil, map[string]string{"libs/desk/count.go": "package desk\n\nfunc checked() error {\n\t_, err := Open()\n\treturn err\n}\n\nfunc Ready() bool { return checked() == nil }\n"}, func(r *testimpact.Registry) {
			r.Enumerators = append(r.Enumerators, "libs/desk/count.go#checked")
		}},
		{"lists under a key", slices.Concat(writer("\tbyName[c.Name] = append(byName[c.Name], c)\n", "func entriesOf(m map[string][]Command) []entry { return nil }\n\nvar byName = map[string][]Command{}"), reads), nil, with},
		{"a mutex that the type embeds, by a pointer that a function makes", []string{"mu        sync.Mutex\n", "sync.Mutex\n", "var commands commandList", "func newList() *commandList { return &commandList{} }\n\nvar commands = newList()",
			"l.mu.Lock()\n\tdefer l.mu.Unlock()\n\tl.entries = ", "l.Lock()\n\tdefer l.Unlock()\n\tl.entries = ", "l.mu.Lock()\n\tdefer l.mu.Unlock()\n\treturn", "l.Lock()\n\tdefer l.Unlock()\n\treturn"}, nil, nil},
		// What comes to another part of the variable is no reader of the
		// entries, listed or not.
		{"another part of the variable", nil, map[string]string{"libs/desk/greet.go": "package desk\n\nfunc Greet(text string) { commands.greetings = append(commands.greetings, text) }\n\nfunc (l *commandList) hello() []string { return l.greetings }\n\nfunc Greetings() []string { return commands.hello() }\n"}, nil},
		// A reader that is handed on answers for itself.
		{"a reader that is only named", nil, map[string]string{"libs/desk/hand.go": "package desk\n\nvar later []func() []entry\n\nfunc init() { later = append(later, commands.all) }\n"}, nil},
		{"another variable of its name", nil, map[string]string{"libs/desk/local.go": "package desk\n\nfunc Local(commands []string) int {\n\tfor range commands {\n\t}\n\treturn len(commands)\n}\n\nfunc Other() int {\n\tcommands := map[string]int{}\n\treturn commands[\"a\"]\n}\n"}, nil},
		{"a function that is handed on beside the entry", writer("\trun := c\n\tcommands.add(Command{Name: run.Name, Run: func() int {\n\t\tn := c.Run()\n\t\treturn n\n\t}}, callerFile())\n", ""), nil, nil},
		{"a program that no build takes", []string{register, "func Register(name string, run func() int) { commands.add(Command{Name: name, Run: run}, callerFile()) }"}, map[string]string{
			"libs/desk/gen.go": "//go:build ignore\n\npackage main\n\nfunc main() { println(len(commands)) }\n\nfunc commands() string { return \"\" }\n",
			"libs/i/w.go":      strings.ReplaceAll(ordering(), "\n}\n", "\n\tdesk.Register(\"order\", answer)\n}\n"),
			"libs/i/v.go":      strings.ReplaceAll(ordering(), "\n}\n", "\n\tdesk.Register(\"total\", answer)\n}\n"),
		}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got, plan := refusedDesk(t, c.edits, c.more, c.with); !slices.Equal(got, newCommand) {
				t.Errorf("picked %q, want %q; TestTotal for %q", got, newCommand, allOf(plan, "e2e/a TestTotal"))
			}
		})
	}
}

// ownShop is the test file of libs/shop in ownTests.
const ownShop = "package shop_test\n\nimport (\n\t\"context\"\n\t\"testing\"\n\n\t\"example.com/repo/libs/desk\"\n)\n\nfunc TestCheck(t *testing.T) { desk.Check(context.Background(), 1) }\n\nfunc TestOpen(t *testing.T) { desk.Open() }\n\nfunc TestSell(t *testing.T) { desk.Serve(\"order\") }\n\nfunc TestShow(t *testing.T) { desk.Serve(\"kinds\") }\n"

// ownTests is a module whose tests lie beside the desk: libs/desk and libs/shop,
// whose binaries both link the file that registers the new command. Serve runs
// the command it is asked for, after two readers that hand nothing on: Check, and
// fill, which keeps what Open returns.
//
//	libs/desk TestCheap     1 ms: comes to no command
//	libs/desk TestCheck    25 ms: its code calls Check
//	libs/desk TestEntries  20 ms: its code reads the variable
//	libs/desk TestHeld     30 ms: a helper of the test files calls a reader for it
//	libs/desk TestOrder    10 ms: serves a command, the cheapest that does
//	libs/desk TestTotal    40 ms: serves a command
//	libs/shop TestCheck    25 ms: its code calls Check
//	libs/shop TestOpen     20 ms: its code calls a reader
//	libs/shop TestSell     10 ms: serves a command, the cheapest that does
//	libs/shop TestShow     30 ms: serves a command
func ownTests(t *testing.T, more map[string]string) testimpact.Input {
	t.Helper()
	const check, fill = "libs/desk/serve.go#Check", "libs/desk/serve.go#fill"
	open := commandOpen
	for _, receiver := range []string{"Desk", "table"} {
		if strings.Contains(more[commandFile], "func ("+receiver+") Open(") {
			open = commandFile + "#" + receiver + ".Open"
		}
	}
	served := []string{commandAll, open, check, fill, "libs/desk/serve.go#Serve"}
	m := testimpact.Build("c0", "libs", nil, []testimpact.Recorded{
		passedTest("libs/desk", "TestCheap", 1, []string{"libs/desk/kinds.go#init"}),
		passedTest("libs/desk", "TestCheck", 25, []string{commandAll, check}),
		passedTest("libs/desk", "TestEntries", 20, nil),
		passedTest("libs/desk", "TestHeld", 30, []string{commandAll}),
		passedTest("libs/desk", "TestOrder", 10, served),
		passedTest("libs/desk", "TestTotal", 40, served),
		passedTest("libs/shop", "TestCheck", 25, []string{commandAll, check}),
		passedTest("libs/shop", "TestOpen", 20, []string{commandAll, open}),
		passedTest("libs/shop", "TestSell", 10, served),
		passedTest("libs/shop", "TestShow", 30, served),
	}, nil)
	linked := []string{mp + "libs/desk", "fmt", "path/filepath", "runtime", "slices", "sync"}
	m.SetLinked(map[string][]string{"libs/desk": linked, "libs/shop": linked})
	old := map[string]string{
		commandFile:          deskSource,
		"libs/desk/kinds.go": "package desk\n\nfunc init() { Register(Command{Name: \"kinds\"}) }\n",
		"libs/desk/serve.go": "package desk\n\nimport \"context\"\n\nfunc Check(_ context.Context, max int) error {\n\tfor range commands.all() {\n\t}\n\treturn nil\n}\n\n" +
			"var table map[string]Command\n\nfunc fill() (err error) {\n\ttable, err = Open()\n\treturn err\n}\n\nfunc Serve(name string) int {\n\t_, _ = Check(context.Background(), 9), fill()\n\treturn table[name].Run()\n}\n",
		"libs/desk/desk_test.go": "package desk\n\nimport (\n\t\"context\"\n\t\"testing\"\n)\n\nfunc held(name string) bool {\n\tfor _, e := range commands.all() {\n\t\tif e.Name == name {\n\t\t\treturn true\n\t\t}\n\t}\n\treturn false\n}\n\n" +
			"func TestCheap(t *testing.T) {}\n\nfunc TestCheck(t *testing.T) { Check(context.Background(), 1) }\n\nfunc TestEntries(t *testing.T) {\n\tif len(commands.entries) != 1 {\n\t\tt.Fatal()\n\t}\n}\n\nfunc TestHeld(t *testing.T) {\n\tif held(\"total\") {\n\t\tt.Fatal()\n\t}\n}\n\n" +
			"func TestOrder(t *testing.T) { Serve(\"order\") }\n\nfunc TestTotal(t *testing.T) { Serve(\"kinds\") }\n",
		"libs/shop/shop_test.go": ownShop,
	}
	maps.Copy(old, more)
	updated := maps.Clone(old)
	updated["libs/desk/total.go"] = "package desk\n\nfunc init() { Register(Command{Name: \"total\"}) }\n"
	in := testimpact.Input{Config: deskConfig(t), Map: m, Tests: testsOf(m), Source: source{old: old, updated: updated}, Changes: changesBetween(old, updated)}
	in.Config.Registries[0].Readers = []string{commandAll, open, check, fill}
	return onCall(in)
}

// A test that looks at the entries itself, in its own code or through a helper
// of its package's test files, sees a new one whatever it calls, and no record
// says so: a recording holds no function of a test file.
func TestATestWhoseOwnCodeLooksAtTheEntriesIsReached(t *testing.T) {
	t.Parallel()
	probes := []string{"libs/desk TestCheap", "libs/desk TestOrder", "libs/shop TestSell"}
	looks := []string{"libs/desk TestCheck", "libs/desk TestEntries", "libs/desk TestHeld", "libs/shop TestOpen"}
	but := func(without string, with ...string) []string {
		return append(slices.DeleteFunc(slices.Concat(looks, probes), func(test string) bool { return test == without }), with...)
	}
	const into = ", into which the init function of libs/desk/total.go, new or changed, only registers"
	names := func(name string) string {
		return "its test code names " + name + ", by which it may look at the entries of commands itself" + into
	}
	// The desk's own tests may see what a reader leaves behind, another
	// package's what it hands on.
	const serve = "package desk\n\nvar table map[string]Command\n\nfunc Check(CHECK {\n\tfor range commands.all() {\n\t}\n\treturn nil\n}\n\nfunc fill() (err error) {\n\ttable, err = Open()\n\treturn err\n}\n\nfunc Serve(name string) int {\n\t_ = fill()\n\treturn table[name].Run()\n}\n"
	check := func(as string) map[string]string {
		return map[string]string{"libs/desk/serve.go": strings.Replace(serve, "CHECK", as, 1)}
	}
	everyCheck, checked := but("", "libs/shop TestCheck"), map[string]string{"libs/shop TestCheck": names("Check")}
	// shop has the test files of libs/shop hold one that imports the desk by a
	// name, and a TestOpen of the body given.
	shop := func(desk, open string) map[string]string {
		return map[string]string{"libs/shop/shop_test.go": "package shop_test\n\nimport (\n\t\"os\"\n\t\"testing\"\n\n\t" + desk + "\"example.com/repo/libs/desk\"\n)\n\nfunc opened() { " + open + " }\n\nfunc TestCheck(t *testing.T) {}\n\nfunc TestOpen(t *testing.T) { opened() }\n\nfunc TestSell(t *testing.T) { os.Exit(0) }\n\nfunc TestShow(t *testing.T) {}\n"}
	}
	// method makes the reader Open one of a type, with the results given.
	method := func(of, results string) map[string]string {
		files := shop("_ ", "desked().Open(nil)")
		files[commandFile] = strings.NewReplacer("func Open() (map[string]Command, error)", "type "+of+" struct{}\n\nfunc ("+of+") Open(each func(Command)) "+results, "nil, fmt", "fmt", "return table, nil", "return nil").Replace(deskSource)
		files["libs/desk/serve.go"] = "package desk\n\nfunc Check() error { return nil }\n\nfunc fill() error {\n\t" + of + "{}.Open(nil)\n\treturn nil\n}\n\nfunc Serve(name string) int {\n\t_ = fill()\n\treturn 0\n}\n"
		return files
	}
	for _, c := range []struct {
		name    string
		more    map[string]string
		with    func(r *testimpact.Registry)
		want    []string
		reasons map[string]string
	}{
		{"by the names the test files hold", nil, nil, but(""), map[string]string{"libs/desk TestCheck": names("Check"), "libs/desk TestEntries": names("commands"), "libs/desk TestHeld": names("commands"), "libs/shop TestOpen": names("Open")}},
		{"a reader that hands on what it reads by a result", check(") []entry"), nil, everyCheck, checked},
		{"a reader that hands on what it reads to a function", check("each func(entry)) error"), nil, everyCheck, checked},
		{"a reader that hands on what it reads by a pointer", check("names *[]string) error"), nil, everyCheck, checked},
		{"a function of the name in another package", shop("", "os.Open(\"a\")"), nil, but("libs/shop TestOpen"), nil},
		{"a function by the name its package is imported under", shop("board ", "board.Open()"), nil, but(""), map[string]string{"libs/shop TestOpen": names("Open")}},
		{"a function of a package whose names are the file's own", shop(". ", "Open()"), nil, but(""), map[string]string{"libs/shop TestOpen": names("Open")}},
		{"a method that hands on what it reads, on a value that another function returned", method("Desk", "error"), nil, but(""), map[string]string{"libs/shop TestOpen": names("Open")}},
		{"a method of a type that is not exported, by an interface", method("table", "error"), nil, but("libs/shop TestOpen"), nil},
		{"one that returns what it reads", method("table", "(count int, err error)"), nil, but(""), map[string]string{"libs/shop TestOpen": names("Open")}},
		{
			"an enumerator that a test file declares", map[string]string{"libs/desk/list_test.go": "package desk\n\nimport \"testing\"\n\nfunc listed() []string { return read() }\n\nfunc read() []string { return nil }\n\nfunc TestTotal(t *testing.T) { listed() }\n"},
			func(r *testimpact.Registry) { r.Enumerators = append(r.Enumerators, "libs/desk/list_test.go#read") },
			but("", "libs/desk TestTotal"), map[string]string{"libs/desk TestTotal": "its test code names read of libs/desk/list_test.go, which goes through the entries of commands" + into},
		},
		{
			"a test that registers an entry itself", map[string]string{"libs/shop/own_test.go": "package shop_test\n\nimport \"example.com/repo/libs/desk\"\n\nfunc own(name string) { desk.Register(desk.Command{Name: name}) }\n", "libs/shop/shop_test.go": strings.Replace(ownShop, "{ desk.Serve(\"kinds\") }", "{ own(\"total\") }", 1)},
			nil, but("", "libs/shop TestShow"), map[string]string{"libs/shop TestShow": "its test code names Register, by which it may register an entry of the same name in commands" + into},
		},
		// Whether one of them has the new one's name every test of the binary shows.
		{"test files that register as the test process starts", map[string]string{"libs/shop/own_test.go": "package shop_test\n\nimport \"example.com/repo/libs/desk\"\n\nfunc init() { desk.Register(desk.Command{Name: \"own\"}) }\n", "libs/desk/own_test.go": "package desk\n\nfunc init() { Register(Command{Name: \"own\"}) }\n"}, nil, but(""), nil},
		// By the record TestCheck opens no desk, whatever names Open for it.
		{
			"what looks at them as the test process starts", map[string]string{"libs/shop/main_test.go": "package shop_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/repo/libs/desk\"\n)\n\nfunc TestMain(m *testing.M) {\n\tdesk.Open()\n\tm.Run()\n}\n"},
			nil, but("", "libs/shop TestShow"), map[string]string{"libs/shop TestShow": names("Open")},
		},
		{
			"test files that do not say what they name", map[string]string{"libs/shop/link_test.go": "package shop_test\n\nimport _ \"unsafe\"\n\n//go:linkname now runtime.nanotime\nfunc now() int64\n"},
			nil, but("", "libs/shop TestShow"), map[string]string{"libs/shop TestShow": names("Open")},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := ownTests(t, c.more)
			if c.with != nil {
				c.with(&in.Config.Registries[0])
			}
			got, plan := plannedPicks(t, in)
			if want := slices.Sorted(slices.Values(c.want)); !slices.Equal(got, want) {
				t.Errorf("picked %q, want %q; TestShow for %q", got, want, allOf(plan, "libs/shop TestShow"))
			}
			for test, want := range c.reasons {
				if all := allOf(plan, test); !slices.Contains(all, want) {
					t.Errorf("%s: reasons %q, want %q among them", test, all, want)
				}
			}
		})
	}
}

// An enumerator that no test executed has no test to pick, as one that only
// another module's tests call. One that came since the map's commit may have
// been executed under another name: which tests go through the entries is not
// known then, and every test runs.
func TestAnEnumeratorThatTheMapDoesNotHold(t *testing.T) {
	t.Parallel()
	const lister = "package other\n\nfunc Commands() []string { return nil }\n"
	reading := func(cfg *testimpact.Config) {
		cfg.Registries[0].Enumerators = append(cfg.Registries[0].Enumerators, "libs/other/other.go#Commands")
	}
	old, updated := deskTree(map[string]string{"libs/other/other.go": lister}), deskTree(map[string]string{"libs/other/other.go": lister, "libs/i/v.go": ordering("total")})
	in := deskInput(t, old, updated)
	reading(in.Config)
	if got, plan := plannedPicks(t, onCall(in)); !slices.Equal(got, newCommand) {
		t.Errorf("executed by no test: picked %q (%q), want %q", got, reasonsOf(plan), newCommand)
	}
	old["libs/other/other.go"] = strings.Replace(lister, "Commands", "List", 1)
	in = deskInput(t, old, updated)
	reading(in.Config)
	got, plan := plannedPicks(t, onCall(in))
	want := "its binary links the package libs/i, whose init function in libs/i/v.go registers into commands: the setting of the registry commands of libs/desk, whose entries act on call, is refused: its enumerator libs/other/other.go Commands came since the map's commit, or was moved, and the map does not say which tests execute it"
	if all := allOf(plan, "e2e/a TestTotal"); !slices.Equal(got, everyDesk) || !slices.Contains(all, want) {
		t.Errorf("renamed: picked %q for %q, want %q for %q", got, all, everyDesk, want)
	}
}

// What a landing did to the init functions counts too: an entry is new where
// the statements that the file had at the map's commit and those it had as the
// change came to it all stand.
func TestAnEntryIsNewSinceTheMapsCommitAndSinceTheBase(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name                string
		mapped, base, after string
		want                []string
	}{
		{"a landing brought one entry and the change another", ordering("order"), ordering("order", "total"), ordering("order", "total", "refund"), newCommand},
		{"the change takes away what the landing brought", ordering("order"), ordering("order", "total"), ordering("order", "refund"), everyDesk},
		{"the change brings back what the landing took away", ordering("order", "total"), ordering("order"), ordering("order", "total", "refund"), newCommand},
	} {
		old, base, updated := deskTree(map[string]string{"libs/i/w.go": c.mapped}), deskTree(map[string]string{"libs/i/w.go": c.base}), deskTree(map[string]string{"libs/i/w.go": c.after})
		m := deskMap()
		got, plan := plannedPicks(t, onCall(testimpact.Input{Config: deskConfig(t), Map: m, Tests: testsOf(m),
			Source: baseSource{source: source{old: old, updated: updated}, base: base}, Since: changesBetween(old, base), Changes: changesBetween(base, updated)}))
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: picked %q (%q), want %q", c.name, got, reasonsOf(plan), c.want)
		}
	}
}

// A recording that carries the tests it does not pick needs each of them to
// say that it executes the writers from now on: every test that links the
// package runs, whatever the level.
func TestARecordingThatCarriesTestsHoldsEveryWriterOfANewEntry(t *testing.T) {
	t.Parallel()
	in := onCall(deskInput(t, deskTree(nil), deskTree(map[string]string{"libs/i/v.go": ordering("total")})))
	in.Carries = true
	if got, plan := plannedPicks(t, in); !slices.Equal(got, everyDesk) {
		t.Errorf("picked %q (%q), want %q", got, reasonsOf(plan), everyDesk)
	}
}

// A package that is linked for the first time is judged by its entries only
// where registering is all it does at start, and no other package starts at
// another point for it, or none that can tell.
func TestAPackageLinkedForTheFirstTimeThatDoesMoreThanRegister(t *testing.T) {
	t.Parallel()
	const importsF = "package i\n\nimport _ \"example.com/repo/libs/f\"\n\nfunc answer() int { return 1 }\n"
	const registers = "package f\n\nimport \"example.com/repo/libs/desk\"\n\nfunc init() { desk.Register(desk.Command{Name: \"first\"}) }\n"
	atStart := func(cfg *testimpact.Config) {
		cfg.Registries[0].OnCall, cfg.Registries[0].Enumerators = false, nil
	}
	named := strings.Replace(deskSource, "func Register(c Command) { commands.add(c, callerFile()) }", "func Register(name string) { commands.add(Command{Name: name}, callerFile()) }", 1)
	// first registers a command that runs a function of another package.
	first := func(dir, runs string) string {
		return "package " + path.Base(dir) + "\n\nimport (\n\t\"example.com/repo/" + path.Dir(runs) + "\"\n\t\"example.com/repo/libs/desk\"\n)\n\nfunc init() { desk.Register(desk.Command{Name: \"first\", Run: " + strings.Replace(strings.TrimPrefix(runs, "libs/"), "/", ".", 1) + "}) }\n"
	}
	for _, c := range []struct {
		name    string
		old     map[string]string
		updated map[string]string
		with    func(cfg *testimpact.Config)
		want    []string
		why     string
	}{
		{"it registers in two files", nil, map[string]string{"libs/f/f.go": registers, "libs/f/g.go": strings.ReplaceAll(registers, "first", "second"), "libs/i/i.go": importsF}, nil, newCommand, "e2e/a TestCheap: its binary links the package libs/i, which imports " + mp + "libs/f for the first time in libs/i/i.go: all that does at start is to register, and a failure there fails every test of the binary alike: the cheapest test of its binary [level registration=on-call]"},
		{"into a registry whose entries act at start", map[string]string{commandFile: named, "libs/i/w.go": strings.ReplaceAll(ordering(), "\n}\n", "\n\tdesk.Register(\"order\")\n}\n")},
			map[string]string{"libs/f/f.go": strings.Replace(registers, "desk.Command{Name: \"first\"}", "\"first\"", 1), "libs/i/i.go": importsF}, atStart, everyDesk, "e2e/b TestOther: executed libs/desk/desk.go commandList.all, a reader of commands, into which " + mp + "libs/f, which libs/i imports for the first time, only registers [level registration=on-call]"},
		{"it prints too", nil, map[string]string{"libs/f/f.go": strings.Replace(registers, "func init() { ", "func init() {\n\tprintln(\"f\")\n\t", 1), "libs/i/i.go": importsF}, nil, everyDesk, "e2e/a TestTotal: its binary links the package libs/i, which imports " + mp + "libs/f for the first time in libs/i/i.go: libs/f/f.go has an init function"},
		{"it makes a value by a call", nil, map[string]string{"libs/f/f.go": registers + "\nvar n = count()\n\nfunc count() int { return 1 }\n", "libs/i/i.go": importsF}, nil, everyDesk, "e2e/a TestTotal: its binary links the package libs/i, which imports " + mp + "libs/f for the first time in libs/i/i.go: libs/f/f.go has an init function"},
		{"it links another anew", nil, map[string]string{"libs/f/f.go": strings.Replace(registers, "import \"example.com/repo/libs/desk\"", "import (\n\t\"example.com/repo/libs/desk\"\n\t_ \"example.com/repo/libs/g\"\n)", 1), "libs/g/g.go": "package g\n", "libs/i/i.go": importsF}, nil, everyDesk, "e2e/a TestTotal: its binary links the package libs/i, which imports " + mp + "libs/f for the first time in libs/i/i.go: libs/f/f.go has an init function"},
		{"it waits for a package that starts nothing", nil, map[string]string{"libs/f/f.go": first("libs/f", "libs/apart/Apart"), "libs/i/i.go": importsF}, nil, newCommand, "e2e/a TestCheap: its binary links the package libs/i, which imports " + mp + "libs/f for the first time in libs/i/i.go: all that does at start is to register, and a failure there fails every test of the binary alike: the cheapest test of its binary [level registration=on-call]"},
		{"it waits for a package that started after its importer", nil, map[string]string{"libs/f/f.go": first("libs/f", "libs/z/Last"), "libs/i/i.go": importsF}, nil, everyDesk, "e2e/a TestTotal: its binary links the package libs/i, which imports " + mp + "libs/f for the first time in libs/i/i.go: libs/f/f.go has an init function"},
		// The binary of e2e/c links no desk yet.
		{"its importer may start later and does nothing at start", nil, map[string]string{"libs/j/j.go": strings.Replace(registers, "package f", "package j", 1), "libs/apart/apart.go": "package apart\n\nimport _ \"example.com/repo/libs/j\"\n\nfunc Apart() int { return 1 }\n"}, nil, append(slices.Clone(newCommand), "e2e/c TestApart"), "e2e/c TestApart: its binary links the package libs/apart, which imports " + mp + "libs/j for the first time in libs/apart/apart.go: libs/j/j.go has an init function"},
		// In the linker's order libs/j starts after libs/i, which waits for it now.
		{"it may start later than its importer did", nil, map[string]string{"libs/j/j.go": strings.Replace(registers, "package f", "package j", 1), "libs/i/i.go": strings.Replace(importsF, "libs/f", "libs/j", 1)}, nil, everyDesk, "e2e/a TestTotal: its binary links the package libs/i, which imports " + mp + "libs/j for the first time in libs/i/i.go: libs/j/j.go has an init function"},
		{"its entry may act as the program starts", map[string]string{commandFile: handing, "libs/i/w.go": handed("order", "answer")},
			map[string]string{"libs/f/f.go": "package f\n\nimport \"example.com/repo/libs/desk\"\n\nvar asked int\n\nfunc init() { desk.Register(\"first\", func() int { return asked }) }\n", "libs/i/i.go": importsF}, nil, everyDesk, "e2e/a TestTotal: its binary links the package libs/i, which imports " + mp + "libs/f for the first time in libs/i/i.go: libs/f/f.go has an init function"},
		{"into a registry whose setting is refused", map[string]string{"libs/desk/count.go": "package desk\n\nfunc Count() int { return len(commands.entries) }\n"}, map[string]string{"libs/f/f.go": registers, "libs/i/i.go": importsF}, nil, everyDesk, "e2e/a TestTotal: its binary links the package libs/i, which imports " + mp + "libs/f for the first time in libs/i/i.go: libs/f/f.go has an init function"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old := deskTree(c.old)
			updated := maps.Clone(old)
			maps.Copy(updated, c.updated)
			in := deskInput(t, old, updated)
			if c.with != nil {
				c.with(in.Config)
			}
			got, plan := plannedPicks(t, onCall(in))
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q (%q), want %q", got, reasonsOf(plan), c.want)
			}
			test, why, _ := strings.Cut(c.why, ": ")
			if all := allOf(plan, test); !slices.Contains(all, why) {
				t.Errorf("%s: reasons %q, want %q among them", test, all, why)
			}
		})
	}
}

// The level stands at the end of its rule's ladder: it is shadowed once the
// rule is at registration=readers, and a config that lists the first two levels
// keeps it out, but still sees what it would leave out.
func TestTheLevelForEntriesThatActOnCallIsShadowedAfterTheReaders(t *testing.T) {
	t.Parallel()
	in := deskInput(t, deskTree(nil), deskTree(map[string]string{"libs/i/v.go": ordering("total")}))
	for _, ladder := range [][]string{{"readers+probe", "readers", "on-call"}, {"readers+probe", "readers"}} {
		plan, pl := shadowOf(t, withTrust(in, map[testimpact.RuleID][]string{testimpact.RuleRegistration: ladder}), "registration=readers", "")
		if got := slices.Sorted(maps.Keys(pickedIDs(plan))); !slices.Equal(got, everyDesk) {
			t.Errorf("%q: the plan picks %q, want the widest one's %q", ladder, got, everyDesk)
		}
		if want := []string{"e2e/a TestCheap"}; !slices.Equal(pl.Dropped[string(testimpact.RuleRegistration)], want) {
			t.Errorf("%q: registration=readers leaves out %v, want %q", ladder, pl.Dropped, want)
		}
		next := pl.Next[testimpact.RuleRegistration]
		if want := []string{"e2e/a TestTotal", "e2e/b TestOther"}; next.Level != "on-call" || !slices.Equal(next.Dropped, want) || next.BeyondFloor != (len(ladder) == 2) {
			t.Errorf("%q: the next level %+v, want on-call to leave out %q", ladder, next, want)
		}
	}
}
