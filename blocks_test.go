// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"bytes"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/fail"
)

// routeFile is a function with a branch, a switch, a loop and a function
// literal, and routeBlocks its blocks as go test -covermode=set names them
// (go 1.27), in the order of the file:
//
//	0  if n < 0              6  for i := 0; i < n; i++
//	1  return "refused"      7  out += "+"
//	2  out := ..; switch     8  run(func()
//	3  out = "mint"          9  out += "!"
//	4  out = "end"           10 return out
//	5  out = "step"          11 f() of run
const (
	routePath = "libs/p/p.go"
	routeFile = `package p

// Route says where a step's result goes.
func Route(kind string, n int) string {
	if n < 0 {
		return "refused"
	}
	out := "none"
	switch kind {
	case "mint":
		out = "mint"
	case "end":
		out = "end"
	default:
		out = "step"
	}
	for i := 0; i < n; i++ {
		out += "+"
	}
	run(func() {
		out += "!"
	})
	return out
}

func run(f func()) { f() }
`
)

var routeBlocks = []string{
	"5.2,5.11", "6.3,7.1", "8.2,9.14", "11.3,11.15", "13.3,13.14", "15.3,15.15",
	"17.2,17.25", "18.3,19.1", "20.2,20.13", "21.3,22.1", "23.2,23.12", "26.22,26.27",
}

// The blocks each test executed when it ran alone: Route("mint", 0),
// Route("end", 2), Route("x", -1) and Route("x", 1).
var routeRuns = map[string]string{
	"TestMint":    "101100101111",
	"TestEnd":     "101010111111",
	"TestRefused": "110000000000",
	"TestStep":    "101001111111",
}

// routeProfile is the coverage profile of a test that executed the blocks
// marked "1" in run.
func routeProfile(run string) string {
	var text strings.Builder
	text.WriteString("mode: set\n")
	for i, block := range routeBlocks {
		text.WriteString(testimpact.FixturePrefix + routePath + ":" + block + " 1 " + run[i:i+1] + "\n")
	}
	return text.String()
}

// recordRoute folds the profiles of runs, by test name, as a recording does:
// the recorded tests and where the blocks of each function stand.
func recordRoute(t *testing.T, src string, runs map[string]string) ([]testimpact.Recorded, map[string]testimpact.Layout) {
	t.Helper()
	profiles := testimpact.NewProfiles(func(file string) []byte {
		if file == routePath {
			return []byte(src)
		}
		return nil
	})
	names := make([]string, 0, len(runs))
	for name := range runs {
		names = append(names, name)
	}
	slices.Sort(names)
	var tests []testimpact.Recorded
	for _, name := range names {
		var blocks []testimpact.Block
		if err := testimpact.ReadProfile(strings.NewReader(routeProfile(runs[name])), testimpact.FixturePrefix, func(b testimpact.Block) { blocks = append(blocks, b) }); err != nil {
			t.Fatalf("ReadProfile: %v", err)
		}
		rec := testimpact.Recorded{Test: testimpact.Test{Package: "libs/p", Name: name, Passed: true, Millis: 10}}
		profiles.Add(blocks, true, &rec)
		tests = append(tests, rec)
	}
	return tests, profiles.Layouts()
}

var routePackages = map[string]testimpact.Package{"libs/p": {}}

// routeMap is the map of format 3 of the four tests of routeRuns.
func routeMap(t *testing.T) *testimpact.Map {
	t.Helper()
	tests, layouts := recordRoute(t, routeFile, routeRuns)
	return testimpact.BuildBlocks("c0", "libs/p", nil, tests, routePackages, layouts)
}

// routePlan selects for a change of routeFile into updated, judged from its
// base, and returns the picked tests' names and the first one's reason.
func routePlan(t *testing.T, m *testimpact.Map, old, updated string, blocks bool) ([]string, string) {
	t.Helper()
	// The tree has the tests the map holds.
	var recorded []string
	for _, test := range m.Tests {
		recorded = append(recorded, test.Name)
	}
	plan := testimpact.Select(testimpact.Input{Config: fixtureConfig(t),
		Map: m, Blocks: blocks,
		Tests:   map[string][]string{"libs/p": recorded},
		Source:  source{old: map[string]string{routePath: old}, updated: map[string]string{routePath: updated}},
		Changes: []testimpact.Change{{Path: routePath, Status: 'M'}},
	})
	var names []string
	reason := ""
	for i, pick := range plan.Picks {
		names = append(names, pick.Name)
		if i == 0 {
			reason = pick.Reason
		}
	}
	return names, reason
}

const (
	byBlock    = "executed libs/p/p.go Route, which changed in a block the test executed"
	byFunction = "executed libs/p/p.go Route, which changed"
)

var everyRouteTest = []string{"TestEnd", "TestMint", "TestRefused", "TestStep"}

func TestAChangeInsideAFunctionReachesOnlyTheTestsThatExecutedItsBlock(t *testing.T) {
	t.Parallel()
	entered := []string{"TestEnd", "TestMint", "TestStep"}
	cases := []struct {
		name       string
		from, to   string
		want       []string
		wantReason string
	}{
		{"one case of a switch", `out = "mint"`, `out = "minted"`, []string{"TestMint"}, byBlock},
		{"a loop's body, which a run of no round never entered", `out += "+"`, `out += "-"`, []string{"TestEnd", "TestStep"}, byBlock},
		{"a condition every caller evaluates", "if n < 0 {", "if n < 1 {", everyRouteTest, byBlock},
		{"two blocks at once", "", "", []string{"TestEnd", "TestRefused"}, byBlock},
		// The edges of a block. The block of "out := .. ; switch kind"
		// starts at the token after the if's closing brace and ends before
		// the switch's opening one.
		{"the first token of a block", `out := "none"`, `total := "none"; out := total`, entered, byBlock},
		{"a block's last token", "switch kind {", "switch kind + \"\" {", entered, byBlock},
		{"the token after a block's end: a case's own line stands in no block, the switch answers", `case "end":`, `case "end", "stop":`, entered, byBlock},
		{"a statement put before a block's first", "\t\tout += \"!\"\n", "\t\tout += \"?\"\n\t\tout += \"!\"\n", entered, byBlock},
		{"a statement put after a list's last", "\t\tout += \"!\"\n", "\t\tout += \"!\"\n\t\tout += \"?\"\n", entered, byBlock},
		{"the body of a function literal", `out += "!"`, `out += "!!"`, entered, byBlock},
		{"a new case, which may take what another case took", "\tdefault:\n", "\tcase \"hold\":\n\t\tout = \"hold\"\n\tdefault:\n", entered, byBlock},
		// The tests that did not enter the if's body now execute the else:
		// a diff's lines would name the body's block alone.
		{"an else added to an if", "\t\treturn \"refused\"\n\t}\n", "\t\treturn \"refused\"\n\t} else {\n\t\tn++\n\t}\n", everyRouteTest, byBlock},
		// Where no block can answer, the function does, as before.
		{"the function's signature", "n int) string {", "n int64) string {", everyRouteTest, byFunction},
		{"a label: control no longer passes statement by statement", "\tfor i := 0; i < n; i++ {\n", "again:\n\tfor i := 0; i < n; i++ {\n\t\tif i > 9 {\n\t\t\tcontinue again\n\t\t}\n", everyRouteTest, byFunction},
	}
	m := routeMap(t)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			updated := strings.Replace(routeFile, c.from, c.to, 1)
			if c.from == "" {
				updated = strings.Replace(strings.Replace(routeFile, `"refused"`, `"no"`, 1), `out = "end"`, `out = "done"`, 1)
			}
			if updated == routeFile {
				t.Fatalf("the case changes nothing")
			}
			got, reason := routePlan(t, m, routeFile, updated, true)
			if !slices.Equal(got, c.want) || reason != c.wantReason {
				t.Errorf("picked %q for %q, want %q for %q", got, reason, c.want, c.wantReason)
			}
		})
	}
}

func TestAStatementWhereNoBlockStandsIsAnsweredByTheStatementAroundIt(t *testing.T) {
	t.Parallel()
	// The empty body of the if is a block without a token (its braces are
	// no code): a statement put into it stands in no block.
	const before = "package p\n\nfunc Idle(n int) int {\n\tif n > 0 {\n\t}\n\treturn n\n}\n"
	const after = "package p\n\nfunc Idle(n int) int {\n\tif n > 0 {\n\t\tn++\n\t}\n\treturn n\n}\n"
	profile := "mode: set\n" +
		testimpact.FixturePrefix + routePath + ":4.2,4.11 1 1\n" +
		testimpact.FixturePrefix + routePath + ":4.12,4.12 0 0\n" +
		testimpact.FixturePrefix + routePath + ":6.2,6.10 1 1\n"
	profiles := testimpact.NewProfiles(func(string) []byte { return []byte(before) })
	var blocks []testimpact.Block
	if err := testimpact.ReadProfile(strings.NewReader(profile), testimpact.FixturePrefix, func(b testimpact.Block) { blocks = append(blocks, b) }); err != nil {
		t.Fatalf("ReadProfile: %v", err)
	}
	rec := testimpact.Recorded{Test: testimpact.Test{Package: "libs/p", Name: "TestIdle", Passed: true}}
	profiles.Add(blocks, true, &rec)
	m := testimpact.BuildBlocks("c0", "libs/p", nil, []testimpact.Recorded{rec}, routePackages, profiles.Layouts())
	plan := testimpact.Select(testimpact.Input{Config: fixtureConfig(t),
		Map: m, Blocks: true, Tests: map[string][]string{"libs/p": {"TestIdle"}},
		Source:  source{old: map[string]string{routePath: before}, updated: map[string]string{routePath: after}},
		Changes: []testimpact.Change{{Path: routePath, Status: 'M'}},
	})
	// The empty body's block holds no token; the if that holds the body
	// does, and stands for it.
	if len(plan.Picks) != 1 || plan.Picks[0].Reason != "executed libs/p/p.go Idle, which changed in a block the test executed" {
		t.Errorf("picks = %+v, want TestIdle by the block of the if around the empty body", plan.Picks)
	}
}

func TestBlocksStandWhereTheFunctionsTokensAreNotItsLines(t *testing.T) {
	t.Parallel()
	m := routeMap(t)
	// The function moved down its file and got a comment inside since the
	// map was recorded: its tokens are the same, so are its blocks.
	moved := strings.Replace(routeFile, "// Route says", "// A comment.\n\nvar early = 1\n\n// Route says", 1)
	moved = strings.Replace(moved, "\tout := \"none\"\n", "\t// Nothing yet.\n\n\tout := \"none\"\n", 1)
	got, reason := routePlan(t, m, moved, strings.Replace(moved, `out = "mint"`, `out = "minted"`, 1), true)
	if want := []string{"TestMint"}; !slices.Equal(got, want) || reason != byBlock {
		t.Errorf("picked %q for %q, want %q for %q", got, reason, want, byBlock)
	}
	// The same lines moved and nothing else: no function changed.
	if got, _ := routePlan(t, m, routeFile, moved, true); len(got) != 0 {
		t.Errorf("picked %q for a function that only moved, want none", got)
	}
	// Another text of the function at the map's commit than the one the
	// blocks are of: they say nothing, and the function answers.
	other := strings.Replace(routeFile, "\tout := \"none\"\n", "\tout := \"none\"\n\tout += \"\"\n", 1)
	got, reason = routePlan(t, m, other, strings.Replace(other, `out = "mint"`, `out = "minted"`, 1), true)
	if !slices.Equal(got, everyRouteTest) || reason != byFunction {
		t.Errorf("picked %q for %q, want %q for %q: the map's blocks are of another text", got, reason, everyRouteTest, byFunction)
	}
}

func TestAMapWithoutBlocksAndARecordingsPlanDecideByTheFunction(t *testing.T) {
	t.Parallel()
	edited := strings.Replace(routeFile, `out = "mint"`, `out = "minted"`, 1)
	tests, _ := recordRoute(t, routeFile, routeRuns)
	for i := range tests {
		tests[i].Seen = nil
	}
	// A map as format 2 held it: the functions alone.
	old := testimpact.Build("c0", "libs/p", nil, tests, routePackages)
	if len(old.Blocks) != 0 || len(old.Tests[0].Seen) != 0 {
		t.Fatalf("a map built without blocks holds %d functions' blocks", len(old.Blocks))
	}
	for _, blocks := range []bool{true, false} {
		got, reason := routePlan(t, old, routeFile, edited, blocks)
		if !slices.Equal(got, everyRouteTest) || reason != byFunction {
			t.Errorf("a map without blocks, Blocks %v: picked %q for %q, want %q for %q", blocks, got, reason, everyRouteTest, byFunction)
		}
	}
	// The recording after a landing does not ask for blocks: it records
	// every test that executed the changed function.
	got, reason := routePlan(t, routeMap(t), routeFile, edited, false)
	if !slices.Equal(got, everyRouteTest) || reason != byFunction {
		t.Errorf("a map with blocks, Blocks false: picked %q for %q, want %q for %q", got, reason, everyRouteTest, byFunction)
	}
}

func TestAFunctionExecutedOnlySometimesIsNotJudgedByItsBlocks(t *testing.T) {
	t.Parallel()
	m := routeMap(t)
	m.Sometimes = []int{slices.Index(m.Funcs, "libs/p/p.go#Route")}
	got, reason := routePlan(t, m, routeFile, strings.Replace(routeFile, `out = "mint"`, `out = "minted"`, 1), true)
	if !slices.Equal(got, everyRouteTest) || reason != byFunction {
		t.Errorf("picked %q for %q, want %q for %q", got, reason, everyRouteTest, byFunction)
	}
}

func TestATestRecordedTwiceKeepsTheBlocksOfBothRecordings(t *testing.T) {
	t.Parallel()
	head := map[string][]string{"libs/p": {"TestMint", "TestStep"}}
	never := func(string) bool { return false }
	before := func() *testimpact.Map {
		tests, layouts := recordRoute(t, routeFile, map[string]string{"TestMint": routeRuns["TestMint"], "TestStep": routeRuns["TestStep"]})
		return testimpact.BuildBlocks("c0", "libs/p", nil, tests, routePackages, layouts)
	}
	// TestMint is recorded again and takes the case "end" this time, with
	// two rounds of the loop; TestStep is carried.
	tests, layouts := recordRoute(t, routeFile, map[string]string{"TestMint": routeRuns["TestEnd"]})
	fresh := testimpact.BuildBlocks("c1", "libs/p", nil, tests, routePackages, layouts)
	m, err := testimpact.Carry(fixtureConfig(t), before(), fresh, false, head, never, nil)
	if err != nil {
		t.Fatalf("Carry: %v", err)
	}
	// TestMint's record holds the blocks of both recordings: the two cases
	// and the loop's body. Those are the blocks its two recordings do not
	// share, so they are marked as executed only sometimes, and a change in
	// one of them reaches every test that executed the function.
	route := slices.Index(m.Funcs, "libs/p/p.go#Route")
	mint := m.Tests[slices.IndexFunc(m.Tests, func(test testimpact.Test) bool { return test.Name == "TestMint" })]
	if got, want := m.Blocks[route].Seen[mint.Seen[slices.Index(mint.Executed, route)]], "dd07"; got != want {
		t.Errorf("the blocks of TestMint = %s, want %s: those of both recordings", got, want)
	}
	if got, want := m.Blocks[route].Sometimes, "9800"; got != want {
		t.Errorf("the blocks executed only sometimes = %s, want %s", got, want)
	}
	both := []string{"TestMint", "TestStep"}
	for _, c := range []struct {
		from, to   string
		want       []string
		wantReason string
	}{
		{`out = "mint"`, `out = "minted"`, both, byFunction},
		{`out = "end"`, `out = "ended"`, both, byFunction},
		{`out += "+"`, `out += "-"`, both, byFunction},
		// Blocks both recordings agree on are judged as blocks.
		{`out = "step"`, `out = "stepped"`, []string{"TestStep"}, byBlock},
		{`"refused"`, `"no"`, nil, ""},
		{`return out`, `return out + ""`, both, byBlock},
	} {
		got, reason := routePlan(t, m, routeFile, strings.Replace(routeFile, c.from, c.to, 1), true)
		if !slices.Equal(got, c.want) || reason != c.wantReason {
			t.Errorf("a change of %s: picked %q for %q, want %q for %q", c.from, got, reason, c.want, c.wantReason)
		}
	}

	// A recording made on another text of the function: what the map
	// before says of TestStep's blocks is of the text before, so of
	// TestStep the map says only that it executed the function. TestMint's
	// blocks are those of its new recording alone.
	changed := strings.Replace(routeFile, `"none"`, `"nil!"`, 1)
	tests, layouts = recordRoute(t, changed, map[string]string{"TestMint": routeRuns["TestEnd"]})
	fresh = testimpact.BuildBlocks("c1", "libs/p", nil, tests, routePackages, layouts)
	if m, err = testimpact.Carry(fixtureConfig(t), before(), fresh, false, head, never, nil); err != nil {
		t.Fatalf("Carry: %v", err)
	}
	plan := testimpact.Select(testimpact.Input{Config: fixtureConfig(t),
		Map: m, Blocks: true, Tests: head,
		Source:  source{old: map[string]string{routePath: changed}, updated: map[string]string{routePath: strings.Replace(changed, `"refused"`, `"no"`, 1)}},
		Changes: []testimpact.Change{{Path: routePath, Status: 'M'}},
	})
	if len(plan.Picks) != 1 || plan.Picks[0].Name != "TestStep" || plan.Picks[0].Reason != "executed libs/p/p.go Route, which changed, and the map does not say which of its blocks the test executed" {
		t.Errorf("picks = %+v, want TestStep alone, whose blocks the map does not say", plan.Picks)
	}
}

func TestAMapWithBlocksSurvivesWritingAndAnOlderFormatIsStillRead(t *testing.T) {
	t.Parallel()
	m := routeMap(t)
	route := slices.Index(m.Funcs, "libs/p/p.go#Route")
	if got, want := len(m.Blocks[route].At), 22; got != want {
		t.Fatalf("Route has %d numbers of blocks, want %d: eleven blocks", got, want)
	}
	// Four tests, four sets: none executed the same blocks.
	if got, want := m.Blocks[route].Seen, []string{"d507", "4d07", "0300", "e507"}; !slices.Equal(got, want) {
		t.Errorf("the sets of Route = %q, want %q", got, want)
	}
	var buf bytes.Buffer
	if err := m.Write(&buf); err != nil {
		t.Fatalf("Write: %v", err)
	}
	read, err := testimpact.Read(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if !reflect.DeepEqual(read, m) {
		t.Errorf("the map read back differs from the one written")
	}
	// Two shards of one recording fold into the same map.
	tests, layouts := recordRoute(t, routeFile, routeRuns)
	one := testimpact.BuildBlocks("c0", "libs/p", nil, tests[:1], routePackages, layouts)
	two := testimpact.BuildBlocks("c0", "libs/p", nil, tests[1:], routePackages, layouts)
	merged, err := testimpact.Merge([]*testimpact.Map{one, two})
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	merged.Paths, merged.Linked = nil, nil
	if !reflect.DeepEqual(merged, m) {
		t.Errorf("two shards merged differ from the map of the whole recording")
	}

	// The format before is read, and decides by the function.
	old := *m
	old.Format, old.Blocks = testimpact.Format-1, nil
	old.Tests = slices.Clone(m.Tests)
	for i := range old.Tests {
		old.Tests[i].Seen = nil
	}
	buf.Reset()
	if err := old.Write(&buf); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if _, err := testimpact.Read(&buf); err != nil {
		t.Errorf("a map of format %d: %v, want it read", testimpact.Format-1, err)
	}

	// A test that names a set its function does not hold is refused.
	bad := *m
	bad.Tests = slices.Clone(m.Tests)
	bad.Tests[0].Seen = slices.Clone(m.Tests[0].Seen)
	bad.Tests[0].Seen[0] = 99
	buf.Reset()
	if err := bad.Write(&buf); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if _, err := testimpact.Read(&buf); !fail.Has(err, testimpact.CodeMap) {
		t.Errorf("a test that names a set its function does not hold: %v, want %s", err, testimpact.CodeMap)
	}
}
