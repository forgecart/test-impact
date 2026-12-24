// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// A knob is one rule at one narrower level, held against its widest in a
// fixture: the narrower level picks a strict subset of what the widest
// picks, leaves out exactly dropped, ends each reason that only it gives
// with the rule's tag, and keeps each test of controls, which another rule
// picks too, with no reason tagged.
type knob struct {
	name     string
	in       testimpact.Input
	dropped  []string
	controls []string
}

// checkKnob selects in at the widest levels and with rule at level, and
// holds the two plans to what a knob says. It returns both plans.
func checkKnob(t *testing.T, rule testimpact.RuleID, level string, k knob) (wide, narrow testimpact.Plan) {
	t.Helper()
	wide = selectPlan(t, k.in)
	at := k.in
	at.Levels = testimpact.Levels{}.With(rule, level)
	narrow = selectPlan(t, at)
	if wide.Mode == testimpact.ModeFull || narrow.Mode == testimpact.ModeFull {
		t.Fatalf("a plan of every test: %q, %q", wide.Full, narrow.Full)
	}
	wideReasons, narrowReasons := reasonsByTest(wide), reasonsByTest(narrow)
	var dropped []string
	for _, id := range slices.Sorted(maps.Keys(wideReasons)) {
		if _, kept := narrowReasons[id]; !kept {
			dropped = append(dropped, id)
		}
	}
	for id := range narrowReasons {
		if _, ok := wideReasons[id]; !ok {
			t.Errorf("at %s=%s %s is picked, and at the widest it is not", rule, level, id)
		}
	}
	if len(narrowReasons) >= len(wideReasons) || !slices.Equal(dropped, k.dropped) {
		t.Errorf("at %s=%s the plan leaves out %q of the widest plan's %q, want %q left out", rule, level, dropped, slices.Sorted(maps.Keys(wideReasons)), k.dropped)
	}
	tag := " [level " + string(rule) + "=" + level + "]"
	for id, reasons := range narrowReasons {
		for _, reason := range reasons {
			switch only := !slices.Contains(wideReasons[id], reason); {
			case only && !strings.HasSuffix(reason, tag):
				t.Errorf("%s: %q is a reason only %s=%s gives, and does not end with %q", id, reason, rule, level, tag)
			case !only && strings.Contains(reason, "[level "):
				t.Errorf("%s: %q is a reason of the widest plan, and is tagged", id, reason)
			}
		}
	}
	for _, id := range k.controls {
		reasons, ok := narrowReasons[id]
		if !ok {
			t.Errorf("the control %s is not picked at %s=%s", id, rule, level)
		}
		for _, reason := range reasons {
			if strings.Contains(reason, "[level ") {
				t.Errorf("the control %s has the reason %q, which is tagged", id, reason)
			}
		}
	}
	return wide, narrow
}

// reasonsByTest returns every reason of each pick of a plan, by
// "<package> <name>".
func reasonsByTest(p testimpact.Plan) map[string][]string {
	out := map[string][]string{}
	for _, pick := range p.Picks {
		var reasons []string
		for _, at := range pick.All {
			reasons = append(reasons, p.PickReasons[at])
		}
		out[pick.Package+" "+pick.Name] = reasons
	}
	return out
}

// tagged returns the reasons of a plan's picks that end with a level's
// tag, each "<package> <name>: <reason>".
func tagged(p testimpact.Plan) []string {
	var out []string
	for id, reasons := range reasonsByTest(p) {
		for _, reason := range reasons {
			if strings.Contains(reason, "[level ") {
				out = append(out, id+": "+reason)
			}
		}
	}
	slices.Sort(out)
	return out
}

// passedTest is a recorded test that passed, with its time, the functions it
// executed and the files it opened.
func passedTest(pkg, name string, millis int64, funcs []string, read ...string) testimpact.Recorded {
	return testimpact.Recorded{Test: testimpact.Test{Package: pkg, Name: name, Passed: true, Millis: millis, Read: read}, Funcs: funcs}
}

// sometimes=function: a changed function that a test executes only
// sometimes reaches the tests that executed it, and no longer every test
// that executed its package.
func TestSometimesAtFunctionPicksOnlyTheFunctionsOwnTests(t *testing.T) {
	t.Parallel()
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		passedTest("e2e/a", "TestF", 10, []string{"libs/p/p.go#F"}),
		passedTest("e2e/a", "TestG", 10, []string{"libs/p/q.go#G"}),
		passedTest("e2e/a", "TestK", 10, []string{"libs/p/q.go#G"}, "libs/p/testdata/k.json"),
		passedTest("e2e/b", "TestZ", 10, []string{"libs/z/z.go#Z"}),
	}, nil)
	m.Sometimes = []int{slices.Index(m.Funcs, "libs/p/p.go#F")}
	old := map[string]string{
		"libs/p/p.go": "package p\n\nfunc F() int { return 1 }\n", "libs/p/q.go": "package p\n\nfunc G() int { return 1 }\n",
		"libs/p/testdata/k.json": "{}", "libs/z/z.go": "package z\n\nfunc Z() {}\n",
	}
	updated := maps.Clone(old)
	updated["libs/p/p.go"] = "package p\n\nfunc F() int { return 2 }\n"
	updated["libs/p/testdata/k.json"] = "{\"k\": 1}"
	tests := map[string][]string{"e2e/a": {"TestF", "TestG", "TestK"}, "e2e/b": {"TestZ"}}
	for _, k := range []knob{
		{
			name: "a function executed only sometimes",
			in: testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests, Source: source{old: old, updated: updated},
				Changes: []testimpact.Change{{Path: "libs/p/p.go", Status: 'M'}, {Path: "libs/p/testdata/k.json", Status: 'M'}}},
			dropped:  []string{"e2e/a TestG"},
			controls: []string{"e2e/a TestF", "e2e/a TestK"},
		},
		{
			name: "judged from its base",
			in: testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests, Source: source{old: old, updated: updated}, Blocks: true,
				Changes: []testimpact.Change{{Path: "libs/p/p.go", Status: 'M'}, {Path: "libs/p/testdata/k.json", Status: 'M'}}},
			dropped:  []string{"e2e/a TestG"},
			controls: []string{"e2e/a TestF", "e2e/a TestK"},
		},
	} {
		t.Run(k.name, func(t *testing.T) {
			t.Parallel()
			_, narrow := checkKnob(t, testimpact.RuleSometimes, "function", k)
			if got, want := reasonsByTest(narrow)["e2e/a TestF"], []string{"executed libs/p/p.go F, which changed"}; !slices.Equal(got, want) {
				t.Errorf("TestF: %q, want %q", got, want)
			}
		})
	}
}

// staleFixture: TestOld executed F, which a landing since the map's commit
// changed, and G; TestStale executed F alone; TestApart executed Z. The
// change touches the files of change, each with its body; since are the
// files that landed beside libs/p/p.go, each added.
func staleFixture(t *testing.T, change, since map[string]string) testimpact.Input {
	t.Helper()
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		passedTest("e2e/a", "TestOld", 10, []string{"libs/p/p.go#F", "libs/q/q.go#G"}),
		passedTest("e2e/a", "TestStale", 10, []string{"libs/p/p.go#F"}),
		passedTest("e2e/b", "TestApart", 10, []string{"libs/z/z.go#Z"}),
	}, map[string]testimpact.Package{
		"e2e/a": {Imports: []string{"libs/p", "libs/q"}}, "e2e/b": {Imports: []string{"libs/z"}}, "libs/p": {}, "libs/q": {}, "libs/z": {},
	})
	old := map[string]string{
		"libs/p/p.go": "package p\n\nfunc F() int { return 1 }\n", "libs/q/q.go": "package q\n\nfunc G() int { return 1 }\n",
		"libs/z/z.go": "package z\n\nfunc Z() {}\n",
	}
	updated := maps.Clone(old)
	updated["libs/p/p.go"] = "package p\n\nfunc F() int { return 2 }\n"
	in := testimpact.Input{Config: exampleConfig(t), Map: m, Tests: map[string][]string{"e2e/a": {"TestOld", "TestStale"}, "e2e/b": {"TestApart"}},
		Since: []testimpact.Change{{Path: "libs/p/p.go", Status: 'M'}}}
	for _, file := range slices.Sorted(maps.Keys(since)) {
		updated[file] = since[file]
		in.Since = append(in.Since, testimpact.Change{Path: file, Status: 'A'})
	}
	for _, file := range slices.Sorted(maps.Keys(change)) {
		updated[file] = change[file]
		status := byte('A')
		if _, ok := old[file]; ok {
			status = 'M'
		}
		in.Changes = append(in.Changes, testimpact.Change{Path: file, Status: status})
	}
	in.Source = source{old: old, updated: updated}
	return in
}

// stale=came: an older record is picked again only for a file in or under a
// package that came after the map's commit, and no longer for a migration,
// a fixture or the roles.
func TestStaleAtCamePicksAnOlderRecordOnlyForAPackageThatCame(t *testing.T) {
	t.Parallel()
	const migration = "CREATE TABLE marks (id int PRIMARY KEY);\n"
	g := "package q\n\nfunc G() int { return 2 }\n"
	for _, k := range []knob{
		{
			name:     "a migration",
			in:       staleFixture(t, map[string]string{"db/migrations/team/2.sql": migration, "libs/q/q.go": g}, nil),
			dropped:  []string{"e2e/a TestStale"},
			controls: []string{"e2e/a TestOld"},
		},
		{
			name:     "a fixture",
			in:       staleFixture(t, map[string]string{"db/fixtures/team/2.sql": "INSERT INTO marks VALUES (1);\n", "libs/q/q.go": g}, nil),
			dropped:  []string{"e2e/a TestStale"},
			controls: []string{"e2e/a TestOld"},
		},
		{
			name:     "the roles",
			in:       staleFixture(t, map[string]string{"db/roles.sql": "CREATE ROLE app_more;\n", "libs/q/q.go": g}, nil),
			dropped:  []string{"e2e/a TestStale"},
			controls: []string{"e2e/a TestOld"},
		},
	} {
		t.Run(k.name, func(t *testing.T) {
			t.Parallel()
			_, narrow := checkKnob(t, testimpact.RuleStale, "came", k)
			if got, want := reasonsByTest(narrow)["e2e/a TestOld"], []string{"executed libs/q/q.go G, which changed"}; !slices.Equal(got, want) {
				t.Errorf("TestOld: %q, want %q", got, want)
			}
		})
	}
}

// stale=came judges which records are old as the widest level does: only
// which of them are picked again differs. The selection that judges them
// keeps every rule at its widest, sometimes among them.
func TestStaleAtCameJudgesTheSameRecordsOld(t *testing.T) {
	t.Parallel()
	const (
		landed = "executed libs/p/p.go F, which changed"
		spread = "executed the package libs/p, and libs/p/p.go F changed, which a test executes in one run and not in another"
		older  = "its record is older than the code it runs (" + landed + ", since the map's commit), and the change touches "
		came   = "libs/n/m.go in libs/n, a package that came after the map's commit"
		byDB   = "db/migrations/team/2.sql, which reaches a test by what its record says it used of its database, and what its code can come to now is not known: the tree under test holds no Go file of the package e2e/a"
	)
	in := staleFixture(t,
		map[string]string{"libs/n/m.go": "package n\n\nfunc M() int { return N() }\n", "db/migrations/team/2.sql": "CREATE TABLE marks (id int PRIMARY KEY);\n"},
		map[string]string{"libs/n/n.go": "package n\n\nfunc N() int { return 1 }\n"})
	// F is executed only sometimes: at sometimes=function as well, the
	// records of every test that executed its package are old, for the
	// reason of the widest level (spread).
	in.Map.Sometimes = []int{slices.Index(in.Map.Funcs, "libs/p/p.go#F")}
	want := map[string]map[string][2][]string{
		"": {
			"e2e/a TestOld":   {{older + byDB, older + came}, {landed, spread}},
			"e2e/a TestStale": {{older + byDB, older + came}, {landed, spread}},
		},
		"stale=came": {
			"e2e/a TestOld":   {{older + came}, {landed, spread}},
			"e2e/a TestStale": {{older + came}, {landed, spread}},
		},
		"sometimes=function,stale=came": {
			"e2e/a TestOld":   {{older + came}, {landed, spread}},
			"e2e/a TestStale": {{older + came}, {landed, spread}},
		},
	}
	for text, want := range want {
		levels, err := testimpact.ParseLevels(text)
		if err != nil {
			t.Fatalf("levels %q: %v", text, err)
		}
		at := in
		at.Levels = levels
		got := attributed(t, selectPlan(t, at))
		if len(got) != len(want) {
			t.Errorf("%q: picked %q, want %q", text, got, want)
		}
		for test, w := range want {
			if all, stale := got[test][0], got[test][1]; !slices.Equal(all, w[0]) || !slices.Equal(stale, w[1]) {
				t.Errorf("%q: %s: All %q, Stale %q; want %q and %q", text, test, all, stale, w[0], w[1])
			}
		}
	}
}

// registryKnobMap is registryMap with the readers held, and TestC, the
// cheapest of e2e/b, opening e2e/b/testdata/c.json, and TestE, of e2e/b too,
// opening e2e/b/testdata/e.json.
func registryKnobMap(t *testing.T) *testimpact.Map {
	t.Helper()
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		passedTest("e2e/a", "TestA", 30, []string{"libs/i/w.go#init", reader}),
		passedTest("e2e/a", "TestB", 20, nil),
		passedTest("e2e/a", "TestD", 25, []string{"libs/rules/api/hook.go#PassRunner"}),
		passedTest("e2e/b", "TestC", 10, nil, "e2e/b/testdata/c.json"),
		passedTest("e2e/b", "TestE", 40, nil, "e2e/b/testdata/e.json"),
	}, nil)
	linked := []string{mp + "libs/i", mp + "libs/k", mp + "libs/x", mp + "libs/rules/api", mp + "libs/z", "embed", "slices", "sync"}
	m.SetLinked(map[string][]string{"e2e/a": linked, "e2e/b": linked})
	return m
}

// registryKnobInput is a change of the files of edits, each from its first
// body to its second ("" for none), over registryTree and the map m.
func registryKnobInput(t *testing.T, m *testimpact.Map, edits map[string][2]string) testimpact.Input {
	t.Helper()
	old, updated := registryTree(nil), registryTree(nil)
	var changes []testimpact.Change
	for _, file := range slices.Sorted(maps.Keys(edits)) {
		bodies := edits[file]
		status := byte('M')
		switch {
		case bodies[0] == "":
			delete(old, file)
			status = 'A'
		default:
			old[file] = bodies[0]
		}
		updated[file] = bodies[1]
		changes = append(changes, testimpact.Change{Path: file, Status: status})
	}
	return testimpact.Input{Config: exampleConfig(t), Map: m,
		Tests:  map[string][]string{"e2e/a": {"TestA", "TestB", "TestD"}, "e2e/b": {"TestC", "TestE"}},
		Source: source{old: old, updated: updated}, Changes: changes}
}

// registration=readers: an init function that only registers reaches the
// tests that executed a reader, and no longer the cheapest test of each
// binary that links its package.
func TestRegistrationAtReadersPicksOnlyTheReadersTests(t *testing.T) {
	t.Parallel()
	for _, k := range []knob{
		{
			name:     "a new file that registers",
			in:       registryKnobInput(t, registryKnobMap(t), map[string][2]string{"libs/i/w.go": {"", registering("", "", pass)}, "e2e/b/testdata/c.json": {"{}", "{\"c\": 1}"}}),
			dropped:  []string{"e2e/a TestB"},
			controls: []string{"e2e/a TestA", "e2e/b TestC"},
		},
		{
			name: "an argument that changes",
			in: registryKnobInput(t, registryKnobMap(t), map[string][2]string{
				"libs/i/w.go":           {registering("", "", pass), registering("", "", "\trunapi.RegisterHook(x.Name, 2*x.Interval, x.New)\n")},
				"e2e/b/testdata/c.json": {"{}", "{\"c\": 1}"},
			}),
			dropped:  []string{"e2e/a TestB"},
			controls: []string{"e2e/a TestA", "e2e/b TestC"},
		},
	} {
		t.Run(k.name, func(t *testing.T) {
			t.Parallel()
			_, narrow := checkKnob(t, testimpact.RuleRegistration, "readers", k)
			if got := tagged(narrow); len(got) != 0 {
				t.Errorf("tagged reasons %q: registration=readers gives none of its own", got)
			}
		})
	}
}

// startup=probe: what runs when a process starts reaches the cheapest test
// of each binary that links the package, and no longer every test of it.
// The reason the probe gives ends with the rule's tag.
func TestStartupAtProbePicksTheCheapestTestOfEachBinary(t *testing.T) {
	t.Parallel()
	const (
		doesMore = "\trunapi.RegisterHook(x.Name, x.Interval, x.New)\n\tprintln(\"registered\")\n"
		probe    = ": the cheapest test of its binary, for what runs when the binary starts runs in every test of it alike [level startup=probe]"
		e        = "e2e/b/testdata/e.json"
	)
	usesName := "package i\n\nimport (\n\t\"expvar\"\n\n\t\"example.com/repo/libs/x\"\n)\n\nvar _ = expvar.NewString(x.Name)\n"
	// counts is libs/x/x.go with Made, whose result is what count returns:
	// count writes a variable as well.
	counts := "package x\n\nconst Name = \"x\"\n\nconst Interval = 60\n\nfunc New() {}\n\nvar made []string\n\n" +
		"func Made(name string) int { return count(name) }\n\nfunc count(name string) int {\n\tmade = append(made, name)\n\treturn len(made)\n}\n"
	withImports := func(t *testing.T) *testimpact.Map {
		m := registryKnobMap(t)
		m.Packages = map[string]testimpact.Package{"libs/i": {Imports: []string{"libs/k", "libs/rules/api", "libs/x"}}, "libs/x": {}, "libs/k": {}, "libs/rules/api": {}}
		return m
	}
	for _, c := range []struct {
		knob
		why string
	}{
		{
			knob{name: "a new init function", in: registryKnobInput(t, registryKnobMap(t), map[string][2]string{
				"libs/i/w.go": {"", registering("", "", doesMore)}, e: {"{}", "{\"e\": 1}"},
			})},
			"its binary links the package libs/i, which gets a new init function in libs/i/w.go",
		},
		{
			knob{name: "an init function that changed", dropped: []string{"e2e/a TestD"}, controls: []string{"e2e/a TestA", "e2e/b TestE"}, in: registryKnobInput(t, registryKnobMap(t), map[string][2]string{
				"libs/i/w.go": {registering("", "", doesMore), registering("", "", doesMore+"\tprintln(\"twice\")\n")}, e: {"{}", "{\"e\": 1}"},
			})},
			"its binary links the package libs/i, whose init function in libs/i/w.go changed or went and does more than register into a listed registry",
		},
		{
			knob{name: "an import that went from a file with an init function", dropped: []string{"e2e/a TestD"}, controls: []string{"e2e/a TestA", "e2e/b TestE"}, in: registryKnobInput(t, registryKnobMap(t), map[string][2]string{
				"libs/i/w.go": {registering("\t_ \"example.com/repo/libs/k\"\n", "", pass), registering("", "", pass)}, e: {"{}", "{\"e\": 1}"},
			})},
			"its binary links the package libs/i, whose file libs/i/w.go has an init function and an import that went, changed or takes a predeclared name",
		},
		{
			knob{name: "a live initialiser", in: registryKnobInput(t, registryKnobMap(t), map[string][2]string{
				"libs/i/v.go": {"package i\n\nimport \"expvar\"\n\nvar _ = expvar.NewInt(\"x\")\n", "package i\n\nimport \"expvar\"\n\nvar _ = expvar.NewInt(\"y\")\n"}, e: {"{}", "{\"e\": 1}"},
			})},
			"its binary links the package libs/i, and the initialiser of _ in libs/i/v.go changed or is new, and the initialiser of _ is not pure: it calls expvar.NewInt, which is not known to act on its arguments alone",
		},
		{
			knob{name: "a live initialiser that calls a function of the workspace that is not pure", in: registryKnobInput(t, registryKnobMap(t), map[string][2]string{
				"libs/i/v.go": {"package i\n\nimport \"example.com/repo/libs/x\"\n\nvar _ = x.Made(\"x\")\n", "package i\n\nimport \"example.com/repo/libs/x\"\n\nvar _ = x.Made(\"y\")\n"},
				"libs/x/x.go": {counts, counts},
				e:             {"{}", "{\"e\": 1}"},
			})},
			"its binary links the package libs/i, and the initialiser of _ in libs/i/v.go changed or is new, and the initialiser of _ is not pure: it calls x.Made, whose result is not pure: it calls count, which is not known to act on its arguments alone",
		},
		{
			knob{name: "a directive", in: registryKnobInput(t, registryKnobMap(t), map[string][2]string{
				"libs/i/v.go": {"package i\n\nimport _ \"unsafe\"\n\n//go:linkname now runtime.nanotime\nfunc now() int64\n", "package i\n\nimport _ \"unsafe\"\n\n//go:linkname now runtime.walltime\nfunc now() int64\n"},
				e:             {"{}", "{\"e\": 1}"},
			})},
			"its binary links the package libs/i, and a //go: directive of libs/i/v.go changed",
		},
		{
			knob{name: "an old build constraint", in: registryKnobInput(t, registryKnobMap(t), map[string][2]string{
				"libs/i/v.go": {"package i\n\nconst V = 1\n", "// +build linux\n\npackage i\n\nconst V = 1\n"}, e: {"{}", "{\"e\": 1}"},
			})},
			"its binary links the package libs/i, and a build constraint of libs/i/v.go, or a comment that names one, changed",
		},
		{
			knob{name: "an old build constraint of a file with an init function", dropped: []string{"e2e/a TestD"}, controls: []string{"e2e/a TestA", "e2e/b TestE"}, in: registryKnobInput(t, registryKnobMap(t), map[string][2]string{
				"libs/i/w.go": {"// +build linux\n\n" + registering("", "", pass), "// +build !windows\n\n" + registering("", "", pass)}, e: {"{}", "{\"e\": 1}"},
			})},
			"its binary links the package libs/i, and a build constraint of libs/i/w.go, or a comment that names one, changed",
		},
		{
			knob{name: "a live initialiser that names a changed declaration", in: registryKnobInput(t, withImports(t), map[string][2]string{
				"libs/i/v.go": {usesName, usesName},
				"libs/x/x.go": {"package x\n\nconst Name = \"x\"\n\nconst Interval = 60\n\nfunc New() {}\n", "package x\n\nconst Name = \"y\"\n\nconst Interval = 60\n\nfunc New() {}\n"},
				e:             {"{}", "{\"e\": 1}"},
			})},
			"its binary links the package libs/i, and the initialiser of a variable of libs/i/v.go uses Name, changed in libs/x/x.go, and the initialiser of _ is not pure: it calls expvar.NewString, which is not known to act on its arguments alone",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if c.dropped == nil {
				// TestA executed the init function of libs/i/w.go, which is
				// new or no part of the change here.
				c.dropped, c.controls = []string{"e2e/a TestA", "e2e/a TestD"}, []string{"e2e/b TestE"}
			}
			wide, narrow := checkKnob(t, testimpact.RuleStartup, "probe", c.knob)
			if got := reasonsByTest(wide)["e2e/a TestD"]; !slices.Equal(got, []string{c.why}) {
				t.Errorf("at the widest TestD: %q, want %q", got, []string{c.why})
			}
			want := []string{"e2e/a TestB: " + c.why + probe, "e2e/b TestC: " + c.why + probe}
			if got := tagged(narrow); !slices.Equal(got, want) {
				t.Errorf("tagged %q, want %q", got, want)
			}
		})
	}
}

// limits is libs/d/d.go with Limit at limit: Use names it, Twice's
// initialiser names it and UseTwice names Twice; with live, Scaled's
// initialiser calls with it, which runs when a process starts.
func limits(limit int, live bool) string {
	scaled := ""
	if live {
		scaled = "var Scaled = scale(Limit)\n\nfunc scale(n int) int { return n }\n\n"
	}
	return fmt.Sprintf("package d\n\nconst Limit = %d\n\nvar Twice = Limit * 2\n\n%sfunc Use() int { return Limit }\n\nfunc UseTwice() int { return Twice }\n", limit, scaled)
}

// declUsesFixture: libs/d/d.go is limits(5, live); e2e/d's tests executed
// Use, UseTwice and the functions of the package-level variables, and
// TestRead opened e2e/d/testdata/r.json; e2e/t's test file declares a
// variable that names Limit, and only TestTwo of its test functions names
// it.
func declUsesFixture(t *testing.T, live bool, edits map[string]string) testimpact.Input {
	t.Helper()
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		passedTest("e2e/d", "TestUse", 10, []string{"libs/d/d.go#Use"}),
		passedTest("e2e/d", "TestTwice", 10, []string{"libs/d/d.go#UseTwice"}),
		passedTest("e2e/d", "TestVars", 10, []string{"libs/d/d.go#(vars)"}),
		passedTest("e2e/d", "TestRead", 10, []string{"libs/d/d.go#UseTwice"}, "e2e/d/testdata/r.json"),
		passedTest("e2e/t", "TestOne", 10, nil),
		passedTest("e2e/t", "TestTwo", 10, nil),
	}, map[string]testimpact.Package{
		"libs/d": {}, "e2e/d": {Imports: []string{"libs/d"}}, "e2e/t": {Imports: []string{"libs/d"}},
	})
	old := map[string]string{
		"libs/d/d.go":           limits(5, live),
		"e2e/d/d_test.go":       "package d\n\nfunc TestUse(t *testing.T) {}\n\nfunc TestTwice(t *testing.T) {}\n\nfunc TestVars(t *testing.T) {}\n\nfunc TestRead(t *testing.T) {}\n",
		"e2e/d/testdata/r.json": "{}",
		"e2e/t/t_test.go": "package t\n\nimport \"example.com/repo/libs/d\"\n\nvar limit = d.Limit\n\n" +
			"func TestOne(t *testing.T) {}\n\nfunc TestTwo(t *testing.T) { _ = d.Limit }\n",
	}
	updated := maps.Clone(old)
	var changes []testimpact.Change
	for _, file := range slices.Sorted(maps.Keys(edits)) {
		updated[file] = edits[file]
		changes = append(changes, testimpact.Change{Path: file, Status: 'M'})
	}
	return testimpact.Input{Config: fixtureConfig(t), Map: m,
		Tests:  map[string][]string{"e2e/d": {"TestRead", "TestTwice", "TestUse", "TestVars"}, "e2e/t": {"TestOne", "TestTwo"}},
		Source: source{old: old, updated: updated}, Changes: changes}
}

// declUses=direct: a changed declaration reaches the functions that name
// it, its test functions, and the package of a test helper that names it;
// it is followed no further: not to the users of a declaration that names
// it, not to the functions of a package-level variable's initialiser, not
// to what runs at start, and a declaration of a test file that names it
// does not reach its whole package.
func TestDeclUsesAtDirectFollowsNoFurtherThanWhatNamesIt(t *testing.T) {
	t.Parallel()
	for _, k := range []knob{
		{
			// Each test left out has one reason at the widest: TestTwice
			// the users of Twice, TestVars the functions of the variables'
			// initialisers, TestOne the declaration of its test file.
			name:     "a changed constant",
			in:       declUsesFixture(t, false, map[string]string{"libs/d/d.go": limits(6, false), "e2e/d/testdata/r.json": "{\"r\": 1}"}),
			dropped:  []string{"e2e/d TestTwice", "e2e/d TestVars", "e2e/t TestOne"},
			controls: []string{"e2e/d TestRead", "e2e/d TestUse", "e2e/t TestTwo"},
		},
		{
			// At the widest, Scaled's initialiser picks every test whose
			// binary links libs/d as well.
			name:     "a changed constant that an initialiser which runs at start names",
			in:       declUsesFixture(t, true, map[string]string{"libs/d/d.go": limits(6, true), "e2e/d/testdata/r.json": "{\"r\": 1}"}),
			dropped:  []string{"e2e/d TestTwice", "e2e/d TestVars", "e2e/t TestOne"},
			controls: []string{"e2e/d TestRead", "e2e/d TestUse", "e2e/t TestTwo"},
		},
	} {
		t.Run(k.name, func(t *testing.T) {
			t.Parallel()
			_, narrow := checkKnob(t, testimpact.RuleDeclUses, "direct", k)
			if got := tagged(narrow); len(got) != 0 {
				t.Errorf("tagged reasons %q: declUses=direct gives none of its own", got)
			}
		})
	}
	// A helper of a test file that names it still reaches its whole
	// package at declUses=direct.
	helper := declUsesFixture(t, false, map[string]string{"libs/d/d.go": limits(6, false)})
	src := helper.Source.(source)
	for _, tree := range []map[string]string{src.old, src.updated} {
		tree["e2e/t/t_test.go"] = "package t\n\nimport \"example.com/repo/libs/d\"\n\nfunc limit() int { return d.Limit }\n\n" +
			"func TestOne(t *testing.T) {}\n\nfunc TestTwo(t *testing.T) { _ = limit() }\n"
	}
	helper.Levels = testimpact.Levels{DeclUses: "direct"}
	got := reasonsByTest(selectPlan(t, helper))
	whole := "the test file e2e/t/t_test.go of its package uses Limit outside its test functions, changed in libs/d/d.go"
	for _, id := range []string{"e2e/t TestOne", "e2e/t TestTwo"} {
		if !slices.Equal(got[id], []string{whole}) {
			t.Errorf("%s: %q, want %q", id, got[id], []string{whole})
		}
	}
}

// standInInput is the input of a stand-in case (selectStandIn), with the
// ways of its seeded tests.
func standInInput(t *testing.T, c standInCase) testimpact.Input {
	t.Helper()
	m, tests := dbFixture()
	c.edit(m, tests)
	seedWays(m, c.ways)
	before, updated := map[string]string{}, map[string]string{}
	for file, body := range standInFixtures {
		before[file], updated[file] = body, body
	}
	var changes, since []testimpact.Change
	for _, file := range slices.Sorted(maps.Keys(c.change)) {
		updated[file] = c.change[file]
		changes = append(changes, testimpact.Change{Path: file, Status: 'A'})
	}
	for _, file := range slices.Sorted(maps.Keys(c.edits)) {
		before[file], updated[file] = c.edits[file][0], c.edits[file][1]
		changes = append(changes, testimpact.Change{Path: file, Status: 'M'})
	}
	for _, file := range slices.Sorted(maps.Keys(c.since)) {
		before[file], updated[file] = c.since[file][0], c.since[file][1]
		status := byte('M')
		if c.since[file][0] == "" {
			delete(before, file)
			status = 'A'
		}
		since = append(since, testimpact.Change{Path: file, Status: status})
	}
	return testimpact.Input{Map: m, Tests: tests, Changes: changes, Since: since, Source: listed{source{old: before, updated: updated}},
		Config: withArguments(exampleConfig(t), map[string]string{"enable_row_policy": policyDigest()})}
}

// A narrower level leaves tests out and moves no stand-in for Seed: a test
// that only the widest level reaches by code is still none, in the plan and
// in the stale pass, so the stand-in, its reason and the records judged old
// are those of the widest level.
func TestANarrowerLevelMovesNoStandIn(t *testing.T) {
	t.Parallel()
	const (
		migration = "db/migrations/team/2.sql"
		helpers   = "e2e/helpers/helpers.go"
	)
	// TestHolds executed New, which a test executes only sometimes;
	// TestCheap, the cheapest that seeds by the fixtures' rows, executed
	// Old of the same package: only the widest level of sometimes reaches
	// it by code.
	edit := func(m *testimpact.Map, tests map[string][]string) {
		seedingTests(m, tests)
		addFunc(m, helpers+"#New", "TestHolds")
		addFunc(m, helpers+"#Old", "TestCheap")
		m.Sometimes = []int{slices.Index(m.Funcs, helpers+"#New")}
	}
	kit := [2]string{"package helpers\n\nfunc New() int { return 1 }\n\nfunc Old() int { return 1 }\n", "package helpers\n\nfunc New() int { return 2 }\n\nfunc Old() int { return 1 }\n"}
	for _, c := range []struct {
		standInCase
		// dropped are the tests sometimes=function leaves out, nil where
		// it leaves out none; stale whether the plan picks old records.
		dropped []string
		stale   bool
	}{
		{standInCase{name: "the change", edit: edit, change: map[string]string{migration: renameHolds}, edits: map[string][2]string{helpers: kit}}, []string{"e2e/db TestSetupToo"}, false},
		{standInCase{name: "a landing since the map", edit: edit, change: map[string]string{migration: renameHolds}, since: map[string][2]string{helpers: kit}}, nil, true},
		{standInCase{
			name: "the change, and a migration since the map", edit: edit,
			since: map[string][2]string{migration: {"", renameHolds}},
			edits: map[string][2]string{helpers: kit, "db/fixtures/team/1.sql": {standInFixtures["db/fixtures/team/1.sql"], "INSERT INTO task_notes VALUES (2, 2);\n"}},
		}, []string{"e2e/db TestSetupToo"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := standInInput(t, c.standInCase)
			wide := selectPlan(t, in)
			in.Levels = testimpact.Levels{Sometimes: "function"}
			narrow := selectPlan(t, in)
			if c.dropped != nil {
				checkKnob(t, testimpact.RuleSometimes, "function", knob{name: c.name, in: standInInput(t, c.standInCase), dropped: c.dropped, controls: []string{"e2e/db TestCheap", "e2e/db TestHolds"}})
			} else if picks, widest := slices.Sorted(maps.Keys(pickedIDs(narrow))), slices.Sorted(maps.Keys(pickedIDs(wide))); !slices.Equal(picks, widest) {
				t.Errorf("picks %q, want the widest plan's %q", picks, widest)
			}
			if !slices.Equal(narrow.SeedStandIns, wide.SeedStandIns) || !slices.Contains(wide.SeedStandIns, seedStandIn) {
				t.Errorf("stand-ins %q, want the widest plan's %q, %s among them", narrow.SeedStandIns, wide.SeedStandIns, seedStandIn)
			}
			// The records judged old, and why, are the widest plan's.
			wideOld, narrowOld := attributed(t, wide), attributed(t, narrow)
			old := 0
			for id, got := range narrowOld {
				if !slices.Equal(got[1], wideOld[id][1]) {
					t.Errorf("%s: Stale %q, want the widest plan's %q", id, got[1], wideOld[id][1])
				}
				if len(got[1]) > 0 {
					old++
				}
			}
			if (old > 0) != c.stale {
				t.Errorf("%d picks of old records, want any: %v", old, c.stale)
			}
			if got := tagged(narrow); len(got) != 0 {
				t.Errorf("tagged reasons %q: sometimes=function gives none of its own", got)
			}
		})
	}
}

// At declUses=direct, a name that one file's withheld declarations reach
// first is still followed for real where another file of the change
// changes it: the withheld walk claims no name of the real one.
func TestDeclUsesAtDirectFollowsANameTheWithheldWalkReachedFirst(t *testing.T) {
	t.Parallel()
	// a.go's X is named by V's initialiser in b.go; UseV names V. The
	// change touches X, and V's own declaration after it.
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		passedTest("e2e/s", "TestV", 10, []string{"libs/s/c.go#UseV"}),
		passedTest("e2e/s", "TestOther", 10, nil),
	}, map[string]testimpact.Package{"libs/s": {}, "e2e/s": {Imports: []string{"libs/s"}}})
	old := map[string]string{
		"libs/s/a.go": "package s\n\nconst X = 1\n",
		"libs/s/b.go": "package s\n\nvar V = X + 0\n",
		"libs/s/c.go": "package s\n\nfunc UseV() int { return V }\n",
	}
	updated := maps.Clone(old)
	updated["libs/s/a.go"] = "package s\n\nconst X = 2\n"
	updated["libs/s/b.go"] = "package s\n\nvar V = X + 1\n"
	in := testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: map[string][]string{"e2e/s": {"TestOther", "TestV"}},
		Source: source{old: old, updated: updated}, Changes: []testimpact.Change{{Path: "libs/s/a.go", Status: 'M'}, {Path: "libs/s/b.go", Status: 'M'}},
		Levels: testimpact.Levels{DeclUses: "direct"}}
	plan := selectPlan(t, in)
	if got, want := reasonsByTest(plan)["e2e/s TestV"], []string{"executed libs/s/c.go UseV, which uses V, changed in libs/s/b.go"}; !slices.Equal(got, want) {
		t.Errorf("TestV: %q, want %q", got, want)
	}
	if slices.Contains(plan.Unreached, "libs/s/b.go") {
		t.Errorf("unreached %q, want libs/s/b.go reached", plan.Unreached)
	}
}
