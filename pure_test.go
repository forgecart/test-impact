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

// The cases of this file are changed initialisers of package-level
// variables that call: one that is pure reaches the tests that read the
// variable and, where it may still fail at start, one test of each binary
// that links its package; one that is not reaches every such test.

// pureMap: five recorded tests of two binaries, both of which link libs/v
// and libs/c, each of which imports libs/g.
//
//	e2e/a TestRead   executed libs/v/v.go Match, 30 ms
//	e2e/a TestOther  executed libs/z/z.go Z, 20 ms
//	e2e/a TestFast   executed libs/z/z.go Z, 5 ms
//	e2e/b TestSlow   executed libs/z/z.go Z, 40 ms
//	e2e/b TestQuick  executed libs/c/c.go Find, 10 ms
func pureMap() *testimpact.Map {
	return testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		passedTest("e2e/a", "TestRead", 30, []string{"libs/v/v.go#Match"}),
		passedTest("e2e/a", "TestOther", 20, []string{"libs/z/z.go#Z"}),
		passedTest("e2e/a", "TestFast", 5, []string{"libs/z/z.go#Z"}),
		passedTest("e2e/b", "TestSlow", 40, []string{"libs/z/z.go#Z"}),
		passedTest("e2e/b", "TestQuick", 10, []string{"libs/c/c.go#Find"}),
	}, map[string]testimpact.Package{
		"e2e/a":  {Imports: []string{"libs/v", "libs/c", "libs/z"}},
		"e2e/b":  {Imports: []string{"libs/v", "libs/c", "libs/z"}},
		"libs/v": {Imports: []string{"libs/g"}},
		"libs/c": {Imports: []string{"libs/g"}},
		"libs/g": {},
		"libs/z": {},
	})
}

// everyPureTest is each test of pureMap.
var everyPureTest = []string{"e2e/a TestFast", "e2e/a TestOther", "e2e/a TestRead", "e2e/b TestQuick", "e2e/b TestSlow"}

// pureFile is libs/v/v.go: the imports more beside errors, regexp and
// libs/g, the constant digits, the declarations decls, and Match, which
// reads pattern.
func pureFile(more, decls string) string {
	return "package v\n\nimport (\n\t\"errors\"\n\t\"regexp\"\n\n\t\"example.com/repo/libs/g\"\n" + more + ")\n\n" +
		"var _ = errors.New\n\nvar _ = g.Pattern\n\nconst digits = `[0-9]+`\n\n" + decls + "\n\nfunc Match(s string) bool { return pattern.MatchString(s) }\n"
}

// pureTree is the tree around libs/v/v.go, which is v. libs/g/errors.go
// holds functions of the workspace a pure initialiser may call (New,
// Compile, Ping and pong) and others it may not.
func pureTree(v string) map[string]string {
	return map[string]string{
		"libs/v/v.go": v,
		"libs/g/g.go": "package g\n\nconst Pattern = `^[a-z]+$`\n\nconst Year = 2020\n\ntype Code string\n\nconst NotFound Code = \"not_found\"\n\nvar Bytes = []byte(\"ab\")\n\n" +
			"type Member interface{ Hold() }\n\nvar Registry registry\n\ntype registry struct{}\n\nfunc (registry) Add(string) int { return 0 }\n\nfunc Register(func()) int { return 0 }\n\nvar Table = map[string]int{}\n",
		"libs/g/errors.go": "package g\n\nimport \"regexp\"\n\ntype Error struct {\n\tcode Code\n\tmsg  string\n}\n\nfunc (e *Error) Error() string { return e.msg }\n\n" +
			"func New(code Code, msg string) *Error { return &Error{code: code, msg: msg} }\n\n" +
			"func Compile() *regexp.Regexp { return regexp.MustCompile(Pattern) }\n\n" +
			"var Default Code = \"unknown\"\n\nfunc Wrap(msg string) *Error { return New(Default, msg) }\n\n" +
			"func Made(code Code) *Error {\n\tTable[string(code)]++\n\treturn New(code, \"made\")\n}\n\n" +
			"func Hooked(code Code, hook func()) *Error { return New(code, \"hooked\") }\n\n" +
			"func Joined(msgs ...string) *Error { return New(NotFound, \"joined\") }\n\n" +
			"type List struct {\n\tcode Code\n\tmsgs []string\n}\n\nfunc Listed(code Code, msgs ...string) *List { return &List{code: code, msgs: msgs} }\n\n" +
			"func FirstOf(msgs ...string) *Error { return New(NotFound, msgs[0]) }\n\n" +
			"func Passed(msgs ...string) *Error { return Joined(msgs...) }\n\n" +
			"func HookedAll(code Code, hooks ...func()) *Error { return New(code, \"hooked\") }\n\n" +
			"type Four *[4]int\n\nfunc AsFour(xs ...int) Four { return Four(xs) }\n\n" +
			"type Pair = *[2]byte\n\nfunc AsPair(b []byte) Pair { return Pair(b) }\n\n" +
			"func Same[T any](v T) T { return v }\n\n" +
			"func First(msgs []string) *Error { return New(NotFound, msgs[0]) }\n\n" +
			"func Named() (err *Error) { return New(NotFound, \"named\") }\n\n" +
			"func Ping(s string) string { return pong(s + \"i\") }\n\nfunc pong(s string) string { return Ping(s + \"o\") }\n",
		"libs/c/c.go":       "package c\n\nfunc Find() {}\n",
		"libs/z/z.go":       "package z\n\nfunc Z() {}\n",
		"libs/regexp/re.go": "package regexp\n\nvar compiled int\n\nfunc MustCompile(string) int {\n\tcompiled++\n\treturn compiled\n}\n",
		"e2e/a/a_test.go":   "package a\n",
		"e2e/b/b_test.go":   "package b\n",
		"libs/v/other.go": "package v\n\nimport (\n\t\"regexp\"\n\n\t\"example.com/repo/libs/g\"\n)\n\nfunc source() string { return digits }\n\n" +
			"func compile(s string) *regexp.Regexp { return regexp.MustCompile(s) }\n\nfunc newError(msg string) *g.Error { return g.New(g.NotFound, msg) }\n",
		"libs/v/readers.go":   "package v\n\nfunc Fail() error { return errBad }\n",
		"libs/v/variables.go": "package v\n\nvar from = source()\n",
	}
}

// purePlan plans pureMap for a change of the files of edits, each from its
// first body to its second, over pureTree(v) with the files of extra in
// both trees.
func purePlan(t *testing.T, v string, extra map[string]string, edits map[string][2]string) testimpact.Plan {
	t.Helper()
	old, updated := pureTree(v), pureTree(v)
	maps.Copy(old, extra)
	maps.Copy(updated, extra)
	var changes []testimpact.Change
	for _, file := range slices.Sorted(maps.Keys(edits)) {
		old[file], updated[file] = edits[file][0], edits[file][1]
		changes = append(changes, testimpact.Change{Path: file, Status: 'M'})
	}
	return selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: pureMap(),
		Tests:   map[string][]string{"e2e/a": {"TestRead", "TestOther", "TestFast"}, "e2e/b": {"TestSlow", "TestQuick"}},
		Source:  source{old: old, updated: updated},
		Changes: changes,
	})
}

// picksOf returns each pick of a plan as "<package> <name>", sorted, with
// its reason by the same key; every test when the plan runs them all.
func picksOf(t *testing.T, plan testimpact.Plan) ([]string, map[string]string) {
	t.Helper()
	if plan.Mode == testimpact.ModeFull {
		t.Fatalf("the plan runs every test: %q", plan.Full)
	}
	var picked []string
	reasons := map[string]string{}
	for _, pick := range plan.Picks {
		key := pick.Package + " " + pick.Name
		picked = append(picked, key)
		reasons[key] = pick.Reason
	}
	slices.Sort(picked)
	return picked, reasons
}

func TestAPureInitialiserReachesItsReadersAndOneTestOfEachBinary(t *testing.T) {
	t.Parallel()
	const probe = "it is pure, so it registers nothing and acts alike in every test of the binary, where it may still fail at start: the cheapest test of its binary"
	cases := []struct {
		name     string
		old, new string
		more     string
		// want are the picks; probes those whose reason is the probe's.
		want, probes []string
		note         bool
	}{
		{
			name: "a pattern of the package's constants",
			old:  "var pattern = regexp.MustCompile(`^` + digits + `$`)",
			new:  "var pattern = regexp.MustCompile(`^` + digits + `x$`)",
			want: []string{"e2e/a TestFast", "e2e/a TestRead", "e2e/b TestQuick"}, probes: []string{"e2e/a TestFast", "e2e/b TestQuick"},
		},
		{
			name: "a pattern of an imported package's constant",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompilePOSIX(g.Pattern)",
			want: []string{"e2e/a TestFast", "e2e/a TestRead", "e2e/b TestQuick"}, probes: []string{"e2e/a TestFast", "e2e/b TestQuick"},
		},
		{
			name: "an error of a constant, which cannot fail",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar errBad = errors.New(\"bad\")",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar errBad = errors.New(\"worse\")",
			note: true,
		},
		{
			name: "a literal of conversions, which cannot fail",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar codes = []g.Code{g.NotFound}",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar codes = []g.Code{g.NotFound, g.Code(\"gone\"), g.Code(digits)}",
			note: true,
		},
		{
			name: "a blank assertion by a conversion, which cannot fail",
			old:  "var pattern = regexp.MustCompile(digits)\n\ntype level int\n\nfunc (level) Hold() {}",
			new:  "var pattern = regexp.MustCompile(digits)\n\ntype level int\n\nfunc (level) Hold() {}\n\nvar _ g.Member = level(0)",
			note: true,
		},
		{
			name: "a new error an imported package's constructor makes, which cannot fail",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar errBound = g.New(g.NotFound, \"bound\")",
			note: true,
		},
		{
			name: "an error the package's own function makes through a constructor, which cannot fail",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar errBad = newError(\"bad\")",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar errBad = newError(\"worse\")",
			note: true,
		},
		{
			// from is a variable: the constructor only holds its value.
			name: "an argument that is no constant, which cannot fail",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar errBad = g.New(g.NotFound, \"bad\")",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar errBad = g.New(g.Code(from), \"bad\")",
			note: true,
		},
		{
			name: "a pattern a function of an imported package compiles of its constant",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = g.Compile()",
			want: []string{"e2e/a TestFast", "e2e/a TestRead", "e2e/b TestQuick"}, probes: []string{"e2e/a TestFast", "e2e/b TestQuick"},
		},
		{
			name: "the names of types, which cannot fail",
			more: "\t\"reflect\"\n",
			old:  "var pattern = regexp.MustCompile(digits)",
			new: "var pattern = regexp.MustCompile(digits)\n\nvar maker = reflect.TypeFor[g.Error]().PkgPath() + \".(*Error).Error\"\n\n" +
				"var names = []string{reflect.TypeFor[*g.Error]().String(), (reflect.TypeFor[g.Code]()).Name()}",
			note: true,
		},
		{
			name: "a variadic function of the workspace without an argument for it, which cannot fail",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar table = g.Listed(g.NotFound, \"a\")",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar table = g.Listed(g.NotFound)\n\nvar errNone = g.Joined()",
			note: true,
		},
		{
			name: "a variadic function of the workspace with one argument for it, which cannot fail",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar table = g.Listed(g.NotFound)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar table = g.Listed(g.NotFound, \"a\")",
			note: true,
		},
		{
			// from is a variable: the slice only holds its value.
			name: "a variadic function of the workspace with several arguments for it, which cannot fail",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar table = []*g.List{g.Listed(g.NotFound, \"a\", digits, from), g.Listed(\"gone\", \"b\")}",
			note: true,
		},
		{
			name: "a date in UTC, which cannot fail",
			more: "\t\"time\"\n",
			old:  "var pattern = regexp.MustCompile(digits)",
			new: "var pattern = regexp.MustCompile(digits)\n\nvar first = time.Date(2020, time.March, 1, 12, 0, 0, 0, time.UTC)\n\n" +
				"var days = []time.Time{time.Date(g.Year, 13, 1, 0, 0, 0, 0, (time.UTC)), time.Date(2020, (time.December), -1, 0, 0, 0, 0, time.UTC)}",
			note: true,
		},
		{
			name: "a number and a short text, written out, which cannot fail",
			more: "\t\"strconv\"\n\t\"strings\"\n",
			old:  "var pattern = regexp.MustCompile(digits)",
			new: "var pattern = regexp.MustCompile(digits)\n\nvar year = \"in \" + strconv.Itoa(g.Year)\n\n" +
				"var lines = []string{strings.Repeat(\"-\", 40), strings.Repeat(\"=\", 0x28) + \"\\n\"}",
			note: true,
		},
		{
			name: "a replacer of constants, which cannot fail",
			more: "\t\"strings\"\n",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar words = strings.NewReplacer(\"a\", \"b\")",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar words = strings.NewReplacer(\"a\", digits, g.Pattern, \"\")",
			note: true,
		},
		{
			name: "a replacer of three texts, which fails",
			more: "\t\"strings\"\n",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar words = strings.NewReplacer(\"a\", \"b\")",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar words = strings.NewReplacer(\"a\", \"b\", \"c\")",
			want: []string{"e2e/a TestFast", "e2e/b TestQuick"}, probes: []string{"e2e/a TestFast", "e2e/b TestQuick"},
		},
		{
			name: "a text repeated a number of times below zero",
			more: "\t\"strings\"\n",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar line = strings.Repeat(\"-\", 40)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar line = strings.Repeat(\"-\", -1)",
			want: []string{"e2e/a TestFast", "e2e/b TestQuick"}, probes: []string{"e2e/a TestFast", "e2e/b TestQuick"},
		},
		{
			name: "a text repeated too often for any memory",
			more: "\t\"strings\"\n",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar line = strings.Repeat(\"-\", 40)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar line = strings.Repeat(\"-\", 1_000_000_000_000_000)",
			want: []string{"e2e/a TestFast", "e2e/b TestQuick"}, probes: []string{"e2e/a TestFast", "e2e/b TestQuick"},
		},
		{
			name: "a text repeated as often as a constant says, which only its declaration shows",
			more: "\t\"strings\"\n",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar line = strings.Repeat(\"-\", 40)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar line = strings.Repeat(\"-\", g.Year)",
			want: []string{"e2e/a TestFast", "e2e/b TestQuick"}, probes: []string{"e2e/a TestFast", "e2e/b TestQuick"},
		},
		{
			name: "functions that run at their first call, which cannot fail",
			more: "\tonce \"sync\"\n",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar table = once.OnceValue(func() int { return g.Register(nil) })",
			new: "var pattern = regexp.MustCompile(digits)\n\nvar table = once.OnceValue(func() int { return g.Register(nil) + 1 })\n\n" +
				"var both = once.OnceValues((func() (int, error) { panic(from) }))\n\nvar all = []func(){once.OnceFunc(func() { g.Table[from]++ })}",
			note: true,
		},
		{
			name: "declared functions that run at the first call, which cannot fail",
			more: "\tonce \"sync\"\n",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar table = once.OnceValue(count)\n\nfunc count() int { return g.Register(nil) }",
			new: "var pattern = regexp.MustCompile(digits)\n\nvar table = once.OnceValue(double)\n\nfunc count() int { return g.Register(nil) }\n\nfunc double() int { return 2 * count() }\n\n" +
				"var theirs = map[string]any{\"v\": once.OnceValue((g.Compile))}\n\nvar made = lazily()\n\nfunc lazily() func() int { return once.OnceValue(count) }",
			note: true,
		},
		{
			name: "another function that runs at the first call",
			more: "\t\"sync\"\n",
			old:  "var pattern = sync.OnceValue(one)\n\nvar _ = regexp.MustCompile\n\nfunc one() int { return 1 }",
			new:  "var pattern = sync.OnceValue(two)\n\nvar _ = regexp.MustCompile\n\nfunc one() int { return 1 }\n\nfunc two() int { return 2 }",
			want: []string{"e2e/a TestRead"}, note: true,
		},
		{
			name: "another function that runs at the first call, where one variable acts at start",
			more: "\t\"sync\"\n",
			old:  "var pattern = sync.OnceValue(one)\n\nvar _ = regexp.MustCompile\n\nvar first = g.Register(hook)\n\nfunc hook() { pattern() }\n\nfunc one() int { return 1 }",
			new:  "var pattern = sync.OnceValue(two)\n\nvar _ = regexp.MustCompile\n\nvar first = g.Register(hook)\n\nfunc hook() { pattern() }\n\nfunc one() int { return 1 }\n\nfunc two() int { return 2 }",
			want: []string{"e2e/a TestRead"}, note: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			plan := purePlan(t, pureFile(c.more, c.old), nil, map[string][2]string{"libs/v/v.go": {pureFile(c.more, c.old), pureFile(c.more, c.new)}})
			got, reasons := picksOf(t, plan)
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q (reasons %q)", got, c.want, reasons)
			}
			for _, test := range c.probes {
				if !strings.HasSuffix(reasons[test], probe) {
					t.Errorf("%s's reason %q, want the probe's", test, reasons[test])
				}
			}
			noted := slices.ContainsFunc(plan.Notes, func(note string) bool { return strings.Contains(note, "it is pure and cannot fail") })
			if noted != c.note {
				t.Errorf("a note that the initialiser cannot fail = %v, want %v (notes %q)", noted, c.note, plan.Notes)
			}
		})
	}
}

func TestAnInitialiserThatIsNotPureReachesEveryLinker(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		old, new string
		more     string
		why      string
	}{
		{
			// A parameter is no constant, whatever the call passes.
			name: "a call of the package's own function",
			old:  "var pattern = compile(digits)",
			new:  "var pattern = compile(`^` + digits)",
			why:  "the initialiser of pattern is not pure: it calls compile, whose result is not pure: it calls regexp.MustCompile with s, which is no constant",
		},
		{
			name: "a pattern that is no constant",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(from)",
			why:  "the initialiser of pattern is not pure: it calls regexp.MustCompile with from, which is no constant",
		},
		{
			name: "an initialiser that was not pure",
			old:  "var pattern = compile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)",
			why:  "the old initialiser of pattern is not pure: it calls compile, whose result is not pure: it calls regexp.MustCompile with s, which is no constant",
		},
		{
			name: "a registration that takes a function",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar _ = g.Register(func() {})",
			why:  "the initialiser of _ is not pure: it calls g.Register, which is not known to act on its arguments alone",
		},
		{
			name: "a method of another package's variable",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar added = g.Registry.Add(\"v\")",
			why:  "the initialiser of added is not pure: it calls g.Registry.Add, which is not known to act on its arguments alone",
		},
		{
			name: "a function literal that writes a map",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar _ = func() int { g.Table[\"v\"] = 1; return 0 }()",
			why:  "the initialiser of _ is not pure: it calls (func() int literal), which is not known to act on its arguments alone",
		},
		{
			name: "a function that runs once, which a call returns",
			more: "\t\"sync\"\n",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar _ = sync.OnceValue[int]",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar once = sync.OnceFunc(hook())\n\nfunc hook() func() { return nil }",
			why:  "the initialiser of once is not pure: it calls sync.OnceFunc, which is not known to act on its arguments alone",
		},
		{
			name: "a function that runs once, which is a method of a variable of another package",
			more: "\t\"sync\"\n",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar _ = sync.OnceValue[int]",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar once = sync.OnceFunc(g.Registry.Hold)",
			why:  "the initialiser of once is not pure: it calls sync.OnceFunc, which is not known to act on its arguments alone",
		},
		{
			name: "a function that runs once, which a variable holds",
			more: "\t\"sync\"\n",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar _ = sync.OnceValue[int]",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar once = sync.OnceFunc(later)\n\nvar later func()",
			why:  "the initialiser of once is not pure: it calls sync.OnceFunc, which is not known to act on its arguments alone",
		},
		{
			name: "a function that runs once, which two builds declare",
			more: "\t\"sync\"\n",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar _ = sync.OnceValue[int]",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar once = sync.OnceValue(source)\n\nfunc source() string { return digits }",
			why:  "the initialiser of once is not pure: it calls sync.OnceValue, which is not known to act on its arguments alone",
		},
		{
			name: "a function that runs once, at the start for another variable",
			more: "\t\"sync\"\n",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar once = sync.OnceValue(func() int { return 1 })\n\nvar first = once()",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar once = sync.OnceValue(func() int { return 2 })\n\nvar first = once()",
			why:  "the initialiser of first is not pure: it calls once, which is not known to act on its arguments alone",
		},
		{
			name: "a declared function that runs once, at the start for another variable",
			more: "\t\"sync\"\n",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar once = sync.OnceValue(source)\n\nvar first = once()",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar once = sync.OnceValue(two)\n\nvar first = once()\n\nfunc two() string { return digits + digits }",
			why:  "the initialiser of first is not pure: it calls once, which is not known to act on its arguments alone",
		},
		{
			// second is made before first now, for hook names pattern.
			name: "a declared function that runs once, where two variables act at start",
			more: "\t\"sync\"\n",
			old:  "var pattern = sync.OnceValue(one)\n\nvar _ = regexp.MustCompile\n\nvar first, second = g.Register(hook), g.Register(nil)\n\nfunc hook() { pattern() }\n\nfunc one() int { return 1 }",
			new:  "var pattern = sync.OnceValue(two)\n\nvar _ = regexp.MustCompile\n\nvar first, second = g.Register(hook), g.Register(nil)\n\nfunc hook() { pattern() }\n\nfunc one() int { return 1 }\n\nfunc two() int { return second }",
			why:  "the initialiser of pattern is not pure: it hands on a function that runs later, and what that names may decide which variable of the package acts first",
		},
		{
			name: "one that a call of the package's own function holds",
			more: "\t\"sync\"\n",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar once func() int\n\nvar first, second = g.Register(hook), g.Register(nil)\n\nfunc hook() { once() }",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar once = lazily()\n\nvar first, second = g.Register(hook), g.Register(nil)\n\nfunc hook() { once() }\n\nfunc lazily() func() int { return sync.OnceValue(two) }\n\nfunc two() int { return second }",
			why:  "the initialiser of once is not pure: it hands on a function that runs later, and what that names may decide which variable of the package acts first",
		},
		{
			name: "a function that runs once, called",
			more: "\t\"sync\"\n",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar _ = sync.OnceValue[int]",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar once = sync.OnceValue(func() int { return g.Register(nil) })()",
			why:  "the initialiser of once is not pure: it calls sync.OnceValue((func() int literal)), which is not known to act on its arguments alone",
		},
		{
			name: "another function of sync with a function literal",
			more: "\t\"sync\"\n",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar _ = sync.OnceValue[int]",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar once = sync.NewCond(func() {})",
			why:  "the initialiser of once is not pure: it calls sync.NewCond, which is not known to act on its arguments alone",
		},
		{
			name: "a workspace package named sync",
			more: "\t\"example.com/repo/libs/sync\"\n",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar _ = sync.OnceValue",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar once = sync.OnceValue(func() int { return 1 })",
			why:  "the initialiser of once is not pure: it calls sync.OnceValue, which is not known to act on its arguments alone",
		},
		{
			name: "an index",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar both = []any{g.Table[\"v\"], errors.New(\"v\")}",
			why:  "the initialiser of both is not pure: it evaluates g.Table[\"v\"], which may fail or act at run time",
		},
		{
			name: "a conversion to an array type",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar head = [2]byte(g.Bytes)",
			why:  "the initialiser of head is not pure: it calls [2]byte, which is not known to act on its arguments alone",
		},
		{
			name: "a workspace package named regexp",
			more: "\tre \"example.com/repo/libs/regexp\"\n",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar _ = re.MustCompile",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar _ = re.MustCompile(digits)",
			why:  "the initialiser of _ is not pure: it calls re.MustCompile, which is not known to act on its arguments alone",
		},
		{
			// What the system says of its zone is no part of the change.
			name: "a date in the zone of the system",
			more: "\t\"time\"\n",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar first = time.Date(2020, time.March, 1, 12, 0, 0, 0, time.Local)",
			why:  "the initialiser of first is not pure: it calls time.Date with time.Local, which is no constant",
		},
		{
			name: "a date in the zone a variable holds",
			more: "\t\"time\"\n",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar zone = time.UTC",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar zone = time.UTC\n\nvar first = time.Date(2020, time.March, 1, 12, 0, 0, 0, zone)",
			why:  "the initialiser of first is not pure: it calls time.Date with zone, which is no constant",
		},
		{
			name: "a date in a zone a call makes",
			more: "\t\"time\"\n",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar first = time.Date(2020, time.March, 1, 12, 0, 0, 0, time.FixedZone(\"\", 3600))",
			why:  "the initialiser of first is not pure: it calls time.Date with time.FixedZone(\"\", 3600), which is no constant",
		},
		{
			name: "the time of the start",
			more: "\t\"time\"\n",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar first = time.Now()",
			why:  "the initialiser of first is not pure: it calls time.Now, which is not known to act on its arguments alone",
		},
		{
			name: "a workspace package named time",
			more: "\t\"example.com/repo/libs/time\"\n",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar _ = time.Date",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar first = time.Date(2020, 3, 1, 12, 0, 0, 0, time.UTC)",
			why:  "the initialiser of first is not pure: it calls time.Date, which is not known to act on its arguments alone",
		},
		{
			name: "the number of the process, written out",
			more: "\t\"os\"\n\t\"strconv\"\n",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar process = strconv.Itoa(os.Getpid())",
			why:  "the initialiser of process is not pure: it calls strconv.Itoa with os.Getpid(), which is no constant",
		},
		{
			name: "a text repeated as often as a variable says",
			more: "\t\"strings\"\n",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar times = 40",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar times = 40\n\nvar line = strings.Repeat(\"-\", times)",
			why:  "the initialiser of line is not pure: it calls strings.Repeat with times, which is no constant",
		},
		{
			name: "a replacer of a slice",
			more: "\t\"strings\"\n",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar pairs = []string{\"a\", \"b\"}",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar pairs = []string{\"a\", \"b\"}\n\nvar words = strings.NewReplacer(pairs...)",
			why:  "the initialiser of words is not pure: it calls strings.NewReplacer with pairs, which is no constant",
		},
		{
			name: "a function of the workspace of two statements",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar errMade = g.Made(g.NotFound)",
			why:  "the initialiser of errMade is not pure: it calls g.Made, which is not known to act on its arguments alone",
		},
		{
			name: "a function of the workspace that reads a variable of its package",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar errWrapped = g.Wrap(\"wrapped\")",
			why:  "the initialiser of errWrapped is not pure: it calls g.Wrap, whose result is not pure: it reads Default, which is not known to be a parameter or a constant",
		},
		{
			name: "a function of the workspace that takes a function",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar errHooked = g.Hooked(g.NotFound, func() {})",
			why:  "the initialiser of errHooked is not pure: it calls g.Hooked, which is not known to act on its arguments alone",
		},
		{
			name: "a variadic function of the workspace that is passed a slice",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar made = g.Joined([]string{\"a\"}...)",
			why:  "the initialiser of made is not pure: it calls g.Joined, which is not known to act on its arguments alone",
		},
		{
			name: "a variadic function of the workspace that passes its slice on",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar made = g.Passed(\"a\")",
			why:  "the initialiser of made is not pure: it calls g.Passed, whose result is not pure: it calls Joined, which is not known to act on its arguments alone",
		},
		{
			name: "an argument of a variadic function that may fail",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar made = g.Listed(g.NotFound, \"a\", from[1:])",
			why:  "the initialiser of made is not pure: it evaluates from[1:], which may fail or act at run time",
		},
		{
			name: "an argument of a variadic function that registers",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar made = g.Listed(g.NotFound, string(rune(g.Register(nil))))",
			why:  "the initialiser of made is not pure: it calls g.Register, which is not known to act on its arguments alone",
		},
		{
			name: "a variadic function of the workspace that indexes its slice",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar made = g.FirstOf()",
			why:  "the initialiser of made is not pure: it calls g.FirstOf, whose result is not pure: it evaluates msgs[0], which may fail or act at run time",
		},
		{
			// The slice is too short, and every process of the binary dies.
			name: "a variadic function of the workspace that makes its slice a pointer to an array",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar made = g.AsFour(1, 2, 3, 4)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar made = g.AsFour(1, 2, 3)",
			why:  "the initialiser of made is not pure: it calls g.AsFour, whose result is not pure: it calls Four, which is not known to act on its arguments alone",
		},
		{
			name: "a function of the workspace that makes a slice a pointer to an array, by an alias",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar made = g.AsPair([]byte(\"ab\"))",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar made = g.AsPair([]byte(\"a\"))",
			why:  "the initialiser of made is not pure: it calls g.AsPair, whose result is not pure: it calls Pair, which is not known to act on its arguments alone",
		},
		{
			name: "a variadic function of the workspace that takes functions",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar made = g.HookedAll(g.NotFound)",
			why:  "the initialiser of made is not pure: it calls g.HookedAll, which is not known to act on its arguments alone",
		},
		{
			name: "a generic function of the workspace",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar code = g.Same(g.NotFound)",
			why:  "the initialiser of code is not pure: it calls g.Same, which is not known to act on its arguments alone",
		},
		{
			name: "a function of the workspace with a named result",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar errNamed = g.Named()",
			why:  "the initialiser of errNamed is not pure: it calls g.Named, which is not known to act on its arguments alone",
		},
		{
			// An index of a parameter may panic, as one of a variable may.
			name: "a function of the workspace that indexes its parameter",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar errFirst = g.First(nil)",
			why:  "the initialiser of errFirst is not pure: it calls g.First, whose result is not pure: it evaluates msgs[0], which may fail or act at run time",
		},
		{
			name: "recursive functions of the workspace",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar greeting = g.Ping(\"p\")",
			why:  "the initialiser of greeting is not pure: it calls g.Ping, whose result is not pure: it calls pong, whose result is not pure: it calls Ping, which is recursive",
		},
		{
			name: "an argument of a constructor that may fail",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar errBad = g.New(g.NotFound, from[1:])",
			why:  "the initialiser of errBad is not pure: it evaluates from[1:], which may fail or act at run time",
		},
		{
			// Elem panics for a type that is no pointer, array, slice, map
			// or channel.
			name: "a method of a type other than one that reads its names",
			more: "\t\"reflect\"\n",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar elem = reflect.TypeFor[g.Code]().Elem()",
			why:  "the initialiser of elem is not pure: it calls reflect.TypeFor[g.Code]().Elem, which is not known to act on its arguments alone",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			plan := purePlan(t, pureFile(c.more, c.old), nil, map[string][2]string{"libs/v/v.go": {pureFile(c.more, c.old), pureFile(c.more, c.new)}})
			got, reasons := picksOf(t, plan)
			if !slices.Equal(got, everyPureTest) {
				t.Errorf("picked %q, want every test (reasons %q)", got, reasons)
			}
			if reason := reasons["e2e/b TestSlow"]; !strings.HasSuffix(reason, ", and "+c.why) {
				t.Errorf("reason %q, want one that ends %q", reason, c.why)
			}
		})
	}
}

// A package whose files do not parse cannot say which of its names are
// constants: the initialiser cannot be judged, and reaches every linker.
func TestAnInitialiserOfAPackageThatDoesNotParseReachesEveryLinker(t *testing.T) {
	t.Parallel()
	old, updated := pureFile("", "var pattern = regexp.MustCompile(digits)"), pureFile("", "var pattern = regexp.MustCompile(digits + `$`)")
	plan := purePlan(t, old, map[string]string{"libs/v/broken.go": "package v\nfunc {"}, map[string][2]string{"libs/v/v.go": {old, updated}})
	got, reasons := picksOf(t, plan)
	if !slices.Equal(got, everyPureTest) {
		t.Errorf("picked %q, want every test (reasons %q)", got, reasons)
	}
	const why = "the initialiser of pattern is not pure: a file of its package does not parse, so what its names are cannot be told"
	if reason := reasons["e2e/b TestSlow"]; !strings.HasSuffix(reason, why) {
		t.Errorf("reason %q, want one that ends %q", reason, why)
	}
}

// A function of an imported package whose files do not parse cannot be
// read: a call of it is not known to act on its arguments alone.
func TestACallOfAFunctionOfAPackageThatDoesNotParseReachesEveryLinker(t *testing.T) {
	t.Parallel()
	old := pureFile("", "var pattern = regexp.MustCompile(digits)\n\nvar errBad = g.New(g.NotFound, \"bad\")")
	updated := pureFile("", "var pattern = regexp.MustCompile(digits)\n\nvar errBad = g.New(g.NotFound, \"worse\")")
	plan := purePlan(t, old, map[string]string{"libs/g/broken.go": "package g\nfunc {"}, map[string][2]string{"libs/v/v.go": {old, updated}})
	got, reasons := picksOf(t, plan)
	if !slices.Equal(got, everyPureTest) {
		t.Errorf("picked %q, want every test (reasons %q)", got, reasons)
	}
	const why = "the initialiser of errBad is not pure: it calls g.New, which is not known to act on its arguments alone"
	if reason := reasons["e2e/b TestSlow"]; !strings.HasSuffix(reason, why) {
		t.Errorf("reason %q, want one that ends %q", reason, why)
	}
}

// An initialiser of another package that names a changed declaration is
// judged the same way: a blank assertion of a pointer to the package's own
// struct type, the shape the compiler checks alone, picks no test.
func TestAnInitialiserThatNamesAChangedDeclarationIsJudgedPure(t *testing.T) {
	t.Parallel()
	const (
		member    = "package g\n\ntype Member interface{ Hold() }\n"
		grown     = "package g\n\ntype Member interface {\n\tHold()\n\tSet()\n}\n"
		pattern   = "package g\n\nconst Pattern = `^[a-z]+$`\n"
		widened   = "package g\n\nconst Pattern = `^[a-z0-9]+$`\n"
		structure = "type member struct{}\n\nfunc (*member) Hold() {}\n\nfunc (*member) Set() {}\n\n"
	)
	cases := []struct {
		name   string
		g      [2]string
		c      string
		want   []string
		reason string
	}{
		{
			name: "a blank assertion",
			g:    [2]string{member, grown},
			c:    "package c\n\nimport \"example.com/repo/libs/g\"\n\n" + structure + "var _ g.Member = (*member)(nil)\n\nfunc Find() {}\n",
		},
		{
			name: "a blank assertion of an alias of another package's type",
			g:    [2]string{member + "\ntype Set struct{}\n", grown + "\ntype Set struct{ n int }\n"},
			c:    "package c\n\nimport \"example.com/repo/libs/g\"\n\ntype Set = g.Set\n\nvar _ g.Member = (*Set)(nil)\n\nfunc Find() {}\n",
		},
		{
			name:   "a blank assertion in a package that declares its own nil",
			g:      [2]string{member, grown},
			c:      "package c\n\nimport \"example.com/repo/libs/g\"\n\ntype Set = g.Set\n\nvar nil = []int{}\n\nvar _ g.Member = (*Set)(nil)\n\nfunc Find() {}\n",
			want:   everyPureTest,
			reason: "the initialiser of _ is not pure: it calls (*Set), which is not known to act on its arguments alone",
		},
		{
			name:   "an assertion of a value a function makes",
			g:      [2]string{member, grown},
			c:      "package c\n\nimport \"example.com/repo/libs/g\"\n\n" + structure + "var _ g.Member = newMember()\n\nfunc newMember() *member {\n\tprintln(\"made\")\n\treturn nil\n}\n\nfunc Find() {}\n",
			want:   everyPureTest,
			reason: "the initialiser of _ is not pure: it calls newMember, which is not known to act on its arguments alone",
		},
		{
			name: "an assertion of a value a function of the package only returns",
			g:    [2]string{member, grown},
			c:    "package c\n\nimport \"example.com/repo/libs/g\"\n\n" + structure + "var _ g.Member = newMember()\n\nfunc newMember() *member { return nil }\n\nfunc Find() {}\n",
		},
		{
			name: "a pattern of the changed constant",
			g:    [2]string{pattern, widened},
			c:    "package c\n\nimport (\n\t\"regexp\"\n\n\t\"example.com/repo/libs/g\"\n)\n\nvar re = regexp.MustCompile(g.Pattern)\n\nfunc Find() bool { return re.MatchString(\"a\") }\n",
			// TestQuick read it, and is the cheapest test of e2e/b.
			want:   []string{"e2e/a TestFast", "e2e/b TestQuick"},
			reason: "it is pure, so it registers nothing",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			v := pureFile("", "var pattern = regexp.MustCompile(digits)")
			plan := purePlan(t, v, nil, map[string][2]string{"libs/g/g.go": c.g, "libs/c/c.go": {c.c, c.c}})
			got, reasons := picksOf(t, plan)
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q (reasons %q)", got, c.want, reasons)
			}
			if c.reason != "" && !strings.Contains(reasons["e2e/a TestFast"], c.reason) {
				t.Errorf("reason %q, want one that says %q", reasons["e2e/a TestFast"], c.reason)
			}
		})
	}
}

// A call of a function of the workspace within another's result is
// followed eight calls deep (pureDepth), and no deeper: a ninth is not
// known.
func TestAChainOfFunctionsOfTheWorkspaceIsFollowedEightCallsDeep(t *testing.T) {
	t.Parallel()
	// chain is libs/v/chain.go: link0 returns what link1 returns, and so on
	// to the last of n links, which returns its parameter.
	chain := func(n int) string {
		src := "package v\n"
		for i := range n - 1 {
			src += fmt.Sprintf("\nfunc link%d(s string) string { return link%d(s) }\n", i, i+1)
		}
		return src + fmt.Sprintf("\nfunc link%d(s string) string { return s }\n", n-1)
	}
	deep := "the initialiser of linked is not pure: "
	for i := range 8 {
		deep += fmt.Sprintf("it calls link%d, whose result is not pure: ", i)
	}
	deep += "it calls link8, which is not known to act on its arguments alone"
	for _, c := range []struct {
		links int
		why   string
	}{
		{links: 8},
		{links: 9, why: deep},
	} {
		t.Run(fmt.Sprint(c.links, " links"), func(t *testing.T) {
			t.Parallel()
			old := pureFile("", "var pattern = regexp.MustCompile(digits)\n\nvar linked = link0(\"x\")")
			updated := pureFile("", "var pattern = regexp.MustCompile(digits)\n\nvar linked = link0(\"y\")")
			plan := purePlan(t, old, map[string]string{"libs/v/chain.go": chain(c.links)}, map[string][2]string{"libs/v/v.go": {old, updated}})
			got, reasons := picksOf(t, plan)
			if c.why == "" {
				if len(got) > 0 || !slices.ContainsFunc(plan.Notes, func(note string) bool { return strings.Contains(note, "it is pure and cannot fail") }) {
					t.Errorf("picked %q (reasons %q), notes %q; want none picked, and a note that the initialiser cannot fail", got, reasons, plan.Notes)
				}
				return
			}
			if !slices.Equal(got, everyPureTest) {
				t.Errorf("picked %q, want every test (reasons %q)", got, reasons)
			}
			if reason := reasons["e2e/b TestSlow"]; !strings.HasSuffix(reason, ", and "+c.why) {
				t.Errorf("reason %q, want one that ends %q", reason, c.why)
			}
		})
	}
}

// The probe of a binary is its cheapest test that passed when recorded, the
// first by name among the cheapest; one that failed when recorded runs for
// itself.
func TestThePureProbeIsTheCheapestTestOfEachBinary(t *testing.T) {
	t.Parallel()
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		passedTest("e2e/a", "TestRead", 30, []string{"libs/v/v.go#Match"}),
		passedTest("e2e/a", "TestB", 5, nil),
		passedTest("e2e/a", "TestA", 5, nil),
		{Test: testimpact.Test{Package: "e2e/b", Name: "TestFailed", Millis: 1}},
		passedTest("e2e/b", "TestQuick", 10, nil),
		passedTest("e2e/b", "TestSlow", 40, nil),
	}, map[string]testimpact.Package{
		"e2e/a":  {Imports: []string{"libs/v"}},
		"e2e/b":  {Imports: []string{"libs/v"}},
		"libs/v": {Imports: []string{"libs/g"}},
		"libs/g": {},
	})
	old, updated := pureFile("", "var pattern = regexp.MustCompile(digits)"), pureFile("", "var pattern = regexp.MustCompile(digits + `$`)")
	treeOld, treeNew := pureTree(old), pureTree(updated)
	plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: m,
		Tests:   map[string][]string{"e2e/a": {"TestRead", "TestA", "TestB"}, "e2e/b": {"TestFailed", "TestQuick", "TestSlow"}},
		Source:  source{old: treeOld, updated: treeNew},
		Changes: []testimpact.Change{{Path: "libs/v/v.go", Status: 'M'}},
	})
	got, reasons := picksOf(t, plan)
	if want := []string{"e2e/a TestA", "e2e/a TestRead", "e2e/b TestFailed", "e2e/b TestQuick"}; !slices.Equal(got, want) {
		t.Errorf("picked %q, want %q (reasons %q)", got, want, reasons)
	}
	if !strings.Contains(reasons["e2e/b TestQuick"], "the cheapest test of its binary") {
		t.Errorf("TestQuick's reason %q, want the probe's", reasons["e2e/b TestQuick"])
	}
}

// DiffGo knows nothing of the file's package: it cannot tell that a name a
// selector stands on is an import, nor that the package does not declare
// its own string, and judges a call of either not pure.
func TestDiffGoJudgesWhetherALiveInitialiserIsPure(t *testing.T) {
	t.Parallel()
	const head = "package p\n\nimport \"regexp\"\n\n"
	cases := []struct {
		name, old, new string
		impure         string
	}{
		{"a conversion to a slice", "var b = []byte(\"a\")", "var b = []byte(\"b\")", ""},
		{"the address of a literal of one", "var b = &[][]byte{[]byte(\"a\")}", "var b = &[][]byte{[]byte(\"b\")}", ""},
		{"a conversion to a predeclared name", "var b = 1", "var b = string(rune(65))", "the initialiser of b is not pure: it calls string, which is not known to act on its arguments alone"},
		{"a call through an import", "var b = 1", "var b = regexp.MustCompile(`a`)", "the initialiser of b is not pure: it calls regexp.MustCompile, which is not known to act on its arguments alone"},
		{"a receive", "var b = 1", "var b = <-ch", "the initialiser of b is not pure: it receives from a channel"},
		{"a method of a value", "var b = 1", "var b = re.String()", "the initialiser of b is not pure: it calls re.String, which is not known to act on its arguments alone"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := testimpact.DiffGo([]byte(head+c.old+"\n"), []byte(head+c.new+"\n"))
			if !got.Live || got.Impure != c.impure || got.Probe {
				t.Errorf("Live %v, Impure %q, Probe %v; want Live, Impure %q", got.Live, got.Impure, got.Probe, c.impure)
			}
		})
	}
}

// descriptorImports are the imports of libs/v/v.go beside pureFile's: the
// generated package of example.v1, and protobuf's descriptors.
const descriptorImports = "\texamplev1 \"example.com/repo/libs/gen\"\n\t\"google.golang.org/protobuf/reflect/protoreflect\"\n"

// descriptorFiles is libs/gen/example.pb.go, in the shape protoc-gen-go
// generates for example.v1: a file's descriptor that the generated init
// function sets, and one that no function sets; and Plain, a variable that
// is no descriptor but has methods of the same names. more adds files.
func descriptorFiles(more map[string]string) map[string]string {
	files := map[string]string{
		"libs/gen/example.pb.go": "package examplev1\n\nimport (\n\tprotoreflect \"google.golang.org/protobuf/reflect/protoreflect\"\n\tprotoimpl \"google.golang.org/protobuf/runtime/protoimpl\"\n)\n\n" +
			"var File_example_v1_example_proto protoreflect.FileDescriptor\n\nvar File_unset_proto protoreflect.FileDescriptor\n\n" +
			"func init() { file_example_v1_example_proto_init() }\n\n" +
			"func file_example_v1_example_proto_init() {\n\tout := protoimpl.TypeBuilder{}.Build()\n\tFile_example_v1_example_proto = out.File\n}\n\n" +
			"var Plain plain\n\ntype plain struct{}\n\nfunc (plain) Methods() plain { return plain{} }\n\nfunc (plain) ByName(string) plain { return plain{} }\n",
	}
	maps.Copy(files, more)
	return files
}

// descriptorService is the declaration of a variable of libs/v that looks
// GreeterService up in the descriptor of example.v1.
const descriptorService = "var service = examplev1.File_example_v1_example_proto.Services().ByName(\"GreeterService\")\n\n"

func TestALookupInAProtobufDescriptorIsPure(t *testing.T) {
	t.Parallel()
	const probe = "it is pure, so it registers nothing and acts alike in every test of the binary, where it may still fail at start: the cheapest test of its binary"
	probes := []string{"e2e/a TestFast", "e2e/b TestQuick"}
	cases := []struct {
		name     string
		old, new string
		// probed is set where the read may fail: it dereferences a lookup
		// that may return nil, or indexes a list.
		probed bool
	}{
		{
			name: "a file-descriptor service lookup",
			old:  "var pattern = regexp.MustCompile(digits)\n\n" + descriptorService,
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar service = examplev1.File_example_v1_example_proto.Services().ByName(\"FarewellService\")",
		},
		{
			name:   "a method lookup through a package variable that is a service lookup",
			old:    "var pattern = regexp.MustCompile(digits)\n\n" + descriptorService + "var MethodSayHello = service.Methods().ByName(\"SayHello\")",
			new:    "var pattern = regexp.MustCompile(digits)\n\n" + descriptorService + "var MethodSayHello = service.Methods().ByName(\"SayGoodbye\")",
			probed: true,
		},
		{
			name:   "a chained service and method lookup",
			old:    "var pattern = regexp.MustCompile(digits)",
			new:    "var pattern = regexp.MustCompile(digits)\n\nvar MethodSayHello = examplev1.File_example_v1_example_proto.Services().ByName(\"GreeterService\").Methods().ByName(\"SayHello\")",
			probed: true,
		},
		{
			name: "a lookup by a name converted to protoreflect's, through a variable of a descriptor's type",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar service protoreflect.ServiceDescriptor = examplev1.File_example_v1_example_proto.Services().ByName(\"GreeterService\")",
			new: "var pattern = regexp.MustCompile(digits)\n\nvar service protoreflect.ServiceDescriptor = examplev1.File_example_v1_example_proto.Services().ByName(\"GreeterService\")\n\n" +
				"var input = service.Methods().ByName(protoreflect.Name(\"SayHello\")).Input().FullName()",
			probed: true,
		},
		{
			name: "the number of a file's services",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar services = examplev1.File_example_v1_example_proto.Services().Len()",
		},
		{
			name:   "a service by an index, which may be out of range",
			old:    "var pattern = regexp.MustCompile(digits)",
			new:    "var pattern = regexp.MustCompile(digits)\n\nvar first = examplev1.File_example_v1_example_proto.Services().Get(0)",
			probed: true,
		},
		{
			name:   "a lookup in a file's descriptor that no function of its file sets, which may be nil",
			old:    "var pattern = regexp.MustCompile(digits)",
			new:    "var pattern = regexp.MustCompile(digits)\n\nvar services = examplev1.File_unset_proto.Services()",
			probed: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old, updated := pureFile(descriptorImports, c.old), pureFile(descriptorImports, c.new)
			plan := purePlan(t, old, descriptorFiles(nil), map[string][2]string{"libs/v/v.go": {old, updated}})
			got, reasons := picksOf(t, plan)
			var want []string
			if c.probed {
				want = probes
			}
			if !slices.Equal(got, want) {
				t.Errorf("picked %q, want %q (reasons %q)", got, want, reasons)
			}
			for _, test := range got {
				if !strings.HasSuffix(reasons[test], probe) {
					t.Errorf("%s's reason %q, want the probe's", test, reasons[test])
				}
			}
			noted := slices.ContainsFunc(plan.Notes, func(note string) bool { return strings.Contains(note, "it is pure and cannot fail") })
			if noted == c.probed {
				t.Errorf("a note that the initialiser cannot fail = %v, want %v (notes %q)", noted, !c.probed, plan.Notes)
			}
		})
	}
}

func TestALookupInAProtobufDescriptorThatCannotBeToldIsNotPure(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		old, new string
		more     map[string]string
		why      string
	}{
		{
			name: "a lookup by a name that is no constant",
			old:  "var pattern = regexp.MustCompile(digits)\n\n" + descriptorService + "var MethodSayHello = service.Methods().ByName(\"SayHello\")",
			new:  "var pattern = regexp.MustCompile(digits)\n\n" + descriptorService + "var MethodSayHello = service.Methods().ByName(protoreflect.Name(from))",
			why:  "the initialiser of MethodSayHello is not pure: it calls service.Methods().ByName, which is not known to act on its arguments alone",
		},
		{
			name: "a descriptor's options, a method outside the list",
			old:  "var pattern = regexp.MustCompile(digits)\n\n" + descriptorService,
			new:  "var pattern = regexp.MustCompile(digits)\n\n" + descriptorService + "var options = service.Options()",
			why:  "the initialiser of options is not pure: it calls service.Options, which is not known to act on its arguments alone",
		},
		{
			name: "a lookup after a method outside the list",
			old:  "var pattern = regexp.MustCompile(digits)\n\n" + descriptorService,
			new:  "var pattern = regexp.MustCompile(digits)\n\n" + descriptorService + "var others = service.ParentFile().Services().ByName(\"FarewellService\")",
			why:  "the initialiser of others is not pure: it calls service.ParentFile().Services().ByName, which is not known to act on its arguments alone",
		},
		{
			name: "a root of another type with a Methods method",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar MethodSayHello = examplev1.Plain.Methods().ByName(\"SayHello\")",
			why:  "the initialiser of MethodSayHello is not pure: it calls examplev1.Plain.Methods().ByName, which is not known to act on its arguments alone",
		},
		{
			name: "a package variable of another type with a Methods method",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar service = examplev1.Plain",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar service = examplev1.Plain\n\nvar MethodSayHello = service.Methods().ByName(\"SayHello\")",
			why:  "the initialiser of MethodSayHello is not pure: it calls service.Methods().ByName, which is not known to act on its arguments alone",
		},
		{
			name: "an initialiser that was not pure",
			old:  "var pattern = regexp.MustCompile(digits)\n\nvar MethodSayHello = examplev1.Plain.Methods().ByName(\"SayHello\")",
			new:  "var pattern = regexp.MustCompile(digits)\n\nvar MethodSayHello = examplev1.File_example_v1_example_proto.Services().ByName(\"GreeterService\").Methods().ByName(\"SayHello\")",
			why:  "the old initialiser of MethodSayHello is not pure: it calls examplev1.Plain.Methods().ByName, which is not known to act on its arguments alone",
		},
		{
			name: "a generated package whose files do not parse",
			old:  "var pattern = regexp.MustCompile(digits)",
			new:  "var pattern = regexp.MustCompile(digits)\n\n" + descriptorService,
			more: map[string]string{"libs/gen/broken.go": "package examplev1\nfunc {"},
			why:  "the initialiser of service is not pure: it calls examplev1.File_example_v1_example_proto.Services().ByName, which is not known to act on its arguments alone",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old, updated := pureFile(descriptorImports, c.old), pureFile(descriptorImports, c.new)
			plan := purePlan(t, old, descriptorFiles(c.more), map[string][2]string{"libs/v/v.go": {old, updated}})
			got, reasons := picksOf(t, plan)
			if !slices.Equal(got, everyPureTest) {
				t.Errorf("picked %q, want every test (reasons %q)", got, reasons)
			}
			if reason := reasons["e2e/b TestSlow"]; !strings.HasSuffix(reason, ", and "+c.why) {
				t.Errorf("reason %q, want one that ends %q", reason, c.why)
			}
		})
	}
}
