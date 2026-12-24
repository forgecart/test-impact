// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The kit's held fixture in these tests: routeFile's Route is the code
// that builds it, under the share's paths, and every test process that
// stands on it executes the entry Take.
const (
	heldEntry = "libs/p/entry.go#Take"
	heldWhy   = "the fixture the package's holder makes"
)

// heldShare is the share of the held fixture, held says it is the kit's.
func heldShare(held bool) testimpact.Share {
	return testimpact.Share{Paths: []string{"libs/p/"}, Package: "libs/p", Entry: heldEntry, Why: heldWhy, Held: held}
}

// The blocks of Route each holder executed (routeBlocks): e2e/ok's took
// the success path of the mint case, e2e/no's the refusal alone.
const (
	heldSuccess = "101100101111"
	heldRefusal = "110000000000"
)

// heldMap is a map of the tests of e2e/ok (TestOk1, TestOk2), e2e/no
// (TestNo) and e2e/bare (TestBare), each of which executed the entry and
// nothing of Route, and of tools/x, whose TestTool executed another
// function of the share's package and whose TestRefused executed Route's
// refusal itself; with the records of the holders of e2e/ok and e2e/no
// (e2e/bare's holder wrote none).
func heldMap(t *testing.T) *testimpact.Map {
	t.Helper()
	recs, layouts := recordRoute(t, routeFile, map[string]string{"TestRefused": heldRefusal, "holder ok": heldSuccess, "holder no": heldRefusal})
	var tests []testimpact.Recorded
	for _, rec := range recs {
		switch rec.Name {
		case "holder ok", "holder no":
			rec.Holder, rec.Package, rec.Name = true, "e2e/"+strings.TrimPrefix(rec.Name, "holder "), ""
			// Every process of the package takes the fixture through the
			// entry, the holder's too.
			rec.Funcs, rec.Seen = append(rec.Funcs, heldEntry), append(rec.Seen, "")
		default:
			rec.Package = "tools/x"
		}
		tests = append(tests, rec)
	}
	entry := func(pkg, name string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: pkg, Name: name, Passed: true}, Funcs: []string{heldEntry}}
	}
	tests = append(tests, entry("e2e/ok", "TestOk1"), entry("e2e/ok", "TestOk2"), entry("e2e/no", "TestNo"), entry("e2e/bare", "TestBare"),
		testimpact.Recorded{Test: testimpact.Test{Package: "tools/x", Name: "TestTool", Passed: true}, Funcs: []string{"libs/p/sel.go#newSelection"}})
	return testimpact.BuildBlocks("c0", "e2e", nil, tests, routePackages, layouts)
}

// heldTests are the tests of heldMap, by package.
var heldTests = map[string][]string{
	"e2e/ok": {"TestOk1", "TestOk2"}, "e2e/no": {"TestNo"}, "e2e/bare": {"TestBare"}, "tools/x": {"TestRefused", "TestTool"},
}

// heldPlan selects for a change of routeFile into updated under the share,
// judged from its base where blocks is set, and returns each pick's name
// with its reason, and the plan's notes.
func heldPlan(t *testing.T, m *testimpact.Map, share testimpact.Share, updated string, blocks bool) (map[string]string, []string) {
	t.Helper()
	cfg := fixtureConfig(t)
	cfg.Shared = []testimpact.Share{share}
	plan := selectPlan(t, testimpact.Input{Config: cfg, Map: m, Blocks: blocks, Tests: heldTests,
		Source:  source{old: map[string]string{routePath: routeFile}, updated: map[string]string{routePath: updated}},
		Changes: []testimpact.Change{{Path: routePath, Status: 'M'}},
	})
	picks := map[string]string{}
	for _, pick := range plan.Picks {
		picks[pick.Name] = pick.Reason
	}
	return picks, plan.Notes
}

func pickedNames(picks map[string]string) []string {
	return slices.Sorted(func(yield func(string) bool) {
		for name := range picks {
			if !yield(name) {
				return
			}
		}
	})
}

const heldReason = "executed the package libs/p, and libs/p/p.go changed: " + heldWhy

// A change to what the kit's holder builds reaches a test that stands on
// the fixture only where the holder of the test's own package executed what
// changed, block by block: a branch its holder never took reaches no test
// of its package, one it took reaches every test of it that executed the
// entry. A package whose holder the map holds no record of is reached as
// before, and so is every package for a change beyond the bodies of
// functions, a share that is not the held fixture, a map without the
// holders' records (one recorded before they were kept), and a record of
// another version.
func TestAChangeToTheHeldFixtureReachesOnlyThePackagesWhoseHolderExecutedIt(t *testing.T) {
	t.Parallel()
	refusal := strings.Replace(routeFile, `return "refused"`, `return "refused at once"`, 1)
	mint := strings.Replace(routeFile, `out = "mint"`, `out = "minted"`, 1)
	imported := strings.Replace(routeFile, "package p\n", "package p\n\nimport _ \"embed\"\n", 1)
	everyStander := []string{"TestBare", "TestNo", "TestOk1", "TestOk2"}
	cases := []struct {
		name    string
		share   testimpact.Share
		updated string
		blocks  bool
		edit    func(m *testimpact.Map)
		want    []string
		reason  map[string]string
	}{
		{
			name: "a branch the success path's holder never took", share: heldShare(true), updated: refusal, blocks: true,
			want: []string{"TestBare", "TestNo", "TestRefused"},
			reason: map[string]string{
				"TestNo":   heldReason + "; its package's holder executed libs/p/p.go Route, which changed in a block the holder executed",
				"TestBare": heldReason,
			},
		},
		{
			name: "the branch the success path's holder took", share: heldShare(true), updated: mint, blocks: true,
			want:   []string{"TestBare", "TestOk1", "TestOk2"},
			reason: map[string]string{"TestOk1": heldReason + "; its package's holder executed libs/p/p.go Route, which changed in a block the holder executed"},
		},
		{
			name: "judged by the function, not from a base", share: heldShare(true), updated: refusal, blocks: false,
			want:   append(slices.Clone(everyStander), "TestRefused"),
			reason: map[string]string{"TestOk1": heldReason + "; its package's holder executed libs/p/p.go Route, which changed"},
		},
		{
			name: "an import new to the file, which brings its initialisation", share: heldShare(true), updated: imported, blocks: true,
			want: everyStander, reason: map[string]string{"TestOk1": heldReason},
		},
		{
			// The holder's binary ran the imported package's
			// initialisation before.
			name: "an import of a package every binary links already, beside the branch", share: heldShare(true), blocks: true,
			updated: strings.Replace(refusal, "package p\n", "package p\n\nimport _ \"embed\"\n", 1),
			edit: func(m *testimpact.Map) {
				links := map[string][]string{}
				for pkg := range heldTests {
					links[pkg] = []string{testimpact.FixturePrefix + "libs/p", "embed"}
				}
				m.SetLinked(links)
			},
			want: []string{"TestBare", "TestNo", "TestRefused"},
		},
		{
			name: "a share that is not the held fixture", share: heldShare(false), updated: refusal, blocks: true,
			want: append(slices.Clone(everyStander), "TestRefused"), reason: map[string]string{"TestOk1": heldReason},
		},
		{
			name: "a map recorded before holders were kept", share: heldShare(true), updated: refusal, blocks: true,
			edit: func(m *testimpact.Map) { m.Holders = nil },
			want: append(slices.Clone(everyStander), "TestRefused"), reason: map[string]string{"TestOk1": heldReason},
		},
		{
			name: "a holder's record of another version", share: heldShare(true), updated: refusal, blocks: true,
			edit: func(m *testimpact.Map) {
				for i := range m.Holders {
					m.Holders[i].Version = testimpact.HolderVersion + 1
				}
			},
			want: append(slices.Clone(everyStander), "TestRefused"), reason: map[string]string{"TestOk1": heldReason},
		},
		{
			name: "a holder's record that does not say which blocks", share: heldShare(true), updated: refusal, blocks: true,
			edit: func(m *testimpact.Map) {
				for i := range m.Holders {
					m.Holders[i].Seen = nil
				}
			},
			want:   append(slices.Clone(everyStander), "TestRefused"),
			reason: map[string]string{"TestOk1": heldReason + "; its package's holder executed libs/p/p.go Route, which changed, and the map does not say which of its blocks the holder executed"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m := heldMap(t)
			if len(m.Holders) != 2 {
				t.Fatalf("the map holds %d holders, want e2e/no's and e2e/ok's", len(m.Holders))
			}
			if c.edit != nil {
				c.edit(m)
			}
			picks, _ := heldPlan(t, m, c.share, c.updated, c.blocks)
			if got := pickedNames(picks); !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
			for name, want := range c.reason {
				if picks[name] != want {
					t.Errorf("%s was picked for %q, want %q", name, picks[name], want)
				}
			}
		})
	}
	// The plan says which packages' tests the holders left out.
	_, notes := heldPlan(t, heldMap(t), heldShare(true), refusal, true)
	if want := "libs/p/p.go changed (" + heldWhy + "): the holders of 1 packages (e2e/ok) executed nothing it changed: 2 tests of theirs that stand on what their holder holds are not picked for it"; !slices.Contains(notes, want) {
		t.Errorf("the notes are %q, want %q among them", notes, want)
	}
}

// A test that never executed the share's entry does not stand on the
// fixture, though it executed other functions of the share's package: a
// change to the fixture's code reaches it only by the rules of any change,
// as a function of it the test executed or a file it opened. Only a map
// that does not hold the entry at all, which therefore cannot tell who
// took the fixture, reaches every test that executed the package, and the
// reason says why.
func TestOnlyTheTestsThatExecutedTheSharesEntryStandOnIt(t *testing.T) {
	t.Parallel()
	recs, layouts := recordRoute(t, routeFile, map[string]string{"TestRefused": heldRefusal})
	tests := append(recs,
		testimpact.Recorded{Test: testimpact.Test{Package: "libs/p", Name: "TestTool", Passed: true}, Funcs: []string{"libs/p/sel.go#newSelection"}},
		testimpact.Recorded{Test: testimpact.Test{Package: "libs/p", Name: "TestReader", Passed: true, Read: []string{routePath}}, Funcs: []string{"libs/p/sel.go#newSelection"}},
		testimpact.Recorded{Test: testimpact.Test{Package: "libs/p", Name: "TestElse", Passed: true}, Funcs: []string{"libs/z/z.go#Z"}},
	)
	pick := func(known []string, updated string) map[string]string {
		m := testimpact.BuildBlocks("c0", "libs/p", known, tests, routePackages, layouts)
		cfg := fixtureConfig(t)
		cfg.Shared = []testimpact.Share{heldShare(true)}
		plan := selectPlan(t, testimpact.Input{Config: cfg, Map: m, Blocks: true,
			Tests:   map[string][]string{"libs/p": {"TestElse", "TestReader", "TestRefused", "TestTool"}},
			Source:  source{old: map[string]string{routePath: routeFile}, updated: map[string]string{routePath: updated}},
			Changes: []testimpact.Change{{Path: routePath, Status: 'M'}},
		})
		picks := map[string]string{}
		for _, p := range plan.Picks {
			picks[p.Name] = p.Reason
		}
		return picks
	}
	mint := strings.Replace(routeFile, `out = "mint"`, `out = "minted"`, 1)
	// The map holds the entry, as a binary that links the package holds
	// it: no test executed it.
	if got, want := pickedNames(pick([]string{heldEntry}, mint)), []string{"TestReader"}; !slices.Equal(got, want) {
		t.Errorf("picked %q, want %q: the test that opened the file alone", got, want)
	}
	refusal := strings.Replace(routeFile, `return "refused"`, `return "refused at once"`, 1)
	if got, want := pickedNames(pick([]string{heldEntry}, refusal)), []string{"TestReader", "TestRefused"}; !slices.Equal(got, want) {
		t.Errorf("picked %q, want %q: the test that executed the changed block too", got, want)
	}
	got := pick(nil, mint)
	if want := []string{"TestReader", "TestRefused", "TestTool"}; !slices.Equal(pickedNames(got), want) {
		t.Errorf("without the entry in the map: picked %q, want %q: every test that executed the package", pickedNames(got), want)
	}
	if want := heldReason + " (the map does not hold its entry libs/p/entry.go Take: every test that executed the package)"; got["TestTool"] != want {
		t.Errorf("TestTool was picked for %q, want %q", got["TestTool"], want)
	}
}

// What each package's holder executed survives the map's writing; Read
// refuses a holder's record that names a function the map does not hold.
// The shards of one recording join their records of a package's holder,
// what any of them executed, as they join a test's passes.
func TestAHoldersRecordIsWrittenReadAndMerged(t *testing.T) {
	t.Parallel()
	m := heldMap(t)
	var out bytes.Buffer
	if err := m.Write(&out); err != nil {
		t.Fatalf("write: %v", err)
	}
	back, err := testimpact.Read(bytes.NewReader(out.Bytes()))
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(back.Holders) != 2 || back.Holders[0].Package != "e2e/no" || back.Holders[1].Package != "e2e/ok" || len(back.Holders[1].Seen) == 0 {
		t.Fatalf("the holders read back are %+v, want e2e/no's and e2e/ok's with their blocks", back.Holders)
	}
	if picks, _ := heldPlan(t, back, heldShare(true), strings.Replace(routeFile, `out = "mint"`, `out = "minted"`, 1), true); !slices.Equal(pickedNames(picks), []string{"TestBare", "TestOk1", "TestOk2"}) {
		t.Errorf("the map read back picked %q", pickedNames(picks))
	}
	bad := *back
	bad.Holders = []testimpact.Holder{{Version: testimpact.HolderVersion, Package: "e2e/ok", Executed: []int{len(back.Funcs)}}}
	out.Reset()
	if err := bad.Write(&out); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := testimpact.Read(bytes.NewReader(out.Bytes())); err == nil || !strings.Contains(err.Error(), "holder of e2e/ok names function") {
		t.Errorf("a holder naming a function the map does not hold: %v, want refused", err)
	}

	// Two shards, each with a part of e2e/ok and a run of its holder, one
	// on the success path and one refused.
	recs, layouts := recordRoute(t, routeFile, map[string]string{"one": heldSuccess, "two": heldRefusal})
	shard := func(rec testimpact.Recorded, test string) *testimpact.Map {
		rec.Holder, rec.Package, rec.Name = true, "e2e/ok", ""
		return testimpact.BuildBlocks("c0", "e2e", nil, []testimpact.Recorded{rec,
			{Test: testimpact.Test{Package: "e2e/ok", Name: test, Passed: true}, Funcs: []string{heldEntry}}}, routePackages, layouts)
	}
	merged, err := testimpact.Merge([]*testimpact.Map{shard(recs[0], "TestOk1"), shard(recs[1], "TestOk2")})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if len(merged.Holders) != 1 || len(merged.Tests) != 2 {
		t.Fatalf("merged %d holders and %d tests, want one holder and two tests", len(merged.Holders), len(merged.Tests))
	}
	for _, updated := range []string{strings.Replace(routeFile, `out = "mint"`, `out = "minted"`, 1), strings.Replace(routeFile, `return "refused"`, `return "no"`, 1)} {
		picks, _ := heldPlan(t, merged, heldShare(true), updated, true)
		if _, one := picks["TestOk1"]; !one || picks["TestOk2"] != picks["TestOk1"] || !strings.Contains(picks["TestOk1"], "in a block the holder executed") {
			t.Errorf("the merged map picked %q, want both tests of e2e/ok by their holder: it executed either path in one of the shards", picks)
		}
	}
}

// A landing's map carries what each package's holder executed as it
// carries a test: a package whose holder the recording recorded keeps what
// its holder executed in either recording; a package none of whose tests
// it recorded keeps the record of the map before; a package whose tests it
// recorded without its holder's record keeps none, and a recording of every
// test keeps its own alone.
func TestALandingsMapCarriesTheHoldersRecords(t *testing.T) {
	t.Parallel()
	before := heldMap(t)
	recs, layouts := recordRoute(t, routeFile, map[string]string{"holder ok": heldRefusal})
	holder := recs[0]
	holder.Holder, holder.Package, holder.Name = true, "e2e/ok", ""
	head := map[string][]string{"e2e/ok": {"TestOk1", "TestOk2"}, "e2e/no": {"TestNo"}, "e2e/bare": {"TestBare"}}
	byPackage := func(m *testimpact.Map) map[string]string {
		out := map[string]string{}
		for _, h := range m.Holders {
			out[h.Package] = ""
		}
		return out
	}
	for _, c := range []struct {
		name  string
		fresh []testimpact.Recorded
		all   bool
		want  []string
		// mint and refusal are the tests of e2e/ok a change of each path
		// picks from the landing's map.
		mint, refusal bool
	}{
		{"e2e/ok's holder recorded again on the other path", []testimpact.Recorded{holder, {Test: testimpact.Test{Package: "e2e/ok", Name: "TestOk1", Passed: true}, Funcs: []string{heldEntry}}}, false, []string{"e2e/no", "e2e/ok"}, true, true},
		{"e2e/ok's tests recorded without a holder's record", []testimpact.Recorded{{Test: testimpact.Test{Package: "e2e/ok", Name: "TestOk1", Passed: true}, Funcs: []string{heldEntry}}}, false, []string{"e2e/no"}, true, true},
		{"another package recorded", []testimpact.Recorded{{Test: testimpact.Test{Package: "e2e/bare", Name: "TestBare", Passed: true}, Funcs: []string{heldEntry}}}, false, []string{"e2e/no", "e2e/ok"}, true, false},
		{"every test recorded", []testimpact.Recorded{holder, {Test: testimpact.Test{Package: "e2e/ok", Name: "TestOk1", Passed: true}, Funcs: []string{heldEntry}}}, true, []string{"e2e/ok"}, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			fresh := testimpact.BuildBlocks("c1", "e2e", nil, c.fresh, routePackages, layouts)
			m, err := testimpact.Carry(fixtureConfig(t), before, fresh, c.all, head, func(string) bool { return false }, nil)
			if err != nil {
				t.Fatalf("carry: %v", err)
			}
			if got := pickedNames(byPackage(m)); !slices.Equal(got, c.want) {
				t.Errorf("the landing's map holds the holders of %q, want %q", got, c.want)
			}
			for path, want := range map[string]bool{`out = "mint"`: c.mint, `return "refused"`: c.refusal} {
				picks, _ := heldPlan(t, m, heldShare(true), strings.Replace(routeFile, path, path+" + \"\"", 1), true)
				if _, got := picks["TestOk1"]; got != want {
					t.Errorf("a change of %s picked %q; want TestOk1 among them %v", path, pickedNames(picks), want)
				}
			}
		})
	}
}
