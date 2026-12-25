// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The repository of these tests: a kit whose Pool alone reads what the variant
// sets, the code of the migrations, which names nothing of the kit, a helper that
// names Pool in a branch, and the tests of e2e/mig, which all executed Up.
const (
	metKit = "package testdb\n\nimport \"os\"\n\nconst server = \"server\"\n\nfunc Direct() string { return server }\n\n" +
		"func Pool() string {\n\tif proxy := os.Getenv(\"SHOP_TEST_PROXY_URL\"); proxy != \"\" {\n\t\treturn proxy\n\t}\n\treturn server\n}\n\n" +
		"type Kit struct{}\n\nfunc (Kit) Address() string { return Pool() }\n"
	metMigrate  = "package migrate\n\nfunc Up(address string) int { return len(address) }\n\nfunc Down() int { return 1 }\n"
	metMigrated = "package migrate\n\nfunc Up(address string) int { return len(address) + 1 }\n\nfunc Down() int { return 1 }\n"
	metHelp     = "package help\n\nimport \"example.com/repo/libs/testdb\"\n\nvar openers = map[string]func() string{\"pool\": testdb.Pool}\n\n" +
		"func Address(slow bool) string {\n\tif slow {\n\t\treturn testdb.Pool()\n\t}\n\treturn testdb.Direct()\n}\n\n" +
		"func Named(name string) string {\n\tif open := openers[name]; open != nil {\n\t\treturn open()\n\t}\n\treturn \"\"\n}\n"
	metTests = "package mig\n\nimport (\n\t\"testing\"\n\n\t\"example.com/repo/libs/help\"\n\t\"example.com/repo/libs/migrate\"\n\t\"example.com/repo/libs/testdb\"\n)\n\n" +
		"func TestDirect(t *testing.T) { setup(); migrate.Up(testdb.Direct()) }\n\n" +
		"func TestPool(t *testing.T) { migrate.Up(testdb.Pool()) }\n\n" +
		"func TestSometimes(t *testing.T) { migrate.Up(testdb.Direct()) }\n\n" +
		"func TestBranch(t *testing.T) { migrate.Up(help.Address(false)) }\n\n" +
		"func TestTable(t *testing.T) { migrate.Up(help.Named(\"\")) }\n\n" +
		"func TestValue(t *testing.T) { keep(testdb.Pool); migrate.Up(testdb.Direct()) }\n\n" +
		"func TestHelper(t *testing.T) { migrate.Up(own(false)) }\n\n" +
		"func TestFailed(t *testing.T) { migrate.Up(testdb.Direct()) }\n\n" +
		"func TestNew(t *testing.T) { migrate.Up(testdb.Direct()) }\n"
	metHelpers = "package mig\n\nimport \"example.com/repo/libs/testdb\"\n\nfunc setup() int { return 1 }\n\nfunc keep(func() string) {}\n\n" +
		"func own(slow bool) string {\n\tif slow {\n\t\treturn testdb.Pool()\n\t}\n\treturn \"\"\n}\n"
	metHeld     = "package held\n\nimport \"testing\"\n\nfunc TestHeld(t *testing.T) {}\n"
	metProxied  = "//go:build viaproxy\n\npackage mig\n\nimport (\n\t\"testing\"\n\n\t\"example.com/repo/libs/migrate\"\n)\n\nfunc TestProxied(t *testing.T) { migrate.Up(\"\") }\n"
	metVia      = "//go:build viaproxy\n\npackage dial\n\nconst hops = 2\n\nfunc Dial() int { return 2 }\n"
	metNotVia   = "//go:build !viaproxy\n\npackage dial\n\nconst hops = 1\n\nfunc Dial() int { return 1 }\n"
	metBothWays = "package dial\n\nfunc Hops() int { return hops }\n\nfunc Other() int { return 0 }\n"

	metPool = "libs/testdb/testdb.go#Pool"
	metWhy  = "the variable changes the address that Pool returns, and nothing else"
	metUp   = "libs/migrate/migrate.go#Up"
	metDir  = "libs/testdb/testdb.go#Direct"
)

// metInput is the input of a plan of the variant proxy for a change of the
// migrations' Up: the files of edits differ from the map's commit, "" for one that
// went.
func metInput(t *testing.T, tags []string, edits map[string]string) testimpact.Input {
	t.Helper()
	old := map[string]string{
		"libs/testdb/testdb.go": metKit, "libs/migrate/migrate.go": metMigrate, "libs/help/help.go": metHelp, "libs/other/other.go": "package other\n",
		"libs/dial/via.go": metVia, "libs/dial/notvia.go": metNotVia, "libs/dial/dial.go": metBothWays,
		"e2e/mig/mig_test.go": metTests, "e2e/mig/helper_test.go": metHelpers, "e2e/mig/proxied_test.go": metProxied, "e2e/held/held_test.go": metHeld,
		"e2e/dialed/dialed_test.go": "package dialed\n\nimport \"testing\"\n\nfunc TestDialed(t *testing.T) {}\n\nfunc TestHops(t *testing.T) {}\n\nfunc TestAlike(t *testing.T) {}\n",
	}
	failed := passedTest("e2e/mig", "TestFailed", 10, []string{metUp, metDir})
	failed.Passed = false
	dial := []string{"libs/dial/via.go#Dial", "libs/dial/notvia.go#Dial"}
	m := testimpact.Build("c0", "e2e", []string{"libs/testdb/testdb.go#Kit.Address"}, []testimpact.Recorded{
		passedTest("e2e/mig", "TestDirect", 1000, []string{metUp, metDir}),
		passedTest("e2e/mig", "TestPool", 100, []string{metUp, metPool}),
		passedTest("e2e/mig", "TestSometimes", 100, []string{metUp, metDir, metPool}),
		passedTest("e2e/mig", "TestBranch", 100, []string{metUp, metDir, "libs/help/help.go#Address"}),
		passedTest("e2e/mig", "TestTable", 100, []string{metUp, "libs/help/help.go#Named"}),
		passedTest("e2e/mig", "TestValue", 100, []string{metUp, metDir}),
		passedTest("e2e/mig", "TestHelper", 100, []string{metUp}),
		passedTest("e2e/mig", "TestProxied", 100, []string{metUp}),
		failed,
		passedTest("e2e/held", "TestHeld", 100, []string{metUp, metDir}),
		passedTest("e2e/dialed", "TestDialed", 100, append([]string{metUp}, dial...)),
		passedTest("e2e/dialed", "TestHops", 100, []string{metUp, "libs/dial/dial.go#Hops"}),
		passedTest("e2e/dialed", "TestAlike", 500, []string{metUp, "libs/dial/dial.go#Other"}),
		{Holder: true, Test: testimpact.Test{Package: "e2e/held"}, Funcs: []string{metPool}},
	}, map[string]testimpact.Package{
		"libs/testdb": {}, "libs/migrate": {Imports: []string{"libs/testdb"}}, "libs/help": {Imports: []string{"libs/testdb"}}, "libs/dial": {}, "libs/other": {},
		"e2e/mig": {Imports: []string{"libs/help", "libs/migrate", "libs/testdb"}}, "e2e/held": {Imports: []string{"libs/migrate", "libs/testdb"}},
		"e2e/dialed": {Imports: []string{"libs/migrate", "libs/dial"}},
	})
	m.Variants = []string{"proxy"}
	cfg := fixtureConfig(t)
	cfg.Variants = []testimpact.Variant{{Name: "proxy", Tags: tags, Env: []string{"SHOP_TEST_PROXY_URL"}, MetBy: []string{metPool}, Why: metWhy}}
	pass, _ := cfg.ForVariant("proxy")
	in := testimpact.Input{
		Config: pass, Map: m, Blocks: true, MetBy: true,
		Tests: map[string][]string{
			"e2e/mig":  {"TestDirect", "TestPool", "TestSometimes", "TestBranch", "TestTable", "TestValue", "TestHelper", "TestProxied", "TestFailed", "TestNew"},
			"e2e/held": {"TestHeld"}, "e2e/dialed": {"TestDialed", "TestHops", "TestAlike"},
		},
	}
	updated := maps.Clone(old)
	for _, file := range slices.Sorted(maps.Keys(edits)) {
		status := byte('M')
		if _, had := old[file]; !had {
			status = 'A'
		}
		updated[file] = edits[file]
		if edits[file] == "" {
			delete(updated, file)
			status = 'D'
		}
		in.Changes = append(in.Changes, testimpact.Change{Path: file, Status: status})
	}
	in.Source = baseSource{source: source{old: old, updated: updated}, base: old}
	return in
}

// ids returns a plan's picks, each "<package> <name>".
func ids(plan testimpact.Plan) []string {
	var out []string
	for _, pick := range plan.Picks {
		out = append(out, pick.Package+" "+pick.Name)
	}
	return out
}

// metLeft are the tests that a change of Up alone leaves out: each did in the
// first pass what it would do in the second.
var metLeft = []string{"e2e/dialed TestAlike", "e2e/mig TestDirect"}

// A plan of the variant leaves out the picked tests that come to none of the
// functions of metBy, and only those: one that called Pool, in some recordings
// alone too, whose code or helper names it in a branch, in a table or as a value,
// whose holder called it, that failed or is new, that only the variant's build
// holds, or of which a function or a constant is another in that build, stays.
func TestAPlanOfAVariantLeavesOutTheTestsThatMeetNoneOfItsFunctions(t *testing.T) {
	t.Parallel()
	in := metInput(t, []string{"viaproxy"}, map[string]string{"libs/migrate/migrate.go": metMigrated})
	plan := selectPlan(t, in)
	want := []string{
		"e2e/dialed TestDialed", "e2e/dialed TestHops", "e2e/held TestHeld", "e2e/mig TestBranch", "e2e/mig TestFailed", "e2e/mig TestHelper", "e2e/mig TestNew",
		"e2e/mig TestPool", "e2e/mig TestProxied", "e2e/mig TestSometimes", "e2e/mig TestTable", "e2e/mig TestValue",
	}
	if got := ids(plan); plan.Mode != testimpact.ModePicked || !slices.Equal(got, want) {
		t.Errorf("the variant's plan = %s %q, want %q", plan.Mode, got, want)
	}
	if left := plan.MetBy; left == nil || !slices.Equal(left.Tests, metLeft) || left.LeftOut != 2 || left.Millis != 1500 || left.Why != metWhy || !slices.Equal(left.Functions, []string{metPool}) {
		t.Fatalf("the plan says of metBy %+v, want %q left out, 1500 ms", left, metLeft)
	}
	if !plan.MetBy.Holds("e2e/mig TestDirect") || plan.MetBy.Holds("e2e/mig TestPool") || (*testimpact.MetByLeft)(nil).Holds("e2e/mig TestDirect") {
		t.Errorf("Holds does not tell the tests left out from the others")
	}
	if plan.PickedMillis != 1010 {
		t.Errorf("the picks took %d ms, want 1010, those left out not counted", plan.PickedMillis)
	}
	plan.Variant = "proxy"
	var text bytes.Buffer
	plan.Print(&text)
	if line := "metBy of the variant proxy: 2 tests that the change reaches are left out of this pass (2 s as recorded), for they come to none of " + metPool + ": " + metWhy; !strings.Contains(text.String(), line) {
		t.Errorf("the plan prints\n%s\nwant the line %q", text.String(), line)
	}
	written, err := json.Marshal(plan)
	if err != nil || !bytes.Contains(written, []byte(`"metBy":{"functions":["`+metPool+`"],"why":"`+metWhy+`","leftOut":2,"millis":1500,"tests":["e2e/dialed TestAlike","e2e/mig TestDirect"]}`)) {
		t.Errorf("the plan is written %s (%v), want the tests left out named", written, err)
	}

	// Where nothing else is picked, no test runs, and the plan says why.
	in.Tests = map[string][]string{"e2e/mig": {"TestDirect"}}
	if plan = selectPlan(t, in); plan.Mode != testimpact.ModeEmpty || plan.MetBy.LeftOut != 1 {
		t.Errorf("the plan of TestDirect alone = %s %q, %+v; want none to run", plan.Mode, ids(plan), plan.MetBy)
	}
	text.Reset()
	plan.Print(&text)
	if !strings.Contains(text.String(), "no test of 1 runs: metBy leaves out each that the change reaches") {
		t.Errorf("the empty plan prints\n%s", text.String())
	}
}

// Whether TestDirect, which meets the variant nowhere, is left out hangs on every
// reason that it is picked for, and on what the change leads it to.
func TestAReasonThatMayLeadToTheVariantKeepsATest(t *testing.T) {
	t.Parallel()
	const importsHelp = "package migrate\n\nimport \"example.com/repo/libs/help\"\n\nvar _ = help.Named\n\nfunc Up(address string) int { return len(address) + 1 }\n\nfunc Down() int { return 1 }\n"
	cases := []struct {
		name  string
		edits map[string]string
		left  bool
	}{
		{"the code of the migrations", nil, true},
		{"its own body", map[string]string{"e2e/mig/mig_test.go": strings.Replace(metTests, "setup();", "setup(); setup();", 1)}, false},
		{"a helper of a test file, beside the migrations", map[string]string{"e2e/mig/helper_test.go": strings.Replace(metHelpers, "return 1", "return 2", 1)}, false},
		{"another function of the kit that it executes", map[string]string{"libs/testdb/testdb.go": strings.Replace(metKit, "string { return server }", "string { return server + \"\" }", 1)}, false},
		{"a function of the kit that it does not execute", map[string]string{"libs/testdb/testdb.go": strings.Replace(metKit, "return Pool()", "return Pool() + \"\"", 1)}, false},
		{"an import of a package that imports the kit", map[string]string{"libs/migrate/migrate.go": importsHelp}, false},
		{"such an import over one more package", map[string]string{
			"libs/migrate/migrate.go": strings.ReplaceAll(strings.ReplaceAll(importsHelp, "libs/help", "libs/other"), "help.Named", "other.Named"),
			"libs/other/other.go":     "package other\n\nimport \"example.com/repo/libs/help\"\n\nvar Named = help.Named\n",
		}, false},
		{"a test file of the migrations that imports the kit", map[string]string{"libs/migrate/migrate_test.go": "package migrate\n\nimport \"example.com/repo/libs/testdb\"\n\nvar _ = testdb.Pool\n"}, true},
		{"a data file of the kit", map[string]string{"libs/testdb/testdata/a.txt": "a"}, true},
		{"a file of another package that it does not reach", map[string]string{"libs/other/other.go": "package other\n\nfunc Other() {}\n"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			edits := map[string]string{"libs/migrate/migrate.go": metMigrated}
			maps.Copy(edits, c.edits)
			plan := selectPlan(t, metInput(t, nil, edits))
			if left := plan.MetBy.Holds("e2e/mig TestDirect"); left != c.left || slices.Contains(ids(plan), "e2e/mig TestDirect") == c.left {
				t.Errorf("TestDirect is left out: %v (picks %q), want %v", left, ids(plan), c.left)
			}
		})
	}

	// The import that the change takes away counts too: before it, the package led there.
	in := metInput(t, nil, map[string]string{"libs/migrate/migrate.go": metMigrated})
	old := in.Source.(baseSource)
	old.old["libs/migrate/migrate.go"], old.base["libs/migrate/migrate.go"] = importsHelp, importsHelp
	if plan := selectPlan(t, in); plan.MetBy.Holds("e2e/mig TestDirect") {
		t.Errorf("TestDirect is left out, though what it executes imported the kit before the change")
	}
}

// The record of a test that a landing since the map's commit reaches is older than
// the code it runs, though the file decides how every test runs, as a kit often
// does; and one that is not whole says nothing. The test stays.
func TestARecordThatCannotBeTrustedKeepsATest(t *testing.T) {
	t.Parallel()
	landed := strings.Replace(metKit, "string { return server }", "string { return server + \"\" }", 1)
	for _, c := range []struct {
		name string
		edit func(in *testimpact.Input, src baseSource)
		left bool
	}{
		{"nothing landed", func(*testimpact.Input, baseSource) {}, true},
		{"the kit landed", func(in *testimpact.Input, src baseSource) {
			in.Since = []testimpact.Change{{Path: "libs/testdb/testdb.go", Status: 'M'}}
			src.updated["libs/testdb/testdb.go"] = landed
		}, false},
		{"the kit landed, which runs every test", func(in *testimpact.Input, src baseSource) {
			in.Since = []testimpact.Change{{Path: "libs/testdb/testdb.go", Status: 'M'}}
			in.Config.FullRun = append(in.Config.FullRun, testimpact.Rule{Pattern: "libs/testdb/", Why: "the kit"})
			src.updated["libs/testdb/testdb.go"] = landed
		}, false},
		{"a file landed that it does not reach", func(in *testimpact.Input, src baseSource) {
			in.Since = []testimpact.Change{{Path: "libs/other/other.go", Status: 'M'}}
			src.updated["libs/other/other.go"] = "package other\n\nfunc Other() {}\n"
		}, true},
		{"a process it started left no coverage", func(in *testimpact.Input, _ baseSource) {
			recordOf(in, func(t *testimpact.Test) { t.ChildLost = true })
		}, false},
		{"it executed a function the tree no longer has", func(in *testimpact.Input, _ baseSource) {
			recordOf(in, func(t *testimpact.Test) { t.Lost = []string{"libs/other"} })
		}, false},
		{"it failed when it last ran plainly", func(in *testimpact.Input, _ baseSource) {
			recordOf(in, func(t *testimpact.Test) { t.Passed, t.Plain = false, true })
		}, false},
		{"it used a database that a holder may hold", func(in *testimpact.Input, _ baseSource) {
			in.Config.Kit = &testimpact.Kit{Hold: &testimpact.KitHold{}}
			recordOf(in, func(t *testimpact.Test) { t.DB = &testimpact.DBUse{} })
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := metInput(t, nil, map[string]string{"libs/migrate/migrate.go": metMigrated})
			src := in.Source.(baseSource)
			src.base = maps.Clone(src.old)
			c.edit(&in, src)
			for _, landed := range in.Since {
				src.base[landed.Path] = src.updated[landed.Path]
			}
			in.Source = src
			if plan := selectPlan(t, in); plan.MetBy.Holds("e2e/mig TestDirect") != c.left {
				t.Errorf("TestDirect is left out: %v (picks %q), want %v", !c.left, ids(plan), c.left)
			}
		})
	}
}

// recordOf changes the record of TestDirect.
func recordOf(in *testimpact.Input, change func(t *testimpact.Test)) {
	for i := range in.Map.Tests {
		if in.Map.Tests[i].Name == "TestDirect" {
			change(&in.Map.Tests[i])
		}
	}
}

// A method of metBy is met by its name after a dot, in whatever package stands, for
// a value may be handed to one that does not import the kit.
func TestAMethodOfMetByIsMetByItsName(t *testing.T) {
	t.Parallel()
	for body, left := range map[string]bool{
		"package migrate\n\nfunc Up(address string) int { return len(address) }\n\nfunc Down() int { return 1 }\n":                                                                                                                                true,
		"package migrate\n\ntype kit interface{ Address() string }\n\nvar held kit\n\nfunc Up(address string) int {\n\tif address == \"\" && held != nil {\n\t\treturn len(held.Address())\n\t}\n\treturn 0\n}\n\nfunc Down() int { return 1 }\n": false,
	} {
		in := metInput(t, nil, map[string]string{"libs/migrate/migrate.go": strings.Replace(body, "return", "_ = 1; return", 1)})
		src := in.Source.(baseSource)
		src.old["libs/migrate/migrate.go"] = body
		in.Config.Variants[0].MetBy = []string{"libs/testdb/testdb.go#Kit.Address"}
		place := slices.Index(in.Map.Funcs, "libs/testdb/testdb.go#Kit.Address")
		for i := range in.Map.Tests {
			if in.Map.Tests[i].Name == "TestPool" {
				in.Map.Tests[i].Executed = append(in.Map.Tests[i].Executed, place)
				slices.Sort(in.Map.Tests[i].Executed)
			}
		}
		if plan := selectPlan(t, in); plan.MetBy.Holds("e2e/mig TestDirect") != left || plan.MetBy.Holds("e2e/mig TestPool") {
			t.Errorf("of the code %q metBy leaves out %+v, want TestDirect %v and never TestPool", body, plan.MetBy, left)
		}
	}
}

// Without the key, in the plan of another pass or of a recording, and where the
// functions cannot be asked of the map, no test is left out; the last says why.
func TestAPlanThatMetByDoesNotTouch(t *testing.T) {
	t.Parallel()
	edits := map[string]string{"libs/migrate/migrate.go": metMigrated}
	without := metInput(t, nil, edits)
	without.Config.Variants[0].MetBy = nil
	want := selectPlan(t, without)
	if len(want.Picks) != 14 || want.MetBy != nil {
		t.Fatalf("the plan without the key picks %q, %+v; want every test", ids(want), want.MetBy)
	}
	same := func(name string, in testimpact.Input, note string) {
		t.Helper()
		plan := selectPlan(t, in)
		if !slices.Equal(ids(plan), ids(want)) || plan.MetBy != nil {
			t.Errorf("%s: the plan picks %q and says %+v, want it as without the key", name, ids(plan), plan.MetBy)
		}
		said := slices.ContainsFunc(plan.Notes, func(n string) bool {
			return strings.Contains(n, "metBy of the variant proxy is not used in this plan") && strings.Contains(n, note)
		})
		if said != (note != "") {
			t.Errorf("%s: the plan notes %q, want %q of metBy", name, plan.Notes, note)
		}
	}
	recording := metInput(t, nil, edits)
	recording.MetBy = false
	same("a plan of a recording", recording, "")
	plain := metInput(t, nil, edits)
	cfg := *fixtureConfig(t)
	cfg.Variants = plain.Config.Variants
	plain.Config = &cfg
	same("the plain pass", plain, "")
	unheld := metInput(t, nil, edits)
	unheld.Config.Variants[0].MetBy = []string{metPool, "libs/testdb/testdb.go#Kit.Address"}
	same("a function no test came to", unheld, "the map holds no test that came to libs/testdb/testdb.go#Kit.Address")
	renamed := maps.Clone(edits)
	renamed["libs/testdb/testdb.go"] = strings.ReplaceAll(metKit, "Pool", "Proxied")
	same("a function that was renamed", metInput(t, nil, renamed), "the tree under test declares no "+metPool)

	whole := maps.Clone(edits)
	whole["libs/other/other.go"] = "package other\n\nfunc Other() {}\n"
	full := metInput(t, nil, whole)
	full.Config.FullRun = []testimpact.Rule{{Pattern: "libs/other/", Why: "it is so"}}
	if plan := selectPlan(t, full); plan.Mode != testimpact.ModeFull || plan.MetBy != nil || len(plan.Instead.Picks) != 14 {
		t.Errorf("a plan of every test = %s, %+v, instead of %+v; want metBy to leave out nothing", plan.Mode, plan.MetBy, plan.Instead)
	}
}

// What metBy leaves out no level of a rule left out: a narrower level leaves out
// the same tests by it, and names none of them among its own.
func TestWhatMetByLeavesOutIsNoLevels(t *testing.T) {
	t.Parallel()
	in := metInput(t, nil, map[string]string{"libs/migrate/migrate.go": metMigrated})
	in.Map.Sometimes = []int{slices.Index(in.Map.Funcs, metUp)}
	in.Config.Trust = testimpact.Trust{Mode: testimpact.TrustOn, Ladders: map[testimpact.RuleID][]string{testimpact.RuleSometimes: {"package", "function"}}}
	widest := selectPlan(t, in)
	shared := testimpact.Levels{}.With(testimpact.RuleSometimes, "function")
	plan, _ := testimpact.OnLevels(in, widest, shared, nil, "", nil)
	if !plan.MetBy.Holds("e2e/mig TestDirect") || slices.Contains(ids(plan), "e2e/mig TestDirect") {
		t.Errorf("the plan at the level leaves out %+v by metBy, want TestDirect", plan.MetBy)
	}
	for rule, tests := range plan.Levels.Dropped {
		if slices.Contains(tests, "e2e/mig TestDirect") {
			t.Errorf("the level of %s counts TestDirect as left out by it", rule)
		}
	}
}

// Where a gate in shadow ran every test of the pass, a failed test that metBy left
// out is a MISS, and its line says what left it out; so is that of a package that
// failed as a whole and of which it left out a test.
func TestCompareSaysWhatMetByLeftOut(t *testing.T) {
	t.Parallel()
	plan := testimpact.Plan{Module: "e2e", Variant: "proxy", Mode: testimpact.ModeEmpty, Tests: 3, MetBy: &testimpact.MetByLeft{Functions: []string{metPool}, Tests: []string{"e2e/mig TestDirect"}}}
	missed := testimpact.Failure{Package: "e2e/mig", Name: "TestDirect"}
	shadow := testimpact.Compare(plan, []testimpact.Failure{missed, {Package: "e2e/mig", Name: "TestPool"}, {Package: "e2e/mig"}})
	if len(shadow.Missed) != 3 || !slices.Equal(shadow.LeftByMetBy, []testimpact.Failure{missed, {Package: "e2e/mig"}}) || shadow.LevelsMissed != nil {
		t.Errorf("Compare = %+v, want three missed, TestPool alone not by metBy", shadow)
	}
	var printed, summary bytes.Buffer
	shadow.Print(&printed)
	shadow.Markdown(&summary)
	const said = ": metBy of the variant proxy left it out of that pass, as a test that comes to none of " + metPool + "\n"
	if !strings.Contains(printed.String(), "MISS e2e/mig TestDirect: it failed, and the plan had not picked it"+said) || !strings.Contains(printed.String(), "MISS e2e/mig TestPool: it failed, and the plan had not picked it\n") || !strings.Contains(summary.String(), "- MISS `e2e/mig TestDirect`"+said) {
		t.Errorf("printed\n%s\nand in the summary\n%s", printed.String(), summary.String())
	}
}

// The gate's plan that left a failed test out by metBy is evidence against no rule,
// though its levels were narrower than the widest.
func TestAFailureThatMetByLeftOutIsNoRules(t *testing.T) {
	t.Parallel()
	plan := testimpact.GuiltyPlan{Effective: map[testimpact.RuleID]string{testimpact.RuleSometimes: "function"}, MetBy: "metBy left it out"}
	if class, rules, why := plan.Attribute("e2e/a TestF"); class != testimpact.ClassMetBy || rules != nil || !strings.Contains(why, "metBy left it out") {
		t.Errorf("Attribute = %s %v %q, want the class %s and no rule", class, rules, why, testimpact.ClassMetBy)
	}
	plan.Ran, plan.FailedThere = true, true
	if class, _, _ := plan.Attribute("e2e/a TestF"); class != testimpact.ClassLandedRed {
		t.Errorf("Attribute of a test that its gate ran = %s, want %s", class, testimpact.ClassLandedRed)
	}
}
