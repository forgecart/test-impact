// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forgecart/test-impact"
)

// storeServices says what a service of the store is: its code lies in libs, its
// tables in db and the file that puts it into the program in services/server, all
// under its name. The tests of payments lie with those of billing.
func storeServices() *testimpact.Related {
	return &testimpact.Related{
		Sources: []string{"libs/{name}/", "db/{name}.sql", "services/server/setup_{name}.go", "services/server/setup_{name}_*"},
		Tests:   []string{"e2e/{name}/"},
		Except:  []string{"shared", "harness"},
		Services: map[string]testimpact.Service{
			"payments": {Tests: []string{"e2e/billing/"}},
			"site":     {Sources: []string{"site/"}, Tests: []string{"e2e/harness/site/"}},
		},
		Always: []string{"e2e/tenants"},
	}
}

// storePackages are the test packages of the store, each of twenty tests.
var storePackages = []string{"e2e/billing", "e2e/harness", "e2e/orders", "e2e/stock", "e2e/tenants"}

const (
	storeStart = "services/server/start.go"
	storeCheck = "libs/orders/check.go"
	storeTotal = "libs/orders/total.go"
)

// store is a workspace whose every end-to-end test starts the whole program: each of
// the hundred tests executed Start and what the start calls of orders, Check. Ten
// tests of orders executed Total too, and one test of stock. Each took two minutes.
func store() (*testimpact.Map, map[string]string) {
	tree := map[string]string{
		storeStart:                        "package server\n\nimport \"example.com/repo/libs/orders\"\n\nfunc Start() int { return orders.Check() }\n",
		storeCheck:                        "package orders\n\nfunc Check() int { return 1 }\n",
		storeTotal:                        "package orders\n\nfunc Total() int { return 1 }\n",
		"libs/orders/README.md":           "orders",
		"libs/billing/bill.go":            "package billing\n\nfunc Bill() int { return 1 }\n",
		"libs/shared/clock.go":            "package shared\n\nfunc Now() int { return 1 }\n",
		"libs/payments/pay.go":            "package payments\n\nfunc Pay() int { return 1 }\n",
		"services/server/setup_orders.go": "package server\n\nfunc setupOrders() int { return 1 }\n",
	}
	var recorded []testimpact.Recorded
	for _, pkg := range storePackages {
		name := pkg[strings.LastIndex(pkg, "/")+1:]
		var file strings.Builder
		file.WriteString("package " + name + "\n\nimport \"testing\"\n")
		for at := range 20 {
			test := fmt.Sprintf("Test%s%02d", strings.ToUpper(name[:1])+name[1:], at)
			file.WriteString("\nfunc " + test + "(t *testing.T) {}\n")
			funcs := []string{storeStart + "#Start", storeCheck + "#Check", "libs/shared/clock.go#Now", "services/server/setup_orders.go#setupOrders"}
			if pkg == "e2e/orders" && at < 10 || test == "TestStock07" {
				funcs = append(funcs, storeTotal+"#Total")
			}
			recorded = append(recorded, passedTest(pkg, test, 120_000, funcs))
		}
		tree[pkg+"/"+name+"_test.go"] = file.String()
	}
	return testimpact.Build("c0", "e2e", nil, recorded, importersIn(tree)), tree
}

// storeInput is what a plan of the change of the store into another tree is made of:
// edits gives files another text, "" for one that goes.
func storeInput(t *testing.T, edits map[string]string) testimpact.Input {
	t.Helper()
	m, tree := store()
	updated := treeWith(tree, edits)
	cfg := fixtureConfig(t)
	cfg.Related = storeServices()
	return testimpact.Input{Config: cfg, Map: m, Tests: testsOf(m), Source: source{old: tree, updated: updated}, Changes: changesBetween(tree, updated)}
}

// changed is a file of the store with another number in it.
func changed(t *testing.T, file string) string {
	t.Helper()
	_, tree := store()
	after := strings.Replace(tree[file], "return 1", "return 2", 1)
	if after == tree[file] {
		t.Fatalf("%s holds no number to change", file)
	}
	return after
}

// byPackage counts tests, each "<package> <name>", by package.
func byPackage(ids []string) map[string]int {
	count := map[string]int{}
	for _, id := range ids {
		pkg, _, _ := strings.Cut(id, " ")
		count[pkg]++
	}
	return count
}

// A narrowed plan keeps the tests of the services that the change touches, those
// that a reason picks for which few others are picked, and the packages that always
// run. It names the services, the reasons that are common, and each test left out.
func TestAPlanIsNarrowedToTheTestsRelatedToItsChange(t *testing.T) {
	t.Parallel()
	const check = "executed " + storeCheck + " Check, which changed"
	for _, c := range []struct {
		name     string
		edits    map[string]string
		services []string
		stay     map[string]int
		common   []testimpact.CommonReason
	}{
		{
			"what a service does at start", map[string]string{storeCheck: changed(t, storeCheck)},
			[]string{"orders"}, map[string]int{"e2e/orders": 20, "e2e/tenants": 20}, []testimpact.CommonReason{{Reason: check, Tests: 100}},
		},
		{
			"and what one test of another executed", map[string]string{storeCheck: changed(t, storeCheck), storeTotal: changed(t, storeTotal)},
			[]string{"orders"}, map[string]int{"e2e/orders": 20, "e2e/stock": 1, "e2e/tenants": 20}, []testimpact.CommonReason{{Reason: check, Tests: 100}},
		},
		{
			"code that all stand on beside it", map[string]string{storeStart: changed(t, storeCheck) + "\nfunc Start() int { return 2 }\n", storeCheck: changed(t, storeCheck)},
			[]string{"orders"}, map[string]int{"e2e/orders": 20, "e2e/tenants": 20},
			[]testimpact.CommonReason{{Reason: check, Tests: 100}, {Reason: "executed " + storeStart + " Start, which changed", Tests: 100}},
		},
		{
			"a file that puts the service into the program", map[string]string{"services/server/setup_orders.go": changed(t, "services/server/setup_orders.go")},
			[]string{"orders"}, map[string]int{"e2e/orders": 20, "e2e/tenants": 20},
			[]testimpact.CommonReason{{Reason: "executed services/server/setup_orders.go setupOrders, which changed", Tests: 100}},
		},
		{
			"two services, one by a file that reaches no test", map[string]string{storeCheck: changed(t, storeCheck), "libs/billing/bill.go": changed(t, "libs/billing/bill.go")},
			[]string{"billing", "orders"}, map[string]int{"e2e/billing": 20, "e2e/orders": 20, "e2e/tenants": 20}, []testimpact.CommonReason{{Reason: check, Tests: 100}},
		},
		{
			"a service whose tests lie with those of another", map[string]string{storeCheck: changed(t, storeCheck), "libs/payments/pay.go": ""},
			[]string{"orders", "payments"}, map[string]int{"e2e/billing": 20, "e2e/orders": 20, "e2e/tenants": 20}, []testimpact.CommonReason{{Reason: check, Tests: 100}},
		},
		{
			"a file by its name, moved to another service", map[string]string{storeCheck: changed(t, storeCheck), "db/stock.sql": "SELECT 1;"},
			[]string{"orders", "stock"}, map[string]int{"e2e/orders": 20, "e2e/stock": 20, "e2e/tenants": 20}, []testimpact.CommonReason{{Reason: check, Tests: 100}},
		},
		{
			"a test file of shared code", map[string]string{storeCheck: changed(t, storeCheck), "e2e/harness/more_test.go": "package harness\n\nfunc helper() {}\n"},
			[]string{"orders"}, map[string]int{"e2e/harness": 20, "e2e/orders": 20, "e2e/tenants": 20}, []testimpact.CommonReason{{Reason: check, Tests: 100}},
		},
		{
			"a test file of a folder that two services have tests in", map[string]string{storeCheck: changed(t, storeCheck), "e2e/billing/more_test.go": "package billing\n\nfunc helper() {}\n"},
			[]string{"billing", "orders"}, map[string]int{"e2e/billing": 20, "e2e/orders": 20, "e2e/tenants": 20}, []testimpact.CommonReason{{Reason: check, Tests: 100}},
		},
		{
			"a service without a test, by files that reach none", map[string]string{storeCheck: changed(t, storeCheck), "libs/refunds/refund.go": "package refunds\n", "site/index.html": "<p>"},
			[]string{"orders"}, map[string]int{"e2e/orders": 20, "e2e/tenants": 20}, []testimpact.CommonReason{{Reason: check, Tests: 100}},
		},
		{
			"a test file that went", map[string]string{storeCheck: changed(t, storeCheck), "e2e/stock/gone_test.go": ""},
			[]string{"orders", "stock"}, map[string]int{"e2e/orders": 20, "e2e/stock": 20, "e2e/tenants": 20}, []testimpact.CommonReason{{Reason: check, Tests: 100}},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := storeInput(t, c.edits)
			if _, gone := c.edits["e2e/stock/gone_test.go"]; gone {
				in.Changes = append(in.Changes, testimpact.Change{Path: "e2e/stock/gone_test.go", Status: 'D'})
			}
			plan := selectPlan(t, in)
			before, millis := pickedIDs(plan), plan.PickedMillis
			if whole := plan.Relate(in); whole != "" {
				t.Fatalf("the plan stays as it is: %s", whole)
			}
			stay := slices.Sorted(maps.Keys(pickedIDs(plan)))
			if got := byPackage(stay); !maps.Equal(got, c.stay) {
				t.Errorf("stay %v, want %v", got, c.stay)
			}
			left := plan.Related
			if !slices.Equal(left.Services, c.services) || !slices.Equal(left.Common, c.common) {
				t.Errorf("services %q for %+v, want %q for %+v", left.Services, left.Common, c.services, c.common)
			}
			if all := append(stay, left.LeftOut...); len(all) != len(before) || left.Picked != len(before) || left.PickedMillis != millis {
				t.Errorf("%d stay and %d are left out of %d (%d ms), which picked %d (%d ms)", len(stay), len(left.LeftOut), left.Picked, left.PickedMillis, len(before), millis)
			}
			for _, id := range left.LeftOut {
				if !before[id] || slices.Contains(stay, id) {
					t.Errorf("%s is left out, and picked before: %v, now: %v", id, before[id], slices.Contains(stay, id))
				}
			}
			if want := int64(len(stay)) * 120_000; plan.PickedMillis != want {
				t.Errorf("the picks took %d ms, want %d", plan.PickedMillis, want)
			}
		})
	}
}

// A plan that cannot be narrowed with certainty, or that is short in any case, is
// the one that was made, byte for byte, and Relate says why.
func TestAPlanInDoubtStaysAsItIs(t *testing.T) {
	t.Parallel()
	check := map[string]string{storeCheck: changed(t, storeCheck)}
	for _, c := range []struct {
		name  string
		edits map[string]string
		more  func(in *testimpact.Input)
		why   string
	}{
		{"no section", check, func(in *testimpact.Input) { in.Config.Related = nil }, "the config has no section related"},
		{"shared code alone", map[string]string{"libs/shared/clock.go": changed(t, "libs/shared/clock.go")}, nil, "no changed file that reaches a test is of a service"},
		{"a file of no pattern", map[string]string{storeStart: changed(t, "libs/shared/clock.go")}, nil, "no changed file that reaches a test is of a service"},
		{
			"shared code beside a file of a service that reaches no test", map[string]string{"libs/shared/clock.go": changed(t, "libs/shared/clock.go"), "libs/orders/README.md": "more"},
			nil, "no changed file that reaches a test is of a service",
		},
		{"a service without a test", check, func(in *testimpact.Input) { in.Config.Related.Tests = []string{"e2e/s{name}/"} }, "libs/orders/check.go is of the service orders, which has no test in e2e: "},
		{"a named service without a test", map[string]string{storeCheck: changed(t, storeCheck), storeStart: changed(t, storeCheck)}, func(in *testimpact.Input) {
			in.Config.Related.Services["site"] = testimpact.Service{Sources: []string{storeStart}}
		}, "services/server/start.go is of the service site, which has no test in e2e: "},
		{"no more than the least time", check, func(in *testimpact.Input) { in.Config.Related.WholeUpTo = 200 * time.Minute }, "its tests took 12000 s when they were recorded, no more than related.wholeUpTo (12000 s)"},
		{"no more than the neutral least time", check, func(in *testimpact.Input) {
			for i := range in.Map.Tests {
				in.Map.Tests[i].Millis = 60_000
			}
		}, "its tests took 6000 s when they were recorded, no more than related.wholeUpTo (6000 s)"},
		{"reasons that are not common", check, func(in *testimpact.Input) {
			in.Config.Related.Share = 100
			in.Tests["e2e/stock"] = append(in.Tests["e2e/stock"], "TestNew")
		}, "each picked test is related to the change"},
		{"nothing but what always runs", check, func(in *testimpact.Input) {
			in.Config.Related.Always = []string{"e2e/tenants"}
			in.Map.Tests = slices.DeleteFunc(in.Map.Tests, func(t testimpact.Test) bool { return t.Package == "e2e/orders" && t.Name != "TestOrders00" })
			in.Map.Tests[slices.IndexFunc(in.Map.Tests, func(t testimpact.Test) bool { return t.Package == "e2e/orders" })].Executed = nil
			in.Tests["e2e/orders"] = []string{"TestOrders00"}
		}, "no picked test is related to the change alone"},
		{"a module without a test of a service", check, func(in *testimpact.Input) {
			in.Config.Related.Tests, in.Config.Related.Services = []string{"scenarios/{name}/"}, nil
		}, "no test of e2e is of a service"},
		{"a package that always runs and is not there", check, func(in *testimpact.Input) { in.Config.Related.Always = []string{"libs/x", "e2e/tenant"} }, "e2e/tenant of related.always has no test"},
		{"a plan of every test", check, func(in *testimpact.Input) { in.Config.FullRun = []testimpact.Rule{{Pattern: "libs/orders/", Why: "x"}} }, "the plan is full"},
		{"a plan of no test", map[string]string{"libs/billing/bill.go": changed(t, "libs/billing/bill.go")}, nil, "the plan is empty"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := storeInput(t, c.edits)
			if c.more != nil {
				c.more(&in)
			}
			plan := selectPlan(t, in)
			before, err := json.Marshal(plan)
			if err != nil {
				t.Fatalf("marshal the plan: %v", err)
			}
			if got := plan.Relate(in); !strings.HasPrefix(got, c.why) {
				t.Errorf("the plan stays as it is for %q, want %q", got, c.why)
			}
			after, err := json.Marshal(plan)
			if err != nil {
				t.Fatalf("marshal the plan: %v", err)
			}
			if !bytes.Equal(after, before) {
				t.Errorf("the plan is\n%.900s\nwant it as it was\n%.900s", after, before)
			}
		})
	}
}

// A plan read from a file holds the first reason of a pick alone, and what else
// picked the test is not known.
func TestAPlanWithoutEveryReasonStaysAsItIs(t *testing.T) {
	t.Parallel()
	in := storeInput(t, map[string]string{storeCheck: changed(t, storeCheck)})
	made := selectPlan(t, in)
	data, err := json.Marshal(made)
	if err != nil {
		t.Fatalf("marshal the plan: %v", err)
	}
	var read testimpact.Plan
	if err := json.Unmarshal(data, &read); err != nil {
		t.Fatalf("read the plan: %v", err)
	}
	dropped := selectPlan(t, in)
	dropped.DropAttribution()
	for name, plan := range map[string]testimpact.Plan{"read from a file": read, "without its reasons": dropped} {
		if got, want := plan.Relate(in), "the plan does not hold every reason of its picks"; got != want || plan.Related != nil {
			t.Errorf("%s: the plan stays as it is for %q, want %q", name, got, want)
		}
	}
}

// A test whose record does not tell what it does stays, however many there are.
func TestATestWithoutAWholeRecordStaysInANarrowedPlan(t *testing.T) {
	t.Parallel()
	// All tests of stock and billing, four of ten, have the doubt.
	doubted := func(t testimpact.Test) bool { return t.Package == "e2e/stock" || t.Package == "e2e/billing" }
	for name, doubt := range map[string]func(t *testimpact.Test){
		"it failed":                     func(t *testimpact.Test) { t.Passed = false },
		"it skipped itself":             func(t *testimpact.Test) { t.Skipped = true },
		"it failed after its recording": func(t *testimpact.Test) { t.Passed, t.Plain = false, true },
		"it skipped itself after it":    func(t *testimpact.Test) { t.Skipped, t.Plain = true, true },
		"it opened too many files":      func(t *testimpact.Test) { t.ReadsLost = true },
		"a process of it was lost":      func(t *testimpact.Test) { t.ChildLost = true },
		"it holds a database, and no catalog says what of it": func(t *testimpact.Test) {
			t.DB = &testimpact.DBUse{}
		},
		"it is new": nil,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			in := storeInput(t, map[string]string{storeCheck: changed(t, storeCheck), "db/orders.sql": "SELECT 1;"})
			in.Config.Database.Migrations = []string{"db/"}
			if doubt == nil {
				in.Map.Tests = slices.DeleteFunc(in.Map.Tests, doubted)
			}
			for i := range in.Map.Tests {
				if doubt != nil && doubted(in.Map.Tests[i]) {
					doubt(&in.Map.Tests[i])
				}
			}
			in.Config.Related.WholeUpTo = time.Minute
			plan := selectPlan(t, in)
			if whole := plan.Relate(in); whole != "" {
				t.Fatalf("the plan stays as it is: %s", whole)
			}
			want := map[string]int{"e2e/billing": 20, "e2e/orders": 20, "e2e/stock": 20, "e2e/tenants": 20}
			if got := byPackage(slices.Collect(maps.Keys(pickedIDs(plan)))); !maps.Equal(got, want) {
				t.Errorf("stay %v, want %v", got, want)
			}
		})
	}
}

// A reason is common from Share percent of all tests on, and not one test before.
func TestAReasonIsCommonFromItsShareOn(t *testing.T) {
	t.Parallel()
	// Eleven of the hundred tests executed Total: ten of orders, and one of stock.
	for share, stays := range map[int]bool{11: false, 12: true} {
		in := storeInput(t, map[string]string{storeCheck: changed(t, storeCheck), storeTotal: changed(t, storeTotal)})
		in.Config.Related.Share = share
		plan := selectPlan(t, in)
		if whole := plan.Relate(in); whole != "" {
			t.Fatalf("a share of %d: the plan stays as it is: %s", share, whole)
		}
		if got := pickedIDs(plan)["e2e/stock TestStock07"]; got != stays {
			t.Errorf("a share of %d percent: the test stays: %v, want %v", share, got, stays)
		}
	}
}

// A test that stands for others in Seed stays: they are not picked for it.
func TestAStandInStaysInANarrowedPlan(t *testing.T) {
	t.Parallel()
	in := storeInput(t, map[string]string{storeCheck: changed(t, storeCheck)})
	plan := selectPlan(t, in)
	plan.SeedStandIns = []string{"e2e/billing TestBilling05"}
	if whole := plan.Relate(in); whole != "" {
		t.Fatalf("the plan stays as it is: %s", whole)
	}
	if got, want := byPackage(slices.Collect(maps.Keys(pickedIDs(plan)))), map[string]int{"e2e/billing": 1, "e2e/orders": 20, "e2e/tenants": 20}; !maps.Equal(got, want) || !pickedIDs(plan)["e2e/billing TestBilling05"] {
		t.Errorf("stay %v, want %v with the stand-in", got, want)
	}
}

// What makes a reason common is what it says to all of its tests alike. That the
// packages of a program may start in another order is worded for each test binary,
// and that a changed name of the harness is used, for each test file: neither makes
// a few tests of each.
func TestAReasonWordedForEachPackageIsOneReason(t *testing.T) {
	t.Parallel()
	// Each binary links a package of its own beside libs/a and libs/z, and starts it
	// between the two: libs/a starts after it, once it imports libs/z.
	names := []string{"b", "c", "d", "e", "f", "g"}
	old := map[string]string{
		"libs/log/log.go": "package log\n\nvar Order []string\n", "libs/a/a.go": noting("a", ""), "libs/z/z.go": noting("z", ""),
		"e2e/harness/harness.go": "package harness\n\nconst Wait = 5\n",
	}
	for _, name := range names {
		old["libs/"+name+"/"+name+".go"] = noting(name, "")
		old["e2e/"+name+"/"+name+"_test.go"] = "package " + name + "\n\nimport (\n\t\"testing\"\n\n\t\"example.com/repo/e2e/harness\"\n\t_ \"example.com/repo/libs/a\"\n\t_ \"example.com/repo/libs/" + name + "\"\n\t_ \"example.com/repo/libs/z\"\n)\n\n" +
			"func wait() int { return harness.Wait }\n\nfunc TestOne(t *testing.T) { _ = wait() + 1 }\n\nfunc TestTwo(t *testing.T) { _ = wait() + 1 }\n"
	}
	src := toolchain{source: source{old: old}}
	var recorded []testimpact.Recorded
	links, packages := map[string][]string{}, importersIn(old)
	for _, name := range names {
		pkg := "e2e/" + name
		packages[pkg] = testimpact.Package{Imports: []string{"e2e/harness"}}
		recorded = append(recorded, passedTest(pkg, "TestOne", 10, nil), passedTest(pkg, "TestTwo", 10, nil))
		links[pkg] = linkedBy(src, old, pkg)
	}
	const (
		mine  = "e2e/b/b_test.go"
		order = "its binary links the package libs/a, which imports " + mp + "libs/z, a package that the binary links already, for the first time in libs/a/a.go"
	)
	for _, c := range []struct {
		name  string
		edits map[string]string
		// words are in the reason of each test, which counts by cause.
		words, cause string
	}{
		{"the order the packages start in", map[string]string{"libs/a/a.go": noting("a", "", mp+"libs/z")}, order + ": the packages may start in another order: ", order},
		{
			"a name of the harness", map[string]string{"e2e/harness/harness.go": "package harness\n\nconst Wait = 6\n"},
			" of its package uses Wait outside its test functions, changed in e2e/harness/harness.go", "a test file of its package uses Wait, changed in e2e/harness/harness.go",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			updated := treeWith(old, c.edits, map[string]string{mine: strings.Replace(old[mine], "+ 1", "+ 2", 1)})
			m := testimpact.Build("c0", "e2e", nil, recorded, packages)
			m.SetLinked(links)
			cfg := fixtureConfig(t)
			// Of the twelve tests a reason of two is not common, and one of all is.
			cfg.Related = &testimpact.Related{Sources: []string{"libs/{name}/"}, Tests: []string{"e2e/{name}/"}, Except: []string{"a", "harness"}, WholeUpTo: time.Millisecond}
			in := testimpact.Input{Config: cfg, Map: m, Tests: testsOf(m), Source: toolchain{source: source{old: old, updated: updated}}, Changes: changesBetween(old, updated)}
			plan := selectPlan(t, in)
			texts := map[string]bool{}
			for _, reason := range plan.PickReasons {
				if strings.Contains(reason, c.words) {
					texts[reason] = true
				}
			}
			if len(plan.Picks) != 12 || len(texts) != len(names) {
				t.Fatalf("%d tests are picked by %d wordings, want 12 and one for each of %d packages: %q", len(plan.Picks), len(texts), len(names), plan.PickReasons)
			}
			if whole := plan.Relate(in); whole != "" {
				t.Fatalf("the plan stays as it is: %s", whole)
			}
			if got, want := slices.Sorted(maps.Keys(pickedIDs(plan))), []string{"e2e/b TestOne", "e2e/b TestTwo"}; !slices.Equal(got, want) {
				t.Errorf("stay %q, want %q", got, want)
			}
			if want := []testimpact.CommonReason{{Reason: c.cause, Tests: 12}}; !slices.Equal(plan.Related.Common, want) {
				t.Errorf("common %+v, want %+v", plan.Related.Common, want)
			}
		})
	}
}

// The name of a service is as short as the pattern lets it be, and never empty nor
// more than one element of a path.
func TestAServicesNameIsReadFromAPath(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		pattern, file, name string
		folder              bool
	}{
		{"libs/{name}/", "libs/orders/store/order.go", "orders", true},
		{"libs/{name}/", "libs/go.mod", "", false},
		{"libs/{name}/", "libs/orders", "", false},
		{"libs/{name}/", "more/libs/orders/order.go", "", false},
		{"libs/{name}/api/", "libs/orders/api/order.go", "orders", true},
		{"libs/{name}/api/", "libs/orders/store/order.go", "", false},
		{"{name}/db/", "orders/db/1.sql", "orders", true},
		{"services/{name}-server/", "services/orders-server/main.go", "orders", true},
		{"db/{name}.sql", "db/orders.sql", "orders", false},
		{"db/{name}.sql", "db/orders.sql.bak", "", false},
		{"db/{name}.sql", "db/.sql", "", false},
		{"db/{name}.sql", "db/orders/1.sql", "", false},
		{"db/{name}", "db/orders.sql", "orders.sql", false},
		{"services/server/setup_{name}_*", "services/server/setup_orders_reads_test.go", "orders", false},
		{"services/server/setup_{name}_*", "services/server/setup_orders.go", "", false},
	} {
		name, folder, ok := testimpact.ServiceIn(c.pattern, c.file)
		if name != c.name || folder != c.folder || ok != (c.name != "") {
			t.Errorf("%s in %s: %q, a folder's: %v, taken: %v; want %q, %v", c.pattern, c.file, name, folder, ok, c.name, c.folder)
		}
	}
}

// A word in the place of a service's name in the name of a file is one of a service
// only where that has tests; a folder of that name is one of a service in any case.
func TestAFileCalledByAnotherWordIsOfNoService(t *testing.T) {
	t.Parallel()
	in := storeInput(t, map[string]string{storeCheck: changed(t, storeCheck), "services/server/setup_metrics.go": "package server\n"})
	plan := selectPlan(t, in)
	if whole := plan.Relate(in); whole != "" || !slices.Equal(plan.Related.Services, []string{"orders"}) {
		t.Errorf("services %+v, whole for %q; want orders alone", plan.Related, whole)
	}
}

// The config does not say whose a package is that no pattern takes: its tests stay.
func TestATestOfNobodysPackageStaysInANarrowedPlan(t *testing.T) {
	t.Parallel()
	in := storeInput(t, map[string]string{storeCheck: changed(t, storeCheck)})
	in.Config.Related.Tests = nil
	in.Config.Related.Services["orders"] = testimpact.Service{Tests: []string{"e2e/orders/"}}
	plan := selectPlan(t, in)
	if whole := plan.Relate(in); whole != "" {
		t.Fatalf("the plan stays as it is: %s", whole)
	}
	if got, want := byPackage(slices.Collect(maps.Keys(pickedIDs(plan)))), map[string]int{"e2e/harness": 20, "e2e/orders": 20, "e2e/stock": 20, "e2e/tenants": 20}; !maps.Equal(got, want) {
		t.Errorf("stay %v, want %v", got, want)
	}
}

// A file that lies in the folder of one service and is one of another's by its own
// patterns touches both, and a service has the tests of every folder that is its own.
func TestAFileOfTwoServicesTouchesBoth(t *testing.T) {
	t.Parallel()
	in := storeInput(t, map[string]string{storeCheck: changed(t, storeCheck)})
	in.Config.Related.Services["stock"] = testimpact.Service{Sources: []string{storeCheck}, Tests: []string{"e2e/harness/"}}
	plan := selectPlan(t, in)
	if whole := plan.Relate(in); whole != "" || !slices.Equal(plan.Related.Services, []string{"orders", "stock"}) {
		t.Fatalf("services %+v, whole for %q; want orders and stock", plan.Related, whole)
	}
	if got, want := byPackage(slices.Collect(maps.Keys(pickedIDs(plan)))), map[string]int{"e2e/harness": 20, "e2e/orders": 20, "e2e/stock": 20, "e2e/tenants": 20}; !maps.Equal(got, want) {
		t.Errorf("stay %v, want %v", got, want)
	}
}

// Compare names a failed test that the narrowing left out, and does not count it as
// a miss of the selection.
func TestCompareNamesAFailedTestThatTheNarrowingLeftOut(t *testing.T) {
	t.Parallel()
	in := storeInput(t, map[string]string{storeCheck: changed(t, storeCheck)})
	in.Tests["e2e/stock"] = append(in.Tests["e2e/stock"], "TestStockNew")
	plan := selectPlan(t, in)
	plan.Picks = slices.DeleteFunc(plan.Picks, func(p testimpact.Pick) bool { return p.Name == "TestStockNew" })
	if whole := plan.Relate(in); whole != "" {
		t.Fatalf("the plan stays as it is: %s", whole)
	}
	shadow := testimpact.Compare(plan, []testimpact.Failure{
		{Package: "e2e/orders", Name: "TestOrders01"}, {Package: "e2e/billing", Name: "TestBilling03"}, {Package: "e2e/stock", Name: "TestStockNew"}, {Package: "e2e/harness"},
	})
	if want := []testimpact.Failure{{Package: "e2e/billing", Name: "TestBilling03"}, {Package: "e2e/harness"}}; !slices.Equal(shadow.RelatedLeft, want) {
		t.Errorf("left to a later run: %+v, want %+v", shadow.RelatedLeft, want)
	}
	if want := []testimpact.Failure{{Package: "e2e/stock", Name: "TestStockNew"}}; !slices.Equal(shadow.Missed, want) {
		t.Errorf("missed: %+v, want %+v", shadow.Missed, want)
	}
	var printed, summary bytes.Buffer
	shadow.Print(&printed)
	shadow.Markdown(&summary)
	for text, want := range map[*bytes.Buffer]string{
		&printed: "testimpact: RELATED e2e/billing TestBilling03: it failed, and the plan narrowed to the related tests leaves it to a later run",
		&summary: "- RELATED `e2e/billing TestBilling03`",
	} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("printed\n%s\nwant %q in it", text, want)
		}
	}
}
