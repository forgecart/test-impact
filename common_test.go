// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forgecart/test-impact"
)

// shop is a workspace whose end-to-end tests all start one program: the tree at
// the map's commit, what each test executed and opened, by its number, and what
// the change made of the tree.
type shop struct {
	tree, updated map[string]string
	// built are the files of generated code that the recording built, and that
	// neither tree holds.
	built map[string]string
	// executed are the functions of each test beside those that all of them
	// execute (every), read what it opened, and millis its time where it is not
	// 100 ms.
	every    []string
	executed map[int][]string
	read     map[int]string
	millis   map[int]int64
	tests    int
}

const (
	shopBoot    = "libs/boot/boot.go"
	shopOrders  = "libs/orders/orders.go"
	shopRefunds = "libs/refunds/refunds.go"
	startsShop  = "executed libs/boot/boot.go Start, which changed"
)

// newShop is the program of the issue that asked for the rule: 200 tests start
// it, 0 to 2 cancel an order, of which 1 is the cheapest, 3 and 4 make a refund,
// and 4 takes it back.
func newShop() *shop {
	return &shop{
		tree: map[string]string{
			shopBoot: `package boot

import (
	"example.com/repo/libs/orders"
	"example.com/repo/libs/refunds"
)

type Server struct {
	Orders  *orders.Orders
	Refunds *refunds.Refunds
}

func Start() *Server {
	return &Server{
		Orders:  orders.New(),
		Refunds: refunds.New(50),
	}
}
`,
			shopOrders: "package orders\n\ntype Orders struct{}\n\nfunc New() *Orders { return &Orders{} }\n\nfunc Cancel() int { return 1 }\n",
			shopRefunds: "package refunds\n\ntype Refunds struct{ limit int }\n\nfunc New(limit int) *Refunds { return &Refunds{limit} }\n\n" +
				"func Refund() int { return 1 }\n\nfunc Undo() int { return 1 }\n",
		},
		every: []string{shopBoot + "#Start", shopOrders + "#New", shopRefunds + "#New"},
		executed: map[int][]string{
			0: {shopOrders + "#Cancel"}, 1: {shopOrders + "#Cancel"}, 2: {shopOrders + "#Cancel"},
			3: {shopRefunds + "#Refund"}, 4: {shopRefunds + "#Refund", shopRefunds + "#Undo"},
		},
		read: map[int]string{}, millis: map[int]int64{0: 30, 1: 10, 2: 20, 3: 10, 4: 12}, tests: 200,
	}
}

// change replaces a text of a file of the tree under test; an empty from makes
// the file.
func (s *shop) change(t *testing.T, file, from, to string) {
	t.Helper()
	if s.updated == nil {
		s.updated = maps.Clone(s.tree)
	}
	if from != "" && !strings.Contains(s.updated[file], from) {
		t.Fatalf("%s holds no %q", file, from)
	}
	s.updated[file] = strings.Replace(s.updated[file], from, to, 1)
}

func shopName(at int) string { return fmt.Sprintf("Test%03d", at) }

func shopID(at int) string { return "e2e/shop " + shopName(at) }

// input is the selection of the change, judged from its base.
func (s *shop) input(t *testing.T) testimpact.Input {
	t.Helper()
	var tests strings.Builder
	tests.WriteString("package shop\n\nimport \"testing\"\n")
	var recorded []testimpact.Recorded
	var names []string
	for at := range s.tests {
		fmt.Fprintf(&tests, "\nfunc %s(t *testing.T) { t.Log(%d) }\n", shopName(at), at)
		names = append(names, shopName(at))
		millis, ok := s.millis[at]
		if !ok {
			millis = 100
		}
		var read []string
		if file := s.read[at]; file != "" {
			read = []string{file}
		}
		recorded = append(recorded, passedTest("e2e/shop", shopName(at), millis, slices.Concat(s.every, s.executed[at]), read...))
	}
	old, updated := maps.Clone(s.tree), maps.Clone(s.updated)
	old["e2e/shop/shop_test.go"] = tests.String()
	if updated["e2e/shop/shop_test.go"] == "" {
		updated["e2e/shop/shop_test.go"] = tests.String()
	} else {
		updated["e2e/shop/shop_test.go"] = strings.Replace(tests.String(), updated["e2e/shop/shop_test.go"], "t.Log(-1)", 1)
	}
	packages := map[string]testimpact.Package{}
	for _, files := range []map[string]string{old, s.built} {
		for file, src := range files {
			pkg := packages[path.Dir(file)]
			for line := range strings.Lines(src) {
				if at := strings.Index(line, "\""+mp); at >= 0 {
					imported := line[at+1+len(mp):]
					pkg.Imports = append(pkg.Imports, imported[:strings.IndexByte(imported, '"')])
				}
			}
			packages[path.Dir(file)] = pkg
		}
	}
	packages["e2e/shop"] = testimpact.Package{Imports: slices.DeleteFunc(slices.Sorted(maps.Keys(packages)), func(dir string) bool { return dir == "e2e/shop" })}
	var changes []testimpact.Change
	for _, file := range slices.Sorted(maps.Keys(updated)) {
		if was, had := old[file]; !had {
			changes = append(changes, testimpact.Change{Path: file, Status: 'A'})
		} else if was != updated[file] {
			changes = append(changes, testimpact.Change{Path: file, Status: 'M'})
		}
	}
	cfg := fixtureConfig(t)
	cfg.Generated.Dirs = []string{"gen"}
	return testimpact.Input{
		Config: cfg, Map: testimpact.Build("c0", "e2e", nil, recorded, packages), Tests: map[string][]string{"e2e/shop": names},
		Source: source{old: old, updated: updated}, Changes: changes, Blocks: true,
	}
}

// numbers are the tests of a shop that a plan picks.
func numbers(t *testing.T, p testimpact.Plan) []int {
	t.Helper()
	if p.Mode == testimpact.ModeFull {
		t.Fatalf("a plan of every test: %q", p.Full)
	}
	var out []int
	for _, pick := range p.Picks {
		at := 0
		if _, err := fmt.Sscanf(pick.Name, "Test%03d", &at); err != nil {
			t.Fatalf("the test %q: %v", pick.Name, err)
		}
		out = append(out, at)
	}
	return out
}

func upTo(n int) []int {
	out := make([]int, n)
	for at := range out {
		out[at] = at
	}
	return out
}

// atCover is the selection of in with the rule common at cover.
func atCover(t *testing.T, in testimpact.Input) testimpact.Plan {
	t.Helper()
	in.Levels = testimpact.Levels{Common: "cover"}
	return selectPlan(t, in)
}

// ladderOfCommon names common in the config, and lets it narrow.
var ladderOfCommon = map[testimpact.RuleID][]string{testimpact.RuleCommon: {"every", "cover"}}

// common=cover: of the tests that nothing but a change to common code picks,
// those run that together execute everything that stands behind its file.
func TestCommonAtCoverPicksTheTestsThatCoverWhatStandsBehindIt(t *testing.T) {
	t.Parallel()
	larger := func(t *testing.T, s *shop) { t.Helper(); s.change(t, shopBoot, "refunds.New(50)", "refunds.New(100)") }
	// importsMoney has the start import generated code that no tree holds.
	importsMoney := func(s *shop) {
		s.tree[shopBoot] = strings.Replace(s.tree[shopBoot], "import (\n", "import (\n\t_ \"example.com/repo/libs/gen/money\"\n", 1)
	}
	some := func(funcs []string, tests ...int) func(s *shop) {
		return func(s *shop) {
			for _, at := range tests {
				s.executed[at] = append(slices.Clone(s.executed[at]), funcs...)
			}
		}
	}
	for _, c := range []struct {
		name   string
		change func(t *testing.T, s *shop)
		want   []int
		// every is what the plan picks at the widest level: every test where it
		// is nil.
		every []int
	}{
		{name: "a larger refund", change: larger, want: []int{1, 4}},
		{
			name: "the test function of one of the others changed too",
			change: func(t *testing.T, s *shop) {
				larger(t, s)
				s.updated["e2e/shop/shop_test.go"] = "t.Log(77)"
			},
			want: []int{1, 4, 77},
		},
		{
			name: "that of a test that cancels an order: its record is not of what it does now",
			change: func(t *testing.T, s *shop) {
				larger(t, s)
				s.updated["e2e/shop/shop_test.go"] = "t.Log(2)"
			},
			want: []int{1, 2, 4},
		},
		{
			name: "a file that one of the others opened changed too",
			change: func(t *testing.T, s *shop) {
				s.tree["libs/boot/testdata/shop.json"], s.read[99] = "{}", "libs/boot/testdata/shop.json"
				larger(t, s)
				s.change(t, "libs/boot/testdata/shop.json", "{}", "{\"open\": true}")
			},
			want: []int{1, 4, 99},
		},
		{
			name: "a constant of another package that Start names",
			change: func(t *testing.T, s *shop) {
				s.tree["libs/limits/limits.go"] = "package limits\n\nconst Refund = 50\n\nfunc Only() {}\n"
				s.tree[shopBoot] = strings.Replace(strings.Replace(s.tree[shopBoot], "refunds.New(50)", "refunds.New(limits.Refund)", 1),
					"import (\n", "import (\n\t\"example.com/repo/libs/limits\"\n", 1)
				s.change(t, "libs/limits/limits.go", "50", "100")
			},
			want: []int{1, 4},
		},
		{
			name: "a common function in a file behind which nothing stands",
			change: func(t *testing.T, s *shop) {
				s.tree["libs/clock/clock.go"], s.every = "package clock\n\nfunc Now() int { return 1 }\n", append(s.every, "libs/clock/clock.go#Now")
				s.change(t, "libs/clock/clock.go", "return 1", "return 2")
			},
			want: upTo(200),
		},
		{
			name: "a common function behind whose file stands only what no test that runs it executed",
			change: func(t *testing.T, s *shop) {
				s.tree["libs/clock/clock.go"] = "package clock\n\nfunc Now() int { return 1 }\n\nfunc Zone() int { return 1 }\n"
				for at := range 199 {
					some([]string{"libs/clock/clock.go#Now"}, at)(s)
				}
				some([]string{"libs/clock/clock.go#Zone"}, 199)(s)
				s.change(t, "libs/clock/clock.go", "Now() int { return 1", "Now() int { return 2")
			},
			want: upTo(199), every: upTo(199),
		},
		{
			name: "an import of a package that the tree does not hold",
			change: func(t *testing.T, s *shop) {
				s.tree[shopBoot] = strings.Replace(s.tree[shopBoot], "import (\n", "import (\n\t_ \"example.com/repo/libs/gone\"\n", 1)
				larger(t, s)
			},
			want: upTo(200),
		},
		{
			name: "an import of generated code that the map holds and the tree does not",
			change: func(t *testing.T, s *shop) {
				importsMoney(s)
				s.built = map[string]string{"libs/gen/money/money.go": "package money\n"}
				larger(t, s)
			},
			want: []int{1, 4},
		},
		{
			name: "a function of that generated code",
			change: func(t *testing.T, s *shop) {
				importsMoney(s)
				s.built = map[string]string{"libs/gen/money/money.go": "package money\n"}
				some([]string{"libs/gen/money/money.go#Money.GetUnits"}, 80, 81)(s)
				larger(t, s)
			},
			want: []int{1, 4, 80},
		},
		{
			name: "a function of a package that the generated code imports",
			change: func(t *testing.T, s *shop) {
				importsMoney(s)
				s.built = map[string]string{"libs/gen/money/money.go": "package money\n\nimport _ \"example.com/repo/libs/bank\"\n"}
				s.tree["libs/bank/bank.go"] = "package bank\n\nfunc Transfer() int { return 1 }\n"
				some([]string{"libs/bank/bank.go#Transfer"}, 60, 61, 62)(s)
				s.millis[61] = 40
				larger(t, s)
			},
			want: []int{1, 4, 61},
		},
		{
			name: "an import of generated code that neither the map nor the tree holds",
			change: func(t *testing.T, s *shop) {
				importsMoney(s)
				larger(t, s)
			},
			want: upTo(200),
		},
		{
			name: "an import of a package with a file that does not parse",
			change: func(t *testing.T, s *shop) {
				s.tree["libs/orders/broken.go"] = "package orders\n\nimport (\n"
				larger(t, s)
			},
			want: upTo(200),
		},
		{
			name: "two files with common code",
			change: func(t *testing.T, s *shop) {
				s.tree["libs/serve/serve.go"] = "package serve\n\nfunc Serve() int { return 1 }\n\nfunc Slow() int { return 1 }\n\nfunc Refused() int { return 1 }\n"
				s.every = append(s.every, "libs/serve/serve.go#Serve")
				// 4 stands for a function behind either; 50 alone for Refused.
				some([]string{"libs/serve/serve.go#Slow"}, 4)(s)
				some([]string{"libs/serve/serve.go#Refused"}, 50)(s)
				larger(t, s)
				s.change(t, "libs/serve/serve.go", "Serve() int { return 1", "Serve() int { return 2")
			},
			want: []int{1, 4, 50},
		},
		{
			name: "a function two imports away",
			change: func(t *testing.T, s *shop) {
				s.tree["libs/bank/bank.go"] = "package bank\n\nfunc Transfer() int { return 1 }\n"
				s.tree[shopRefunds] = strings.Replace(s.tree[shopRefunds], "package refunds\n", "package refunds\n\nimport _ \"example.com/repo/libs/bank\"\n", 1)
				some([]string{"libs/bank/bank.go#Transfer"}, 60, 61, 62)(s)
				s.millis[61] = 40
				larger(t, s)
			},
			want: []int{1, 4, 61},
		},
		{
			name: "a function three imports away",
			change: func(t *testing.T, s *shop) {
				s.tree["libs/bank/bank.go"] = "package bank\n\nimport _ \"example.com/repo/libs/wire\"\n"
				s.tree["libs/wire/wire.go"] = "package wire\n\nfunc Send() int { return 1 }\n"
				s.tree[shopRefunds] = strings.Replace(s.tree[shopRefunds], "package refunds\n", "package refunds\n\nimport _ \"example.com/repo/libs/bank\"\n", 1)
				some([]string{"libs/wire/wire.go#Send"}, 60, 61, 62)(s)
				larger(t, s)
			},
			want: []int{1, 4},
		},
		{
			name: "a package that a test file of an imported one imports is not behind it",
			change: func(t *testing.T, s *shop) {
				s.tree["libs/bank/bank.go"] = "package bank\n\nfunc Transfer() int { return 1 }\n"
				s.tree["libs/refunds/refunds_test.go"] = "package refunds\n\nimport _ \"example.com/repo/libs/bank\"\n"
				some([]string{"libs/bank/bank.go#Transfer"}, 60)(s)
				larger(t, s)
			},
			want: []int{1, 4},
		},
		{
			name: "a helper in the planned module",
			change: func(t *testing.T, s *shop) {
				s.tree["e2e/kit/kit.go"] = "package kit\n\nfunc Open() int { return 1 }\n\nfunc Rare() int { return 1 }\n"
				s.every = append(s.every, "e2e/kit/kit.go#Open")
				some([]string{"e2e/kit/kit.go#Rare"}, 7)(s)
				s.change(t, "e2e/kit/kit.go", "Open() int { return 1", "Open() int { return 2")
			},
			want: upTo(200),
		},
		{
			name: "a function that 39 tests executed",
			change: func(t *testing.T, s *shop) {
				some([]string{shopOrders + "#List"}, upTo(39)...)(s)
				s.tree[shopOrders] += "\nfunc List() int { return 1 }\n"
				s.change(t, shopOrders, "List() int { return 1", "List() int { return 2")
			},
			want: upTo(39), every: upTo(39),
		},
		{
			name: "one that 99 tests executed, more than a fifth of them and fewer than 100",
			change: func(t *testing.T, s *shop) {
				some([]string{shopOrders + "#List"}, upTo(99)...)(s)
				s.tree[shopOrders] += "\nfunc List() int { return 1 }\n"
				s.change(t, shopOrders, "List() int { return 1", "List() int { return 2")
			},
			want: upTo(99), every: upTo(99),
		},
		{
			name:   "a module of 99 tests",
			change: func(t *testing.T, s *shop) { s.tests = 99; larger(t, s) },
			want:   upTo(99), every: upTo(99),
		},
		{
			name: "an init function of a package that every binary links",
			change: func(t *testing.T, s *shop) {
				s.tree[shopBoot] += "\nvar started int\n\nfunc init() { started = 1 }\n"
				s.every = append(s.every, shopBoot+"#init")
				s.change(t, shopBoot, "started = 1", "started = 2")
			},
			want: upTo(200),
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := newShop()
			c.change(t, s)
			in := s.input(t)
			every := c.every
			if every == nil {
				every = upTo(200)
			}
			if got := numbers(t, selectPlan(t, in)); !slices.Equal(got, every) {
				t.Errorf("at the widest level the plan picks %d tests: %v, want %d", len(got), got, len(every))
			}
			if got := numbers(t, atCover(t, in)); !slices.Equal(got, c.want) {
				t.Errorf("at common=cover the plan picks %v, want %v", got, c.want)
			}
		})
	}
}

// The init function of a common package is the rule startup's at each of its
// levels: at startup=probe the tests that executed it are picked for that as
// without the rule common.
func TestCommonLeavesAnInitFunctionToStartup(t *testing.T) {
	t.Parallel()
	s := newShop()
	s.tree[shopBoot] += "\nvar started int\n\nfunc init() { started = 1 }\n"
	s.every = append(s.every, shopBoot+"#init")
	s.change(t, shopBoot, "started = 1", "started = 2")
	in := s.input(t)
	in.Levels = testimpact.Levels{Startup: "probe"}
	without := numbers(t, selectPlan(t, in))
	in.Levels.Common = "cover"
	if got := numbers(t, selectPlan(t, in)); !slices.Equal(got, without) {
		t.Errorf("at common=cover the plan picks %d tests, want the %d of startup=probe alone", len(got), len(without))
	}
}

// A function that a test executes only sometimes is common as any other. One test
// may miss it in the next run, so at sometimes=function at least ten of the sample
// executed it, those that it lacks the cheapest. At sometimes=package every test
// that executed its package runs, as without the rule.
func TestTheSampleHoldsTenTestsOfAFunctionExecutedSometimes(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		shop func(s *shop)
		want []int
	}{
		{name: "the cover, and the cheapest of the others", want: upTo(10)},
		{
			name: "a cheap test comes before the first by name",
			shop: func(s *shop) { s.millis[150] = 5 },
			want: append(upTo(9), 150),
		},
		{
			name: "a cover of more than ten is enough",
			shop: func(s *shop) {
				for at := 20; at < 32; at++ {
					s.executed[at] = []string{fmt.Sprintf("%s#List%d", shopOrders, at)}
				}
			},
			want: slices.Concat([]int{1, 4}, upTo(32)[20:]),
		},
		{
			name: "a test that did not execute it does not count",
			shop: func(s *shop) {
				// Serve is common too, and 198 and 199 executed it alone: they
				// are the cheapest, and Start was in neither.
				s.tree["libs/serve/serve.go"] = "package serve\n\nfunc Serve() int { return 1 }\n\nfunc Slow() int { return 1 }\n"
				s.updated = maps.Clone(s.tree)
				s.updated["libs/serve/serve.go"] = strings.Replace(s.tree["libs/serve/serve.go"], "Serve() int { return 1", "Serve() int { return 2", 1)
				starts := s.every
				s.every = []string{"libs/serve/serve.go#Serve"}
				for at := range 198 {
					s.executed[at] = append(slices.Clone(s.executed[at]), starts...)
				}
				s.executed[199] = []string{"libs/serve/serve.go#Slow"}
				s.millis[198], s.millis[199] = 1, 1
			},
			want: append(upTo(10), 199),
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := newShop()
			if c.shop != nil {
				c.shop(s)
			}
			s.change(t, shopBoot, "refunds.New(50)", "refunds.New(100)")
			in := s.input(t)
			in.Map.Sometimes = []int{slices.Index(in.Map.Funcs, shopBoot+"#Start")}
			in.Levels = testimpact.Levels{Sometimes: "function", Common: "cover"}
			if got := numbers(t, selectPlan(t, in)); !slices.Equal(got, c.want) {
				t.Errorf("at sometimes=function the plan picks %v, want %v", got, c.want)
			}
		})
	}
	s := newShop()
	// Close, of the package of Start, is all of the shop that test 199 executed.
	starts := s.every
	s.every = nil
	for at := range 199 {
		s.executed[at] = append(slices.Clone(s.executed[at]), starts...)
	}
	s.executed[199] = []string{"libs/boot/close.go#Close"}
	s.tree["libs/boot/close.go"] = "package boot\n\nfunc Close() int { return 1 }\n"
	s.change(t, shopBoot, "refunds.New(50)", "refunds.New(100)")
	in := s.input(t)
	in.Map.Sometimes = []int{slices.Index(in.Map.Funcs, shopBoot+"#Start")}
	if got, without := numbers(t, atCover(t, in)), numbers(t, selectPlan(t, in)); len(got) != 200 || !slices.Equal(got, without) {
		t.Errorf("at sometimes=package the plan picks %v, want each test that executed the package, as without the rule: %v", got, without)
	}
}

// In the pass of a variant a test that metBy leaves out stands for no other: the
// sample is one of the tests that the pass runs, and no level left the others out.
func TestTheSampleOfAVariantsPassIsOfTheTestsItRuns(t *testing.T) {
	t.Parallel()
	const clock = "libs/clock/clock.go"
	s := newShop()
	// All read the clock, and 2 and the cheapest of all, 50, ask for its zone.
	s.tree[clock] = "package clock\n\nfunc Now() int { return 1 }\n\nfunc Zone() int { return 1 }\n"
	s.every = append(s.every, clock+"#Now")
	s.executed[2], s.executed[50] = append(slices.Clone(s.executed[2]), clock+"#Zone"), []string{clock + "#Zone"}
	s.millis[50] = 1
	s.change(t, clock, "Now() int { return 1", "Now() int { return 2")
	in := withTrust(s.input(t), ladderOfCommon)
	if got, want := numbers(t, atCover(t, in)), []int{50}; !slices.Equal(got, want) {
		t.Fatalf("the plan of the plain pass picks %v, want %v", got, want)
	}
	cfg := *in.Config
	cfg.Variants = []testimpact.Variant{{Name: "proxy", Env: []string{"SHOP_TEST_PROXY_URL"}, MetBy: []string{shopOrders + "#Cancel"}, Why: "an order is cancelled through the proxy"}}
	pass, _ := cfg.ForVariant("proxy")
	in.Config, in.MetBy, in.Map.Variants = pass, true, []string{"proxy"}
	if got, want := numbers(t, selectPlan(t, in)), []int{0, 1, 2}; !slices.Equal(got, want) {
		t.Fatalf("at the widest level the pass runs %v, want %v, which cancel an order", got, want)
	}
	plan := atCover(t, in)
	if got, want := numbers(t, plan), []int{2}; !slices.Equal(got, want) {
		t.Errorf("at common=cover the pass runs %v, want %v, which asks for the zone and is met by the variant", got, want)
	}
	if plan.MetBy == nil || plan.MetBy.LeftOut != 197 {
		t.Errorf("metBy says %+v, want the 197 tests that cancel no order", plan.MetBy)
	}
	note := "libs/clock/clock.go: 3 of the 200 tests of the map (beside those that metBy leaves out of this pass) executed what changed in it or uses what did, which is common code: 1 functions stand behind it that fewer tests execute, and of the 3 tests that run for common code alone the sample keeps 1 [level common=cover]"
	if !slices.Contains(plan.Notes, note) {
		t.Errorf("the notes are %q, want %q among them", plan.Notes, note)
	}
	_, levels := shadowOf(t, in, "common=cover", "")
	if want := map[string][]string{"common": {shopID(0), shopID(1)}}; levels.Picked != 1 || !reflect.DeepEqual(levels.Dropped, want) {
		t.Errorf("the levels pick %d and leave out %v, want 1 and %v", levels.Picked, levels.Dropped, want)
	}
}

// A test that failed when it was recorded runs for that, and stands for nothing
// behind the common code: what it executes is not known.
func TestATestThatFailedStandsForNoOther(t *testing.T) {
	t.Parallel()
	s := newShop()
	s.change(t, shopBoot, "refunds.New(50)", "refunds.New(100)")
	in := s.input(t)
	in.Map.Tests[1].Passed = false
	if got, want := numbers(t, atCover(t, in)), []int{1, 2, 4}; !slices.Equal(got, want) {
		t.Errorf("the plan picks %v, want %v: the test that failed, and the next that cancels an order", got, want)
	}
}

// What the plan says at common=cover: each test of the sample names the common
// function, how many tests executed it, and what it stands for; a note says of
// the file how many executed it, how much stands behind it, and how many run. A
// file in doubt says why each of its tests runs.
func TestCommonSaysWhomASampleStandsFor(t *testing.T) {
	t.Parallel()
	s := newShop()
	s.change(t, shopBoot, "refunds.New(50)", "refunds.New(100)")
	plan := atCover(t, s.input(t))
	want := map[string][]string{
		shopID(1): {startsShop + ": 200 tests executed it, and this one stands for libs/orders/orders.go Cancel behind such code [level common=cover]"},
		shopID(4): {startsShop + ": 200 tests executed it, and this one stands for libs/refunds/refunds.go Refund and 1 other function behind such code [level common=cover]"},
	}
	if got := reasonsByTest(plan); !reflect.DeepEqual(got, want) {
		t.Errorf("the reasons are\n%q\nwant\n%q", got, want)
	}
	if len(plan.PickReasons) != 2 {
		t.Errorf("the plan names the reasons %q, want those of its picks alone", plan.PickReasons)
	}
	note := "libs/boot/boot.go: 200 of the 200 tests of the map executed what changed in it or uses what did, which is common code: 3 functions stand behind it that fewer tests execute, and of the 200 tests that run for common code alone the sample keeps 2 [level common=cover]"
	if !slices.Contains(plan.Notes, note) {
		t.Errorf("the notes are %q, want %q among them", plan.Notes, note)
	}

	s = newShop()
	s.tree["libs/orders/broken.go"] = "package orders\n\nimport (\n"
	s.change(t, shopBoot, "refunds.New(50)", "refunds.New(100)")
	plan = atCover(t, s.input(t))
	note = "libs/boot/boot.go: 200 of the 200 tests of the map executed what changed in it or uses what did, which is common code: each of them runs, as at common=every: it imports libs/orders, and the imports of libs/orders/broken.go cannot be read"
	if !slices.Contains(plan.Notes, note) {
		t.Errorf("the notes are %q, want %q among them", plan.Notes, note)
	}
	if got := tagged(plan); len(got) != 0 {
		t.Errorf("a file in doubt gives the reasons %q, want none of a level", got)
	}

	s = newShop()
	s.tree[shopBoot] = strings.Replace(s.tree[shopBoot], "import (\n", "import (\n\t_ \"example.com/repo/libs/gen/money\"\n", 1)
	s.change(t, shopBoot, "refunds.New(50)", "refunds.New(100)")
	plan = atCover(t, s.input(t))
	note = "each of them runs, as at common=every: it imports libs/gen/money, and neither the tree nor the map holds that package of generated code"
	if !slices.ContainsFunc(plan.Notes, func(said string) bool { return strings.HasSuffix(said, note) }) {
		t.Errorf("the notes are %q, want one that ends with %q", plan.Notes, note)
	}

	s = newShop()
	s.change(t, shopBoot, "refunds.New(50)", "refunds.New(100)")
	in := s.input(t)
	in.Map.Sometimes = []int{slices.Index(in.Map.Funcs, shopBoot+"#Start")}
	in.Levels = testimpact.Levels{Sometimes: "function", Common: "cover"}
	reasons := reasonsByTest(selectPlan(t, in))
	if got, want := reasons[shopID(9)], []string{startsShop + ": 200 tests executed it, and this one is of the sample for libs/boot/boot.go Start, which a test executes in one run and not in another [level common=cover]"}; !slices.Equal(got, want) {
		t.Errorf("a test that the sample takes beside the cover runs for %q, want %q", got, want)
	}
}

// Where the map holds the blocks of a function, the block is common or not: one
// that few tests executed picks each of them, though all executed the function.
func TestCommonJudgesTheBlockThatChanged(t *testing.T) {
	t.Parallel()
	const boot = `package boot

import (
	"example.com/repo/libs/orders"
	"example.com/repo/libs/refunds"
)

func Start(open bool) int {
	limit := 50
	if open {
		limit = 60
	}
	orders.New()
	refunds.New(limit)
	return limit
}
`
	base := newShop()
	base.tree[shopBoot] = boot
	// The profile's blocks: the body up to the if, the if's own, and the rest.
	profiles := testimpact.NewProfiles(func(file string) []byte { return []byte(base.tree[file]) })
	layouts, seen := map[string]testimpact.Layout{}, map[bool]string{}
	for _, open := range []bool{false, true} {
		hit := 0
		if open {
			hit = 1
		}
		profile := fmt.Sprintf("mode: set\n%[1]s:8.27,10.10 2 1\n%[1]s:10.10,12.3 1 %[2]d\n%[1]s:13.2,15.14 3 1\n", mp+shopBoot, hit)
		var blocks []testimpact.Block
		if err := testimpact.ReadProfile(strings.NewReader(profile), fixtureConfig(t), func(b testimpact.Block) { blocks = append(blocks, b) }); err != nil {
			t.Fatalf("read the profile: %v", err)
		}
		var rec testimpact.Recorded
		profiles.Add(blocks, true, &rec)
		at := slices.Index(rec.Funcs, shopBoot+"#Start")
		if at < 0 || at >= len(rec.Seen) {
			t.Fatalf("the profile names the functions %q with the blocks %q", rec.Funcs, rec.Seen)
		}
		seen[open] = rec.Seen[at]
	}
	layouts = profiles.Layouts()
	opened := slices.Collect(func(yield func(int) bool) {
		for at := 100; at < 130 && yield(at); at++ {
		}
	})
	for _, c := range []struct {
		name     string
		from, to string
		// unknown is a test whose blocks the map does not say.
		unknown int
		want    []int
	}{
		{"a block that 30 tests executed", "limit = 60", "limit = 70", -1, opened},
		{"a block that all executed", "limit := 50", "limit := 100", -1, []int{1, 4}},
		{"both", "limit := 50\n\tif open {\n\t\tlimit = 60", "limit := 100\n\tif open {\n\t\tlimit = 70", -1, slices.Concat([]int{1, 4}, opened)},
		{"a test whose blocks are not known is judged by the function", "limit := 50", "limit := 100", 1, []int{1, 4}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := newShop()
			s.tree[shopBoot] = boot
			s.change(t, shopBoot, c.from, c.to)
			in := s.input(t)
			var recorded []testimpact.Recorded
			for at, test := range in.Map.Tests {
				rec := testimpact.Recorded{Test: testimpact.Test{Package: test.Package, Name: test.Name, Passed: true, Millis: test.Millis}}
				for _, f := range test.Executed {
					key, set := in.Map.Funcs[f], ""
					if key == shopBoot+"#Start" && at != c.unknown {
						set = seen[slices.Contains(opened, at)]
					}
					rec.Funcs, rec.Seen = append(rec.Funcs, key), append(rec.Seen, set)
				}
				recorded = append(recorded, rec)
			}
			in.Map = testimpact.BuildBlocks("c0", "e2e", nil, recorded, in.Map.Packages, layouts)
			plan := atCover(t, in)
			if got := numbers(t, plan); !slices.Equal(got, c.want) {
				t.Errorf("the plan picks %v, want %v", got, c.want)
			}
			if c.unknown < 0 && !slices.ContainsFunc(plan.Notes, func(note string) bool { return strings.Contains(note, "of its 3 blocks") }) {
				t.Fatalf("the notes %q do not judge Start by its blocks", plan.Notes)
			}
			if c.unknown < 0 && len(c.want) == 2 && !strings.Contains(plan.Picks[0].Reason, "200 tests executed that block") {
				t.Errorf("the reason %q does not say how many tests executed the block", plan.Picks[0].Reason)
			}
		})
	}
}

// A query is common as any function is: what stands behind the Go file that
// holds it counts.
func TestCommonJudgesAQueryByItsGeneratedFile(t *testing.T) {
	t.Parallel()
	const sql, gen = "libs/shop/internal/store/queries/items.sql", "libs/shop/internal/store/gen/items.sql.go"
	s := newShop()
	s.tree[sql] = "-- name: GetItem :one\nSELECT 1;\n\n-- name: DropItem :exec\nDELETE FROM items;\n"
	s.tree[gen] = "package gen\n\ntype Queries struct{}\n\nfunc (q *Queries) GetItem() int { return 1 }\n\nfunc (q *Queries) DropItem() {}\n"
	s.every = append(s.every, gen+"#Queries.GetItem")
	s.executed[70] = []string{gen + "#Queries.DropItem"}
	s.change(t, sql, "SELECT 1", "SELECT 2")
	in := s.input(t)
	in.Config = exampleConfig(t)
	if got := numbers(t, selectPlan(t, in)); len(got) != 200 {
		t.Fatalf("at the widest level the plan picks %d tests, want each that executed the query", len(got))
	}
	if got, want := numbers(t, atCover(t, in)), []int{70}; !slices.Equal(got, want) {
		t.Errorf("at common=cover the plan picks %v, want %v, which drops an item", got, want)
	}
}

// Code generated from a proto file is common as any other. Where the change may
// break the build of code that uses it, one test runs of each package that uses
// it, whomever the sample leaves out.
func TestCommonJudgesTheCodeOfAProtoFile(t *testing.T) {
	t.Parallel()
	const gen = deskGen + "/desk.pb.go"
	for name, c := range map[string]struct {
		built bool
		want  []string
	}{
		"the tree holds the generated code": {true, []string{"e2e/apart TestApart1", "e2e/shop Test005"}},
		"it does not: the file is in doubt": {false, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			old := map[string]string{deskFile: deskProto, "e2e/shop/shop_test.go": "package shop\n", "e2e/apart/apart_test.go": "package apart\n"}
			if c.built {
				old[gen] = deskBuilt[gen]
			}
			updated := maps.Clone(old)
			updated[deskFile] = strings.Replace(deskProto, "  string sku = 1;", "  int64 sku = 1;", 1)
			tests := map[string][]string{}
			var recorded []testimpact.Recorded
			add := func(pkg, name string, millis int64, funcs ...string) {
				tests[pkg] = append(tests[pkg], name)
				recorded = append(recorded, passedTest(pkg, name, millis, append([]string{gen + "#Order.GetSku"}, funcs...)))
			}
			for at := range 150 {
				if at == 5 {
					add("e2e/shop", shopName(at), 100, gen+"#Shelf.GetName")
					continue
				}
				add("e2e/shop", shopName(at), 10)
			}
			for at, millis := range []int64{30, 20, 40} {
				add("e2e/apart", fmt.Sprintf("TestApart%d", at), millis)
			}
			in := testimpact.Input{
				Config: exampleConfig(t), Tests: tests, Source: source{old: old, updated: updated}, Changes: []testimpact.Change{{Path: deskFile, Status: 'M'}}, Blocks: true,
				Map: testimpact.Build("c0", "e2e", nil, recorded, map[string]testimpact.Package{deskGen: {}, "e2e/shop": {Imports: []string{deskGen}}, "e2e/apart": {Imports: []string{deskGen}}}),
			}
			every, cover := selectPlan(t, in), atCover(t, in)
			if len(every.Picks) != 153 {
				t.Fatalf("at the widest level the plan picks %d tests of %d (%q), want each", len(every.Picks), len(recorded), every.Full)
			}
			want := c.want
			if want == nil {
				want = slices.Sorted(maps.Keys(pickedIDs(every)))
			}
			if got := slices.Sorted(maps.Keys(pickedIDs(cover))); !slices.Equal(got, want) {
				t.Errorf("at common=cover the plan picks %q, want %q\n%q", got, want, cover.Notes)
			}
			if c.built && !slices.ContainsFunc(reasonsByTest(cover)["e2e/apart TestApart1"], func(why string) bool { return strings.HasPrefix(why, "its package may use what ") }) {
				t.Errorf("TestApart1 runs for %q, want what its package may use", reasonsByTest(cover)["e2e/apart TestApart1"])
			}
		})
	}
}

// trust.common.share says from how many tests on code is common, and behind
// which what fewer executed stands.
func TestTheShareOfCommonCodeIsASetting(t *testing.T) {
	t.Parallel()
	s := newShop()
	for at := range 120 {
		s.executed[at] = append(slices.Clone(s.executed[at]), shopOrders+"#List")
	}
	s.tree[shopOrders] += "\nfunc List() int { return 1 }\n"
	s.change(t, shopOrders, "List() int { return 1", "List() int { return 2")
	in := s.input(t)
	for share, want := range map[int][]int{20: {1}, 60: {1}, 61: upTo(120)} {
		cfg := *in.Config
		cfg.Trust.Common.Share = share
		in.Config = &cfg
		if got := numbers(t, atCover(t, in)); !slices.Equal(got, want) {
			t.Errorf("with a share of %d %% the plan picks %v, want %v", share, got, want)
		}
	}
}

// levelsOf works out the levels of the shop's larger refund from a shared
// level.
func levelsOf(t *testing.T, ladders map[testimpact.RuleID][]string, shared string) (testimpact.Plan, *testimpact.PlanLevels) {
	t.Helper()
	s := newShop()
	s.change(t, shopBoot, "refunds.New(50)", "refunds.New(100)")
	return shadowOf(t, withTrust(s.input(t), ladders), shared, "")
}

// others are the tests of a shop but those given.
func others(but ...int) []string {
	var out []string
	for at := range 200 {
		if !slices.Contains(but, at) {
			out = append(out, shopID(at))
		}
	}
	return out
}

// Where trust.ladders names common, the levels say what it leaves out: under
// common at cover, and as its next level at every, locked there or not.
func TestTheLevelsNameWhatCommonLeavesOut(t *testing.T) {
	t.Parallel()
	_, at := levelsOf(t, ladderOfCommon, "common=cover")
	if want := map[string][]string{"common": others(1, 4)}; !reflect.DeepEqual(at.Dropped, want) || at.Picked != 2 || at.Effective[testimpact.RuleCommon] != "cover" {
		t.Errorf("at cover %d picked, effective %v, dropped %v; want 2 and the 198 others under common", at.Picked, at.Effective, at.Dropped)
	}
	if _, more := at.Next[testimpact.RuleCommon]; more {
		t.Errorf("at the end of its ladder common has the next level %+v", at.Next[testimpact.RuleCommon])
	}
	for name, c := range map[string]struct {
		ladders map[testimpact.RuleID][]string
		shared  string
		beyond  bool
	}{
		"at every":                              {ladderOfCommon, "", false},
		"locked":                                {map[testimpact.RuleID][]string{testimpact.RuleCommon: {"every"}}, "", true},
		"locked, and the level file says cover": {map[testimpact.RuleID][]string{testimpact.RuleCommon: {"every"}}, "common=cover", true},
	} {
		plan, levels := levelsOf(t, c.ladders, c.shared)
		next := levels.Next[testimpact.RuleCommon]
		if len(plan.Picks) != 200 || levels.Picked != 200 || len(levels.Dropped) != 0 || levels.Effective[testimpact.RuleCommon] != "every" {
			t.Errorf("%s: %d picks, %d at the levels, dropped %v, want all 200", name, len(plan.Picks), levels.Picked, levels.Dropped)
		}
		if next.Level != "cover" || next.Picks != 2 || next.BeyondFloor != c.beyond || !slices.Equal(next.Dropped, others(1, 4)) {
			t.Errorf("%s: next %+v, want cover with 2 picks and the 198 others left out, beyond the floor %v", name, next, c.beyond)
		}
	}
}

// A config that does not name common has no level of it: neither the plan's
// levels nor the level file does, though the file before did.
func TestALevelFileNamesCommonOnlyWhereTheConfigDoes(t *testing.T) {
	t.Parallel()
	_, levels := levelsOf(t, nil, "common=cover")
	for name, rules := range map[string][]testimpact.RuleID{
		"shared": slices.Collect(maps.Keys(levels.Shared)), "effective": slices.Collect(maps.Keys(levels.Effective)), "next": slices.Collect(maps.Keys(levels.Next)),
	} {
		if len(rules) != 5 || slices.Contains(rules, testimpact.RuleCommon) {
			t.Errorf("%s names the rules %v, want the five others", name, rules)
		}
	}
	if len(levels.Dropped) != 0 {
		t.Errorf("dropped %v, want nothing", levels.Dropped)
	}
	before := &testimpact.LevelFile{Format: testimpact.LevelFormat, Module: "e2e", MapCommit: "a", Levels: map[string]map[testimpact.RuleID]testimpact.RuleState{
		"e2e": {testimpact.RuleSometimes: {Level: "package"}, testimpact.RuleCommon: {Level: "cover"}}, "libs/other": {testimpact.RuleCommon: {Level: "every"}},
	}}
	for named, ladders := range map[bool]map[testimpact.RuleID][]string{true: ladderOfCommon, false: nil} {
		trust := sharedTrust()
		trust.Ladders = ladders
		next, moves := trust.NextLevels(before, "e2e", "b", testimpact.LevelEvidence{}, fullRunAt)
		moved := slices.ContainsFunc(moves, func(m testimpact.LevelMove) bool { return m.Rule == testimpact.RuleCommon })
		for what, f := range map[string]*testimpact.LevelFile{"moved": next, "carried": trust.CarryLevels(before, "e2e", "b"), "first": trust.CarryLevels(nil, "e2e", "b")} {
			if _, holds := f.Levels["e2e"][testimpact.RuleCommon]; holds != named || moved != named {
				t.Errorf("named %v: the level file %s holds common: %v, moved: %v", named, what, holds, moved)
			}
			if _, holds := f.Levels["libs/other"][testimpact.RuleCommon]; what != "first" && holds != named {
				t.Errorf("named %v: the level file %s holds common of another module: %v", named, what, holds)
			}
		}
	}
	if _, holds := before.Levels["e2e"][testimpact.RuleCommon]; !holds {
		t.Errorf("the level file before lost its level of common")
	}
}

// Where another rule put back to its widest picks a test of the sample, the
// sample takes another one in its place: that one is still common's alone.
func TestTheSampleOfAWiderRuleOwnsNoTestLeftOut(t *testing.T) {
	t.Parallel()
	s := newShop()
	// Spread is executed only sometimes, beside Seldom, which test 1 executed:
	// at sometimes=package it runs for that, and stands for no other.
	s.tree["libs/spread/spread.go"] = "package spread\n\nfunc Spread() int { return 1 }\n\nfunc Seldom() int { return 1 }\n"
	s.executed[150], s.executed[1] = []string{"libs/spread/spread.go#Spread"}, append(slices.Clone(s.executed[1]), "libs/spread/spread.go#Seldom")
	s.change(t, shopBoot, "refunds.New(50)", "refunds.New(100)")
	s.change(t, "libs/spread/spread.go", "Spread() int { return 1", "Spread() int { return 2")
	in := s.input(t)
	in.Map.Sometimes = []int{slices.Index(in.Map.Funcs, "libs/spread/spread.go#Spread")}
	_, levels := shadowOf(t, withTrust(in, everyRuleNarrows()), "sometimes=function,common=cover", "")
	if want := map[string][]string{"common": others(1, 4, 150)}; !reflect.DeepEqual(levels.Dropped, want) {
		t.Errorf("dropped %v, want every test but 1, 4 and 150 under common alone", levels.Dropped)
	}
}

// Over workspaces made at random: a plan at cover picks no test that the plan
// at every does not pick, and each function behind a file whose common code
// changed that a test left out executed is executed by one that is picked, unless
// the file is judged as at every.
func TestASampleCoversWhatStandsBehindInRandomWorkspaces(t *testing.T) {
	t.Parallel()
	narrowed, doubted := 0, 0
	for seed := range uint64(150) {
		r := rand.New(rand.NewPCG(seed, 139))
		s := &shop{tree: map[string]string{}, executed: map[int][]string{}, read: map[int]string{}, millis: map[int]int64{}, tests: 100 + r.IntN(150)}
		packages := 3 + r.IntN(8)
		file := func(p, f int) string { return fmt.Sprintf("libs/p%d/f%d.go", p, f) }
		// imports are those of each file: of packages with a higher number.
		imports, funcs := map[string][]string{}, map[string][]string{}
		for p := range packages {
			for f := range 1 + r.IntN(2) {
				var src strings.Builder
				fmt.Fprintf(&src, "package p%d\n", p)
				for q := p + 1; q < packages; q++ {
					if r.IntN(3) == 0 {
						imports[file(p, f)] = append(imports[file(p, f)], fmt.Sprintf("libs/p%d", q))
						fmt.Fprintf(&src, "\nimport _ \"%slibs/p%d\"\n", mp, q)
					}
				}
				for n := range 1 + r.IntN(4) {
					name := fmt.Sprintf("F%dN%d", f, n)
					fmt.Fprintf(&src, "\nfunc %s() int { return 1 }\n", name)
					funcs[file(p, f)] = append(funcs[file(p, f)], file(p, f)+"#"+name)
				}
				s.tree[file(p, f)] = src.String()
			}
		}
		runners := map[string][]int{}
		for _, name := range slices.Sorted(maps.Keys(funcs)) {
			for _, key := range funcs[name] {
				// One of a hundred: nearly all tests, or none, or a few.
				part := []int{100, 95, 60, 10, 3, 1, 0}[r.IntN(7)]
				for at := range s.tests {
					if r.IntN(100) < part {
						s.executed[at], runners[key] = append(s.executed[at], key), append(runners[key], at)
					}
				}
			}
		}
		for at := range s.tests {
			s.millis[at] = int64(r.IntN(50))
		}
		if r.IntN(3) == 0 {
			s.tree["libs/p0/testdata/x"], s.read[r.IntN(s.tests)] = "1", "libs/p0/testdata/x"
			s.change(t, "libs/p0/testdata/x", "1", "2")
		}
		// common are the changed files whose changed function is common.
		var changed []string
		common := map[string]bool{}
		for _, name := range slices.Sorted(maps.Keys(funcs)) {
			if r.IntN(3) == 0 || len(changed) == 0 {
				key := funcs[name][r.IntN(len(funcs[name]))]
				_, fn, _ := strings.Cut(key, "#")
				s.change(t, name, fn+"() int { return 1", fn+"() int { return 2")
				changed = append(changed, name)
				common[name] = len(runners[key]) >= 100 && len(runners[key])*5 >= s.tests
			}
		}
		in := s.input(t)
		if r.IntN(3) == 0 {
			in.Map.Tests[r.IntN(s.tests)].Passed = false
		}
		// selectPlan holds each narrower level against the widest plan, and
		// against a plan that reads anew.
		every, cover := numbers(t, selectPlan(t, in)), atCover(t, in)
		picked := map[int]bool{}
		for _, at := range numbers(t, cover) {
			picked[at] = true
			if !slices.Contains(every, at) {
				t.Errorf("seed %d: at cover the plan picks %d, and at every it does not", seed, at)
			}
		}
		left := slices.DeleteFunc(slices.Clone(every), func(at int) bool { return picked[at] })
		if len(left) > 0 {
			narrowed++
		}
		filesOf := func(dir string) []string {
			return slices.DeleteFunc(slices.Collect(maps.Keys(funcs)), func(name string) bool { return path.Dir(name) != dir })
		}
		for _, name := range changed {
			if !common[name] {
				continue
			}
			if slices.ContainsFunc(cover.Notes, func(note string) bool {
				return strings.HasPrefix(note, name+": ") && strings.Contains(note, "as at common=every")
			}) {
				doubted++
				continue
			}
			behind := map[string]bool{}
			add := func(names ...string) {
				for _, name := range names {
					for _, key := range funcs[name] {
						if len(runners[key])*5 < s.tests {
							behind[key] = true
						}
					}
				}
			}
			add(name)
			for _, dir := range imports[name] {
				add(filesOf(dir)...)
				for _, next := range filesOf(dir) {
					for _, dir := range imports[next] {
						add(filesOf(dir)...)
					}
				}
			}
			for key := range behind {
				lost := slices.ContainsFunc(left, func(at int) bool { return slices.Contains(runners[key], at) })
				if lost && !slices.ContainsFunc(runners[key], func(at int) bool { return picked[at] }) {
					t.Errorf("seed %d: %s stands behind %s, a test left out executed it, and none that is picked did", seed, key, name)
				}
			}
		}
		if again := atCover(t, in); !reflect.DeepEqual(numbers(t, again), numbers(t, cover)) {
			t.Errorf("seed %d: the same change gives another plan", seed)
		}
	}
	if narrowed < 20 || doubted < 20 {
		t.Errorf("the rule left tests out of %d workspaces, and judged %d files as at every: the workspaces ask too little of it", narrowed, doubted)
	}
}

// A plan of a module of 2,000 tests and 30,000 functions takes at most a second
// longer with the rule.
func TestCommonJudgesALargeModuleWithinASecond(t *testing.T) {
	const packages, perPackage, tests = 300, 100, 2000
	r := rand.New(rand.NewPCG(1, 139))
	old := map[string]string{}
	var boot strings.Builder
	boot.WriteString("package boot\n\nimport (\n")
	var keys []string
	for p := range packages {
		var src strings.Builder
		fmt.Fprintf(&src, "package p%d\n", p)
		if p+7 < packages {
			fmt.Fprintf(&src, "\nimport _ \"%slibs/p%d\"\n", mp, p+7)
		}
		for f := range perPackage {
			fmt.Fprintf(&src, "\nfunc F%d() int { return %d }\n", f, f)
			keys = append(keys, fmt.Sprintf("libs/p%d/p.go#F%d", p, f))
		}
		old[fmt.Sprintf("libs/p%d/p.go", p)] = src.String()
		fmt.Fprintf(&boot, "\t_ \"%slibs/p%d\"\n", mp, p)
	}
	boot.WriteString(")\n\nfunc Start() int { return 1 }\n")
	old["libs/boot/boot.go"] = boot.String()
	var recorded []testimpact.Recorded
	var names []string
	for at := range tests {
		funcs := append([]string{"libs/boot/boot.go#Start"}, keys[:1000]...)
		for range 1500 {
			funcs = append(funcs, keys[1000+r.IntN(len(keys)-1000)])
		}
		slices.Sort(funcs)
		names = append(names, fmt.Sprintf("Test%04d", at))
		recorded = append(recorded, passedTest("e2e/a", names[at], int64(100+r.IntN(5000)), slices.Compact(funcs)))
	}
	updated := maps.Clone(old)
	updated["libs/boot/boot.go"] = strings.Replace(old["libs/boot/boot.go"], "return 1", "return 2", 1)
	in := testimpact.Input{
		Config: fixtureConfig(t), Map: testimpact.Build("c0", "e2e", nil, recorded, nil), Tests: map[string][]string{"e2e/a": names},
		Source: source{old: old, updated: updated}, Changes: []testimpact.Change{{Path: "libs/boot/boot.go", Status: 'M'}}, Blocks: true,
	}
	timed := func(level string) (testimpact.Plan, time.Duration) {
		at := in
		at.Levels = testimpact.Levels{DeclUses: "direct", Common: level}
		start := time.Now()
		plan := selectPlan(t, at)
		return plan, time.Since(start)
	}
	every, without := timed("")
	cover, with := timed("cover")
	if len(every.Picks) != tests || len(cover.Picks) >= tests || len(cover.Picks) == 0 {
		t.Fatalf("%d picks at every, %d at cover, want all %d and fewer", len(every.Picks), len(cover.Picks), tests)
	}
	if with-without > time.Second {
		t.Errorf("a plan at cover takes %s, and one at every %s: more than a second longer", with, without)
	}
	t.Logf("%d of %d tests at cover: %s, and %s at every", len(cover.Picks), tests, with, without)
}
