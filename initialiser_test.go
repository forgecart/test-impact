// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The cases of this file are initialisers that name a changed type and run
// nothing when a process starts: they reach no test whose binary only links
// the package.

// initialiserMap: one recorded test, e2e/x TestOther, whose binary links the
// packages it is given and which executed none of their functions.
func initialiserMap(packages map[string]testimpact.Package) *testimpact.Map {
	return testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/x", Name: "TestOther", Passed: true}, Funcs: []string{"e2e/x/x_test.go#TestOther"}},
	}, packages)
}

// pickedOf selects over m for a change to file between the two trees, and
// returns each pick as "<package> <name>" with its reason; every test, as
// "every test", when the plan runs them all.
func pickedOf(t testing.TB, cfg *testimpact.Config, m *testimpact.Map, old, updated map[string]string, file string) (picked, reasons []string) {
	plan := selectPlan(t, testimpact.Input{Config: cfg,
		Map:     m,
		Tests:   map[string][]string{"e2e/x": {"TestOther"}},
		Source:  source{old: old, updated: updated},
		Changes: []testimpact.Change{{Path: file, Status: 'M'}},
	})
	if plan.Mode == testimpact.ModeFull {
		return []string{"every test"}, plan.Full
	}
	for _, pick := range plan.Picks {
		picked = append(picked, pick.Package+" "+pick.Name)
		reasons = append(reasons, pick.Reason)
	}
	return picked, reasons
}

// landerTree is libs/g with the file behind.go it is given, beside libs/l,
// whose own type Lander is no type of libs/g.
func landerTree(behind string) map[string]string {
	return map[string]string{
		"libs/g/holds.go":  "package g\n\ntype Holds struct {\n\tn int\n}\n",
		"libs/g/lander.go": "package g\n\ntype Lander struct{ h *Holds }\n\nfunc (*Lander) Enqueue() {}\n",
		"libs/g/behind.go": behind,
		"libs/l/l.go":      "package l\n\ntype Lander struct{}\n\nfunc (*Lander) Enqueue() {}\n",
		"e2e/x/x_test.go":  "package x\n\nfunc TestOther(t *testing.T) {}\n",
	}
}

func TestANameAnImportQualifiesIsNoUseOfTheChangedName(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		behind string
		want   []string
		reason string
	}{
		{
			"another package's Lander through the file's import",
			"package g\n\nimport \"example.com/repo/libs/l\"\n\ntype enqueuer interface{ Enqueue() }\n\nvar _ enqueuer = (*l.Lander)(nil)\n",
			nil,
			"",
		},
		{
			"the package's own Lander named bare in an initialiser that calls",
			"package g\n\ntype enqueuer interface{ Enqueue() }\n\nvar _ enqueuer = wrap(&Lander{})\n\nfunc wrap(w *Lander) enqueuer {\n\tw.Enqueue()\n\treturn w\n}\n",
			[]string{"e2e/x TestOther"},
			"the initialiser of a variable of libs/g/behind.go",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m := initialiserMap(map[string]testimpact.Package{
				"e2e/x":  {Imports: []string{"libs/g"}},
				"libs/g": {Imports: []string{"libs/l"}},
				"libs/l": {},
			})
			old := landerTree(c.behind)
			updated := landerTree(c.behind)
			updated["libs/g/holds.go"] = "package g\n\ntype Holds struct {\n\tn int\n}\n\nfunc (h Holds) Stack() int { return h.n }\n"
			got, reasons := pickedOf(t, fixtureConfig(t), m, old, updated, "libs/g/holds.go")
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q (reasons %q)", got, c.want, reasons)
			}
			for _, reason := range reasons {
				if !strings.Contains(reason, c.reason) {
					t.Errorf("reason %q, want one that names %q", reason, c.reason)
				}
			}
		})
	}
}

// guardFile is libs/x/guard.go with the fields of Guard it is given and the
// declarations of rest after its own.
func guardFile(fields, rest string) string {
	return "package x\n\ntype Guard struct {\n" + fields + "}\n\ntype Adapter struct{ g *Guard }\n\nfunc (*Adapter) Record() {}\n" + rest
}

func TestANilPointerToAStructTypeRunsNothingAtStart(t *testing.T) {
	t.Parallel()
	const (
		before    = "\topen bool\n"
		grown     = "\topen bool\n\tlimit int\n"
		assertion = "\nvar _ Recorder = (*Adapter)(nil)\n"
	)
	cases := []struct {
		name               string
		guardOld, guardNew string
		extra              map[string]string
		want               []string
	}{
		{
			"in the file of the changed type",
			guardFile(before, assertion), guardFile(grown, assertion),
			nil,
			nil,
		},
		{
			"in another file of the package",
			guardFile(before, ""), guardFile(grown, ""),
			map[string]string{"libs/x/assert.go": "package x\n\nvar _ Recorder = (*Adapter)(nil)\n"},
			nil,
		},
		{
			"in a package that imports it",
			guardFile(before, ""), guardFile(grown, ""),
			map[string]string{"libs/y/assert.go": "package y\n\nimport \"example.com/repo/libs/x\"\n\nvar _ I = (*x.Adapter)(nil)\n"},
			nil,
		},
		{
			"added beside the type",
			guardFile(before, ""), guardFile(before, assertion),
			nil,
			nil,
		},
		{
			"an operand that calls",
			guardFile(before, "\nvar _ Recorder = (*Adapter)(base())\n\nvar last *Adapter\n\nfunc base() *Adapter {\n\tlast = &Adapter{}\n\treturn last\n}\n"),
			guardFile(grown, "\nvar _ Recorder = (*Adapter)(base())\n\nvar last *Adapter\n\nfunc base() *Adapter {\n\tlast = &Adapter{}\n\treturn last\n}\n"),
			nil,
			[]string{"e2e/x TestOther"},
		},
		{
			"an operand that calls in a package that imports it",
			guardFile(before, ""), guardFile(grown, ""),
			map[string]string{"libs/y/assert.go": "package y\n\nimport \"example.com/repo/libs/x\"\n\nvar _ I = (*x.Adapter)(base())\n\nvar last *x.Adapter\n\nfunc base() *x.Adapter {\n\tlast = &x.Adapter{}\n\treturn last\n}\n"},
			[]string{"e2e/x TestOther"},
		},
		{
			"an operand a function of the workspace only returns",
			guardFile(before, "\nvar _ Recorder = (*Adapter)(base())\n\nvar last *Adapter\n\nfunc base() *Adapter { return last }\n"),
			guardFile(grown, "\nvar _ Recorder = (*Adapter)(base())\n\nvar last *Adapter\n\nfunc base() *Adapter { return last }\n"),
			nil,
			nil,
		},
		{
			// The predeclared nil: the package declares none of its own.
			"a nil pointer to an array type",
			guardFile(before, "\ntype Ring [2]*Guard\n\nvar _ = (*Ring)(nil)\n"),
			guardFile(grown, "\ntype Ring [2]*Guard\n\nvar _ = (*Ring)(nil)\n"),
			nil,
			nil,
		},
		{
			// A slice converted to a pointer to an array panics when it is
			// too short.
			"a pointer to an array type from the package's own nil",
			guardFile(before, "\ntype Ring [2]*Guard\n\nvar nil = []*Guard{}\n\nvar _ = (*Ring)(nil)\n"),
			guardFile(grown, "\ntype Ring [2]*Guard\n\nvar nil = []*Guard{}\n\nvar _ = (*Ring)(nil)\n"),
			nil,
			[]string{"e2e/x TestOther"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m := initialiserMap(map[string]testimpact.Package{
				"e2e/x":  {Imports: []string{"libs/x", "libs/y"}},
				"libs/y": {Imports: []string{"libs/x"}},
				"libs/x": {},
			})
			old := map[string]string{
				"libs/x/recorder.go": "package x\n\ntype Recorder interface{ Record() }\n",
				"libs/y/y.go":        "package y\n\ntype I interface{ Record() }\n",
				"e2e/x/x_test.go":    "package x\n\nfunc TestOther(t *testing.T) {}\n",
			}
			for file, body := range c.extra {
				old[file] = body
			}
			updated := map[string]string{}
			for file, body := range old {
				updated[file] = body
			}
			old["libs/x/guard.go"] = c.guardOld
			updated["libs/x/guard.go"] = c.guardNew
			got, reasons := pickedOf(t, fixtureConfig(t), m, old, updated, "libs/x/guard.go")
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q (reasons %q)", got, c.want, reasons)
			}
		})
	}
}

// initialiserCase is one package-level variable as a file of libs/x
// declares it, with what the file needs beside it (decls, imports), and
// whether its initialiser may run code or fail when a process starts. Each
// "work" case is a form that panics, calls or receives at start, or one
// whose safety the text alone cannot show (inertStrict).
type initialiserCase struct {
	name, imports, decls, value string
	work                        bool
}

// initialiserCases are the cases of inertStrict, which judges the
// initialisers of a package a first-time import links anew
// (startup_test.go); the rule Live judges the same cases by its own,
// looser rule here. libs/q/v2 is a package q with a struct type T{F int}
// and a constant Const; remarkv1 a generated package with an enum Kind.
var initialiserCases = []initialiserCase{
	{"a field read through a nil pointer", "", "type T struct{ F int }\n\nvar p *T\n", "p.F", true},
	{"a promoted field through a nil embedded pointer", "", "type E struct{ F int }\n\ntype T struct{ *E }\n\nvar t T\n", "t.F", true},
	{"a method value of a nil interface", "", "type I interface{ M() }\n\nvar i I\n", "i.M", true},
	{"interfaces compared", "", "var a, b any\n", "a == b", true},
	{"a shift by a variable", "", "var n = -1\n", "1 << n", true},
	{"a map keyed by an interface with a variable key", "", "var k any = []int{1}\n", "map[any]int{k: 1}", true},
	{"an index", "", "var a []int\n\nvar n int\n", "a[n]", true},
	{"a type assertion", "", "var y any\n\ntype T struct{}\n", "y.(T)", true},
	{"a dereference", "", "var p *int\n", "*p", true},
	{"a division", "", "var n, m int\n", "n / m", true},
	{"a remainder", "", "var n, m int\n", "n % m", true},
	{"a conversion", "", "var s []int\n", "[2]int(s)", true},
	{"a conversion that cannot fail", "\"time\"", "", "time.Duration(5)", false},
	{"a receive", "", "var ch chan int\n", "<-ch", true},
	{"a key that a map may have, of a type that cannot be resolved", "\"example.com/q\"", "var Name any = []int{1}\n", "q.T{Name: 1}", true},
	{"a key that nothing declares, which is a field's", "\"example.com/q\"", "var v int\n", "q.T{Name: v}", false},
	{"a selector on a value that is no package", "", "func g() {}\n", "struct{ F func() }{F: g}.F", true},
	{"a redeclared key type", "", "type string = any\n\nvar k string = []int{1}\n", "map[string]int{k: 1}", true},
	{"a variable named like the base of an import path", "\"example.com/repo/libs/q/v2\"", "var v2 *q.T\n", "v2.F", true},
	{"a call", "", "var n int\n\nfunc g() int {\n\tn++\n\treturn n\n}\n", "g()", true},
	{"a call of a function that returns a constant", "", "func g() int { return 1 }\n", "g()", true},
	{
		"a map of enum values, as the questionnaire pack declares",
		"remarkv1 \"example.com/repo/libs/lectures/api/gen/example/remark/v1\"", "",
		"map[string]remarkv1.Kind{\"a\": remarkv1.Kind_A, \"b\": remarkv1.Kind_B}", false,
	},
	{"a nil pointer to a struct type", "", "type T struct{ A int }\n", "(*T)(nil)", false},
	{"a shift of two literals", "", "", "1 << 3", false},
	{"a function literal that calls", "", "func g() int { return 1 }\n", "func() int { return g() }", false},
	{"a constant of an import whose path's base is not its name", "\"example.com/repo/libs/q/v2\"", "", "q.Const", false},
	{"a struct of the package keyed by its fields", "\"example.com/repo/libs/q/v2\"", "type T struct{ A int }\n", "&T{A: q.Const}", false},
	{"a struct of an imported workspace package keyed by its fields", "\"example.com/repo/libs/q/v2\"", "var v int\n", "q.T{F: v}", false},
	{"a slice of string literals", "", "", "[]string{\"x\"}", false},
	{"a map keyed by a predeclared type with a variable key", "", "var k = \"a\"\n", "map[string]int{k: 1}", false},
	{"elided struct literals in a slice", "", "type T struct{ A int }\n\nvar v int\n", "[]*T{{A: v}, {A: 2}}", false},
}

// initialiserTree is libs/x with the file v.go that declares the case's
// variable x (and nothing when declare is false), beside libs/q/v2 and a
// generated enum.
func initialiserTree(c initialiserCase, declare bool) map[string]string {
	imports := ""
	if c.imports != "" {
		imports = "import " + c.imports + "\n\n"
	}
	v := "package x\n\n" + imports + c.decls
	if declare {
		v += "\nvar x = " + c.value + "\n"
	}
	if c.imports != "" && !declare {
		// The import is used by what the case declares alone: without it
		// the file keeps the import, as a blank one.
		v = "package x\n\nimport _ " + c.imports[strings.LastIndexByte(c.imports, ' ')+1:] + "\n\n" + c.decls
	}
	return map[string]string{
		"libs/x/v.go":    v,
		"libs/q/v2/q.go": "package q\n\ntype T struct{ F int }\n\nconst Const = 1\n",
		"libs/lectures/api/gen/example/remark/v1/remark.pb.go": "package remarkv1\n\ntype Kind int32\n\nconst (\n\tKind_A Kind = 1\n\tKind_B Kind = 2\n)\n",
		"e2e/x/x_test.go": "package x\n\nfunc TestOther(t *testing.T) {}\n",
	}
}

// The rule Live counts a new or changed initialiser as work, and picks
// every test whose binary links its package, only when it calls or
// receives (inert) and is not pure (pure.go): of the cases of inertStrict,
// the conversion, the receive and the call of a function that writes a
// variable, not the call of one that only returns a constant. The
// stricter judgement guards only the rules that
// narrow (a first-time import, a registry-only init function), so that no
// selection the rule Live made before is widened; the forms it lets through
// that can fail at start are a gap of that rule, to be closed on its own.
func TestTheLiveRuleCountsOnlyACallOrAReceiveAsWork(t *testing.T) {
	t.Parallel()
	live := map[string]bool{"a conversion": true, "a receive": true, "a call": true}
	for _, c := range initialiserCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m := initialiserMap(map[string]testimpact.Package{
				"e2e/x":  {Imports: []string{"libs/x"}},
				"libs/x": {Imports: []string{"libs/q/v2", "libs/lectures/api/gen/example/remark/v1"}},
			})
			old, updated := initialiserTree(c, false), initialiserTree(c, true)
			got, reasons := pickedOf(t, fixtureConfig(t), m, old, updated, "libs/x/v.go")
			var want []string
			if live[c.name] {
				want = []string{"e2e/x TestOther"}
			}
			if !slices.Equal(got, want) {
				t.Errorf("var x = %s: picked %q, want %q (reasons %q)", c.value, got, want, reasons)
			}
		})
	}
}
