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

// pureTree is the tree around libs/v/v.go, which is v.
func pureTree(v string) map[string]string {
	return map[string]string{
		"libs/v/v.go": v,
		"libs/g/g.go": "package g\n\nconst Pattern = `^[a-z]+$`\n\ntype Code string\n\nconst NotFound Code = \"not_found\"\n\nvar Bytes = []byte(\"ab\")\n\n" +
			"type Member interface{ Hold() }\n\nvar Registry registry\n\ntype registry struct{}\n\nfunc (registry) Add(string) int { return 0 }\n\nfunc Register(func()) int { return 0 }\n\nvar Table = map[string]int{}\n",
		"libs/c/c.go":         "package c\n\nfunc Find() {}\n",
		"libs/z/z.go":         "package z\n\nfunc Z() {}\n",
		"libs/regexp/re.go":   "package regexp\n\nfunc MustCompile(string) int { return 0 }\n",
		"e2e/a/a_test.go":     "package a\n",
		"e2e/b/b_test.go":     "package b\n",
		"libs/v/other.go":     "package v\n\nfunc source() string { return digits }\n\nfunc compile(s string) *regexp.Regexp { return regexp.MustCompile(s) }\n",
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
			name: "a call of the package's own function",
			old:  "var pattern = compile(digits)",
			new:  "var pattern = compile(`^` + digits)",
			why:  "the initialiser of pattern is not pure: it calls compile, which is not known to act on its arguments alone",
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
			why:  "the old initialiser of pattern is not pure: it calls compile, which is not known to act on its arguments alone",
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
			c:      "package c\n\nimport \"example.com/repo/libs/g\"\n\n" + structure + "var _ g.Member = newMember()\n\nfunc newMember() *member { return nil }\n\nfunc Find() {}\n",
			want:   everyPureTest,
			reason: "the initialiser of _ is not pure: it calls newMember, which is not known to act on its arguments alone",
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
