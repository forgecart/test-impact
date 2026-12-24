// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"bytes"
	"cmp"
	"maps"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// ratesFile is the file that the cases of this file are about: TestReads opens
// it, and TestBeside ran while it did.
const ratesFile = "libs/shop/rates.json"

// besideShard is the shard of one pass of a recording ("" the plain one), of tests of
// the package libs/shop where they name no other.
func besideShard(commit, pass string, tests ...testimpact.Test) *testimpact.Map {
	var recorded []testimpact.Recorded
	for _, test := range tests {
		test.Package = cmp.Or(test.Package, "libs/shop")
		recorded = append(recorded, testimpact.Recorded{Test: test})
	}
	m := testimpact.Build(commit, "libs", nil, recorded, nil)
	m.Variant = pass
	return m
}

// A file that a test was only seen to open beside others is another test's where a
// later recording ran the test whole while nobody opened it, and saw another test
// of its package open it. Whatever a recording does not show leaves the test as the
// map before has it, and nothing leaves what the test may have opened.
func TestARecordingShowsWhichFilesATestWasOnlyHanded(t *testing.T) {
	t.Parallel()
	one := testimpact.Test{Name: "TestBeside", Passed: true, Beside: 1}
	saw := func(test testimpact.Test, files ...string) testimpact.Test {
		test.Read, test.ReadBeside = files, files
		return test
	}
	with := func(test testimpact.Test, change func(*testimpact.Test)) testimpact.Test {
		change(&test)
		return test
	}
	reads := testimpact.Test{Name: "TestReads", Passed: true, Read: []string{ratesFile, "libs/shop/data/"}}
	plain := func(tests ...testimpact.Test) *testimpact.Map { return besideShard("", "", tests...) }
	proxy := func(tests ...testimpact.Test) *testimpact.Map { return besideShard("", "proxy", tests...) }
	type recording []*testimpact.Map
	first := recording{plain(saw(one, ratesFile, "libs/shop/data/"), reads)}
	both := recording{plain(saw(one, ratesFile), reads), proxy(one, reads)}
	for _, c := range []struct {
		name string
		// recordings follow each other; head are the tests that the last one's tree
		// has beside the two, and proxied is set where the config declares the pass proxy.
		recordings []recording
		proxied    bool
		// handed is set where the test was only handed the file, and own where it opened it
		// itself.
		handed, own bool
	}{
		{name: "the first recording", recordings: []recording{first}},
		{name: "another test opened it, and nobody while the test ran", recordings: []recording{first, {plain(one, reads)}}, handed: true},
		{name: "another test opened it beside others, and failed", recordings: []recording{first, {plain(one, with(saw(reads, ratesFile), func(r *testimpact.Test) { r.Passed = false }))}}, handed: true},
		{name: "nobody opened it", recordings: []recording{first, {plain(one, testimpact.Test{Name: "TestReads", Passed: true})}}},
		{name: "a test of another package alone opened it", recordings: []recording{first, {plain(one, testimpact.Test{Name: "TestReads", Passed: true}, testimpact.Test{Package: "libs/stock", Name: "TestStock", Passed: true, Read: []string{ratesFile}})}}},
		{name: "it was opened again while the test ran", recordings: []recording{first, {plain(saw(one, ratesFile), reads)}}},
		{name: "it was opened again after a recording showed it to be another's", recordings: []recording{first, {plain(one, reads)}, {plain(saw(one, ratesFile), reads)}}},
		{name: "a later recording does not show it", recordings: []recording{first, {plain(one, reads)}, {plain(with(one, func(b *testimpact.Test) { b.Passed = false }))}}, handed: true},
		{name: "the test opened it alone since", recordings: []recording{first, {plain(one, reads)}, {plain(testimpact.Test{Name: "TestBeside", Passed: true, Read: []string{ratesFile}})}}, own: true},
		{name: "the test opened it alone before", recordings: []recording{{plain(testimpact.Test{Name: "TestBeside", Passed: true, Read: []string{ratesFile}}, reads)}, {plain(one, reads)}}, own: true},
		{name: "the test failed", recordings: []recording{first, {plain(with(one, func(b *testimpact.Test) { b.Passed = false }), reads)}}},
		{name: "the test skipped itself", recordings: []recording{first, {plain(with(one, func(b *testimpact.Test) { b.Skipped = true }), reads)}}},
		{name: "notices of the test were lost", recordings: []recording{first, {plain(with(one, func(b *testimpact.Test) { b.ReadsLost = true }), reads)}}},
		{name: "the test ran a second time, alone", recordings: []recording{first, {plain(with(one, func(b *testimpact.Test) { b.Partial, b.Beside = true, 0 }), reads)}}},
		{name: "the test was not recorded", recordings: []recording{first, {plain(reads)}}},
		{name: "every pass was recorded", recordings: []recording{both, {plain(one, reads), proxy(one)}}, proxied: true, handed: true},
		{name: "the test's own record of a pass is missing", recordings: []recording{both, {plain(one, reads), proxy(reads)}}, proxied: true},
		{name: "the test's own record of a pass is missing in each recording since", recordings: []recording{both, {plain(one, reads), proxy(reads)}, {plain(one, reads), proxy(reads)}}, proxied: true},
		{name: "the test's own record of the plain pass is missing", recordings: []recording{both, {plain(reads), proxy(one, reads)}}, proxied: true},
		{name: "it opens the file in the pass that is missing", recordings: []recording{{plain(one, reads), proxy(saw(one, ratesFile))}, {plain(one, reads)}}, proxied: true},
		{name: "the test skipped itself in one pass", recordings: []recording{both, {plain(one, reads), proxy(with(one, func(b *testimpact.Test) { b.Skipped = true }))}}, proxied: true},
		{name: "the test ran a second time, alone, in one pass", recordings: []recording{both, {plain(one, reads), proxy(with(one, func(b *testimpact.Test) { b.Partial, b.Beside = true, 0 }))}}, proxied: true},
		{name: "it opened the file in one pass", recordings: []recording{both, {plain(one, reads), proxy(saw(one, ratesFile))}}, proxied: true},
		{name: "the config no longer declares the pass", recordings: []recording{both, {plain(one, reads)}}, handed: true},
		{name: "the test was never recorded in the other pass", recordings: []recording{{plain(saw(one, ratesFile), reads), proxy(reads)}, {plain(one, reads), proxy(reads)}}, proxied: true, handed: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cfg := fixtureConfig(t)
			if c.proxied {
				cfg.Variants = []testimpact.Variant{{Name: "proxy", Tags: []string{"viaproxy"}}}
			}
			var m *testimpact.Map
			for _, shards := range c.recordings {
				fresh, err := testimpact.Merge(shards)
				if err != nil {
					t.Fatalf("Merge: %v", err)
				}
				if m == nil {
					m = fresh
					continue
				}
				if m, err = testimpact.Carry(cfg, m, fresh, false, map[string][]string{"libs/shop": {"TestBeside", "TestReads"}, "libs/stock": {"TestStock"}}, func(string) bool { return false }, nil); err != nil {
					t.Fatalf("Carry: %v", err)
				}
			}
			test := testNamed(t, m, "TestBeside")
			if !slices.Contains(test.Read, ratesFile) {
				t.Errorf("TestBeside may have opened %q, want %s among them", test.Read, ratesFile)
			}
			if own := !slices.Contains(test.ReadBeside, ratesFile); own != c.own {
				t.Errorf("TestBeside opened the file itself: %v, want %v", own, c.own)
			}
			want := []string(nil)
			if c.handed {
				want = []string{ratesFile}
			}
			if !slices.Equal(test.Handed, want) {
				t.Errorf("TestBeside was handed %q, want %q", test.Handed, want)
			}
			if reads := testNamed(t, m, "TestReads"); len(reads.Handed) > 0 {
				t.Errorf("TestReads, which opens the file, was handed %q", reads.Handed)
			}
		})
	}
}

// A map from before the passes of each test were kept says of none in which it
// ran: a test counts as recorded in all of them, until a recording says better.
func TestAMapThatSaysNoPassesWaitsForARecordingThatDoes(t *testing.T) {
	t.Parallel()
	cfg := fixtureConfig(t)
	cfg.Variants = []testimpact.Variant{{Name: "proxy", Tags: []string{"viaproxy"}}}
	reads := testimpact.Test{Name: "TestReads", Passed: true, Read: []string{ratesFile}}
	m := besideShard("c0", "", testimpact.Test{Name: "TestBeside", Passed: true, Beside: 1, Read: []string{ratesFile}, ReadBeside: []string{ratesFile}}, reads)
	m.Variants = []string{"proxy"}
	for _, want := range [][]string{nil, {ratesFile}} {
		fresh, err := testimpact.Merge([]*testimpact.Map{besideShard("c1", "", testimpact.Test{Name: "TestBeside", Passed: true}, reads), besideShard("c1", "proxy", reads)})
		if err != nil {
			t.Fatalf("Merge: %v", err)
		}
		if m, err = testimpact.Carry(cfg, m, fresh, true, map[string][]string{"libs/shop": {"TestBeside", "TestReads"}}, func(string) bool { return false }, nil); err != nil {
			t.Fatalf("Carry: %v", err)
		}
		if test := testNamed(t, m, "TestBeside"); !slices.Equal(test.Handed, want) || !slices.Equal(test.Passes, []string{""}) {
			t.Errorf("TestBeside was handed %q in the passes %q, want %q in the plain one", test.Handed, test.Passes, want)
		}
	}
	// Written and read again the map says the same.
	var buf bytes.Buffer
	if err := m.Write(&buf); err != nil {
		t.Fatalf("Write: %v", err)
	}
	read, err := testimpact.ReadBytes(buf.Bytes())
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if !reflect.DeepEqual(read.Tests, m.Tests) {
		t.Errorf("the tests read back = %+v, want %+v", read.Tests, m.Tests)
	}
}

// A map holds the files that a test was only handed in the order in which they are looked
// up, and none that the test opened itself.
func TestTheHandedFilesOfAMapAreSortedAndNoneIsTheTestsOwn(t *testing.T) {
	t.Parallel()
	m := testimpact.Build("c0", "libs", nil, []testimpact.Recorded{{Test: testimpact.Test{
		Package: "libs/shop", Name: "TestBeside", Passed: true, Read: []string{"c", "b", "a"}, ReadBeside: []string{"b", "a"}, Handed: []string{"c", "b", "a", "b", "gone"},
	}}}, nil)
	if got, want := testNamed(t, m, "TestBeside").Handed, []string{"a", "b"}; !slices.Equal(got, want) {
		t.Errorf("TestBeside was handed %q, want %q", got, want)
	}
}

// handedCase is the code of TestBeside, which was handed a file, and a change of that.
type handedCase struct {
	name string
	// f is the body of libs/q/q.go F, which TestBeside calls, with what the file imports, and
	// files are files of the tree beside those of the fixture, or in the place of one.
	imports, f string
	files      map[string]string
	// file is the file that changes, where it is not ratesFile.
	file string
	// executed are functions that TestBeside executed beside F, edit changes what else the
	// map says of it, and in what the selection is asked.
	executed []string
	edit     func(beside *testimpact.Test)
	in       func(in *testimpact.Input, trees linkedSource)
	// runs is set where the change runs TestBeside.
	runs bool
}

// linkedSource are three trees held in memory with symbolic links (testimpact.LinkSource).
type linkedSource struct {
	baseSource
	links
}

// links is where each symbolic link of a tree leads to, nil where they were not listed.
type links map[string]string

func (l links) Links() (map[string]string, bool) { return l, l != nil }

// selects returns the tests that the change of a case picks.
func (c handedCase) selects(t *testing.T) []string {
	t.Helper()
	file := cmp.Or(c.file, ratesFile)
	imports := ""
	if c.imports != "" {
		imports = "import (\n" + c.imports + ")\n\n"
	}
	tree := map[string]string{
		file:                 "19\n",
		"libs/shop/list.txt": "The rates are in " + path.Base(file) + ".\n",
		// TestReads opens the file by its name.
		"libs/p/p.go":             "package p\n\nimport \"os\"\n\nfunc Rates() int { b, _ := os.ReadFile(\"" + path.Base(file) + "\"); return len(b) }\n",
		"libs/q/q.go":             "package q\n\n" + imports + "func F() int { " + c.f + " }\n",
		"libs/shop/shop.go":       "package shop\n",
		"libs/shop/reads_test.go": "package shop\n\nimport \"example.com/repo/libs/p\"\n\nfunc TestReads(t *testing.T) { p.Rates() }\n",
		"libs/shop/shop_test.go":  "package shop\n\nimport \"example.com/repo/libs/q\"\n\nfunc TestBeside(t *testing.T) { q.F() }\n",
	}
	maps.Copy(tree, c.files)
	handed := []string{"libs/shop/list.txt", file}
	beside := testimpact.Test{Package: "libs/shop", Name: "TestBeside", Passed: true, Read: slices.Clone(handed), ReadBeside: slices.Clone(handed), Handed: slices.Clone(handed)}
	if c.edit != nil {
		c.edit(&beside)
	}
	reads := testimpact.Test{Package: "libs/shop", Name: "TestReads", Passed: true, Read: []string{file}, ReadBeside: []string{file}}
	known := []string{"libs/q/more.go#fill", "libs/q/rates.go#Rates.String"}
	m := testimpact.Build("c0", "libs", slices.DeleteFunc(known, func(f string) bool { file, _, _ := strings.Cut(f, "#"); return c.files[file] == "" }), []testimpact.Recorded{
		{Test: beside, Funcs: append([]string{"libs/q/q.go#F"}, c.executed...)}, {Test: reads, Funcs: []string{"libs/p/p.go#Rates"}},
	}, map[string]testimpact.Package{"libs/shop": {Imports: []string{"libs/p", "libs/q"}}, "libs/p": {}, "libs/q": {}})
	trees := linkedSource{baseSource{source{old: maps.Clone(tree), updated: tree}, maps.Clone(tree)}, links{}}
	tree[file] = "20\n"
	in := testimpact.Input{
		Config: fixtureConfig(t), Map: m, Source: trees, Tests: map[string][]string{"libs/shop": {"TestBeside", "TestReads"}},
		Changes: []testimpact.Change{{Path: file, Status: 'M'}},
	}
	if c.in != nil {
		c.in(&in, trees)
	}
	plan := selectPlan(t, in)
	if plan.Mode == testimpact.ModeFull {
		t.Fatalf("the plan runs every test: %q", plan.Full)
	}
	var picks []string
	for _, pick := range plan.Picks {
		picks = append(picks, pick.Name)
	}
	noted := slices.ContainsFunc(plan.Notes, func(note string) bool { return strings.HasPrefix(note, file+" changed: 1 of the ") })
	if noted == slices.Contains(picks, "TestBeside") {
		t.Errorf("the plan picks %q and says %q, want it to say whom it leaves out", picks, plan.Notes)
	}
	return picks
}

// A change to what a file holds runs a test that was only handed the file where the
// test's code may open it, by whichever branch, and where the records do not bear the
// code out. Any other change of the file runs it as one that opened the file.
func TestAChangedFileRunsATestThatWasHandedItWhereItsCodeMayOpenIt(t *testing.T) {
	t.Parallel()
	const (
		byOS = "\t\"os\"\n"
		shop = "libs/shop/"
		// shows has a library call a method of the type Rates in some runs alone.
		shows = "if len(os.Args) > 9 { fmt.Println(Rates{}) }; return 1"
		byFmt = "\t\"fmt\"\n" + byOS
		// lists is a test file that opens what lies in a folder beside the file.
		lists = "package shop\n\nimport \"os\"\n\nfunc TestBeside(t *testing.T) { e, _ := os.ReadDir(\"testdata\"); os.ReadFile(\"testdata/\" + e[0].Name()) }\n"
		// hidden opens a file whose name no text shows.
		hidden = "b, _ := os.ReadFile(os.Getenv(\"FILE\")); return len(b)"
	)
	// fill opens the file, and so does the method String of Rates.
	fill := map[string]string{"libs/q/more.go": "package q\n\nimport \"os\"\n\nfunc fill() int { b, _ := os.ReadFile(\"rates.json\"); return len(b) }\n"}
	rates := map[string]string{"libs/q/rates.go": "package q\n\nimport \"os\"\n\ntype Rates struct{}\n\nfunc (Rates) String() string { b, _ := os.ReadFile(\"rates.json\"); return string(b) }\n"}
	with := func(files map[string]string, file, text string) map[string]string {
		files = maps.Clone(files)
		files[file] = text
		return files
	}
	landed := func(in *testimpact.Input, trees linkedSource, file, was string) {
		trees.old[file] = was
		in.Since = append(in.Since, testimpact.Change{Path: file, Status: 'M'})
	}
	// also has the map hold another test, that may have opened the file.
	also := func(dir, name string) func(*testimpact.Input, linkedSource) {
		return func(in *testimpact.Input, _ linkedSource) {
			test := testimpact.Test{Package: dir, Name: name, Passed: true, Read: []string{ratesFile}, ReadBeside: []string{ratesFile}}
			in.Map.Tests = append([]testimpact.Test{test}, in.Map.Tests...)
			in.Tests[dir] = []string{name}
		}
	}
	for _, c := range []handedCase{
		{name: "it opens nothing", f: "return 2"},
		{name: "it opens another file", imports: byOS, f: "b, _ := os.ReadFile(\"other.json\"); return len(b)"},
		{name: "it opens a file whose name no text shows", imports: byOS, f: hidden},
		{name: "it opens the file by its name, in some runs alone", imports: byOS, f: "if len(os.Args) > 9 { return 1 }; b, _ := os.ReadFile(\"rates.json\"); return len(b)", runs: true},
		{name: "it makes the name of two texts", imports: "\t\"fmt\"\n" + byOS, f: "b, _ := os.ReadFile(fmt.Sprintf(\"%s.json\", \"rates\")); return len(b)", runs: true},
		{name: "it opens what a folder lists", imports: byOS, f: "e, _ := os.ReadDir(\".\"); b, _ := os.ReadFile(e[0].Name()); return len(b)", runs: true},
		{name: "it asks how large the files of a folder are", imports: byOS, f: "e, _ := os.ReadDir(\".\"); i, _ := e[0].Info(); return int(i.Size())", runs: true},
		{name: "it asks who may run the files of a folder", imports: byOS, f: "e, _ := os.ReadDir(\".\"); i, _ := e[0].Info(); return int(i.Mode())", runs: true},
		{name: "it reads the names of a folder alone", imports: byOS, f: "e, _ := os.ReadDir(\".\"); return len(e)"},
		{name: "it takes a folder for a file system", imports: byOS, f: "_ = os.DirFS(\".\"); return 2", runs: true},
		{name: "it starts its own binary, whose other test opens the file", imports: byOS + "\t\"os/exec\"\n", f: "return len(exec.Command(os.Args[0], \"-test.run=^TestReads$\").Args)", runs: true},
		{name: "it starts a program", imports: "\t\"os/exec\"\n", f: "return len(exec.Command(\"git\", \"status\").Args)", runs: true},
		{name: "it asks a library for files", imports: "\t\"golang.org/x/tools/go/packages\"\n", f: "l, _ := packages.Load(nil); return len(l)", runs: true},
		{name: "it hands on a function of a library that reads files", imports: "\t\"golang.org/x/tools/go/packages\"\n", f: "load := packages.Load; l, _ := load(nil); return len(l)", runs: true},
		{name: "it calls a generic function of a library that reads files", imports: "\t\"golang.org/x/tools/go/packages\"\n", f: "return packages.LoadAll[int](nil)", runs: true},
		{name: "it names a type of a library", imports: "\t\"golang.org/x/tools/go/packages\"\n", f: "var mode packages.LoadMode; return int(mode)"},
		{name: "it calls a function of a library that is global", imports: "\t\"golang.org/x/tools/go/packages\"\n", f: "return packages.SetGlobal(2)"},
		{name: "it names a file whose text holds the name, and never opened it", imports: byOS, f: "b, _ := os.ReadFile(\"names.txt\"); return len(b)", files: map[string]string{shop + "names.txt": "rates.json\n"}},
		{name: "it names a file whose text holds the name, and may have opened it", imports: byOS, f: "b, _ := os.ReadFile(\"list.txt\"); return len(b)", runs: true},
		{name: "it opened a file whose text holds the name", imports: byOS, f: hidden, edit: func(beside *testimpact.Test) { beside.Handed = []string{ratesFile} }, runs: true},
		{name: "it opened such a file, and none by a name", f: "return 2", edit: func(beside *testimpact.Test) { beside.Handed = []string{ratesFile} }},
		{name: "it embeds a file whose text holds the name", imports: byOS, f: "b, _ := os.ReadFile(names); return len(b)", files: map[string]string{
			"libs/q/names.go": "package q\n\nimport _ \"embed\"\n\n//go:embed names.txt\nvar names string\n", "libs/q/names.txt": "rates.json\n",
		}, runs: true},
		{name: "it reads what another test left in a cache", imports: byOS, f: "d, _ := os.UserCacheDir(); b, _ := os.ReadFile(d + \"/shop\"); return len(b)", runs: true},
		{name: "it reads what another test left in a folder of the machine", imports: byOS, f: "b, _ := os.ReadFile(\"/tmp/shop\"); return len(b)", runs: true},
		{name: "code that it does not come to names such a folder", imports: byOS, f: hidden, files: map[string]string{"libs/q/more.go": "package q\n\nimport \"os\"\n\nfunc More() string { return os.TempDir() }\n"}},
		{name: "a function opens it that it calls where a cache of the tree is empty", imports: byOS, f: "b, err := os.ReadFile(\"testdata/cache\"); if err != nil { return fill() }; return len(b)", files: fill, runs: true},
		{name: "a function opens it that it hands on", imports: "\t\"sync\"\n", f: "return sync.OnceValue(fill)()", files: fill, runs: true},
		{name: "a function opens it that a table holds", imports: byOS, f: "return table[len(os.Args)]()", files: with(fill, "libs/q/table.go", "package q\n\nvar table = map[int]func() int{9: fill}\n"), runs: true},
		{name: "a function opens it that it does not name", imports: byOS, f: "return len(os.Args)", files: fill},
		{name: "a function opens it that it does not name, and it executed that", imports: byOS, f: "return len(os.Args)", files: fill, executed: []string{"libs/q/more.go#fill"}, runs: true},
		{name: "a method opens it that it calls in some runs alone", imports: byOS, f: "if len(os.Args) > 9 { return len(Rates{}.String()) }; return 1", files: rates, runs: true},
		{name: "a method opens it that it calls by an interface", imports: byOS, f: "return ask(Rates{})", files: with(rates, "libs/q/ask.go", "package q\n\nfunc ask(from interface{ String() string }) int { return len(from.String()) }\n"), runs: true},
		{name: "a method opens it that it calls by an interface further on", imports: byOS, f: "return ask(Rates{})", files: with(rates, "libs/q/ask.go", "package q\n\ntype asked interface{ String() string }\n\nfunc ask(from asked) int { return then(from) }\n\nfunc then(from asked) int { return len(from.String()) }\n"), runs: true},
		{name: "a method opens it that a library may call, and the test did not execute it", imports: byFmt, f: shows, files: rates},
		{name: "a method opens it that a library may call, and the test executed it", imports: byFmt, f: shows, files: rates, executed: []string{"libs/q/rates.go#Rates.String"}, runs: true},
		{name: "a method opens it that a library may call, and some test executes in one run and not in another", imports: byFmt, f: shows, files: rates, in: func(in *testimpact.Input, _ linkedSource) {
			in.Map.Sometimes = []int{slices.Index(in.Map.Funcs, "libs/q/rates.go#Rates.String")}
		}, runs: true},
		{name: "a method opens it that a library may call, and the test executed a function of its package that is gone", imports: byFmt, f: shows, files: rates, edit: func(beside *testimpact.Test) { beside.Lost = []string{"libs/q"} }, runs: true},
		{name: "a method opens it that a library may call, and a landing brought the call", imports: byFmt, f: shows, files: rates, in: func(in *testimpact.Input, trees linkedSource) {
			landed(in, trees, "libs/q/q.go", "package q\n\nfunc F() int { return 1 }\n")
		}, runs: true},
		{name: "a method opens it that a library may call, and a landing brought a second name of its type", imports: byOS, f: "_ = Rates{}; later(); return len(os.Args)", files: with(rates, "libs/q/later.go", "package q\n\nimport \"fmt\"\n\nfunc later() { fmt.Println(Rates{}) }\n"), in: func(in *testimpact.Input, trees linkedSource) {
			landed(in, trees, "libs/q/later.go", "package q\n\nfunc later() {}\n")
		}, runs: true},
		{name: "a method opens it that a library may call, and a landing changed the constant that decides", imports: byFmt, f: "if on { fmt.Println(Rates{}) }; return len(os.Args)", files: with(rates, "libs/q/on.go", "package q\n\nconst on = true\n"), in: func(in *testimpact.Input, trees linkedSource) {
			landed(in, trees, "libs/q/on.go", "package q\n\nconst on = false\n")
		}, runs: true},
		{name: "a method opens it that a library may call, and a landing changed other code", imports: byFmt, f: shows, files: with(rates, "libs/q/on.go", "package q\n\nconst on = true\n"), in: func(in *testimpact.Input, trees linkedSource) {
			landed(in, trees, "libs/q/on.go", "package q\n\nconst on = false\n")
		}},
		{name: "a method of another package's test file opens it", f: "var from asked = own{}; return from.fill()", files: map[string]string{
			"libs/q/own.go":    "package q\n\ntype asked interface{ fill() int }\n\ntype own struct{}\n\nfunc (own) fill() int { return 1 }\n",
			"libs/q/q_test.go": "package q\n\nimport \"os\"\n\ntype told struct{}\n\nfunc (told) fill() int { b, _ := os.ReadFile(\"rates.json\"); return len(b) }\n\nfunc TestTold(t *testing.T) { told{}.fill() }\n",
		}, in: also("libs/q", "TestTold")},
		{name: "start code of a package opens it that its binary does not link", imports: "\t\"example.com/repo/libs/reg\"\n", f: "return len(reg.Names())", files: map[string]string{
			"libs/reg/reg.go":      "package reg\n\nvar names []string\n\nfunc Add(name string) { names = append(names, name) }\n\nfunc Names() []string { return names }\n",
			"libs/far/far.go":      "package far\n\nimport (\n\t\"os\"\n\n\t\"example.com/repo/libs/reg\"\n)\n\nfunc init() { b, _ := os.ReadFile(\"rates.json\"); reg.Add(string(b)) }\n",
			"libs/far/far_test.go": "package far\n\nfunc TestFar(t *testing.T) {}\n",
		}, in: also("libs/far", "TestFar")},
		{name: "a test file opens what another folder lists", f: "return 2", files: map[string]string{shop + "shop_test.go": lists}},
		{name: "a test file opens what another folder lists, and a test of its binary runs elsewhere", f: "return 2", files: map[string]string{
			shop + "shop_test.go": lists, shop + "moves_test.go": "package shop\n\nfunc TestMoves(t *testing.T) { t.Chdir(\"..\") }\n",
		}, runs: true},
		{name: "a Go file, and the test reads those of a package", file: shop + "gen/gen.go", imports: "\t\"go/build\"\n", f: "p, _ := build.ImportDir(\".\", 0); return len(p.GoFiles)", runs: true},
		{name: "a Go file, and the test parses what a folder lists", file: shop + "gen/gen.go", imports: "\t\"go/parser\"\n\t\"go/token\"\n" + byOS, f: "e, _ := os.ReadDir(\"gen\"); parser.ParseFile(token.NewFileSet(), e[0].Name(), nil, 0); return 1", runs: true},
		{name: "no Go file, and the test reads those of a package", imports: "\t\"go/build\"\n", f: "p, _ := build.ImportDir(\".\", 0); return len(p.GoFiles)"},
		{name: "start code of its binary opens the file", f: "return 2", files: map[string]string{"libs/q/start.go": "package q\n\nimport \"os\"\n\nfunc init() { b, _ := os.ReadFile(\"rates.json\"); _ = b }\n"}, runs: true},
		{name: "no test file of the tree declares it", f: "return 2", files: map[string]string{shop + "shop_test.go": "package shop\n\nfunc TestOther(t *testing.T) {}\n"}, runs: true},
		{name: "its code does not parse", f: "return 2", files: map[string]string{"libs/q/more.go": "package q\n\nfunc {\n"}, runs: true},
		{name: "no text shows how the test that opens it does", f: "return 2", files: map[string]string{"libs/p/p.go": "package p\n\nimport \"os\"\n\nfunc Rates() int { " + hidden + " }\n"}, runs: true},
		{name: "nor does any but the file's own", f: "return 2", files: map[string]string{"libs/p/p.go": "package p\n\nimport \"os\"\n\nfunc Rates() int { " + hidden + " }\n"}, in: func(_ *testimpact.Input, trees linkedSource) {
			trees.updated[ratesFile] = "rates.json: 20\n"
		}, runs: true},
		{name: "nor how one of another package does that opened it itself", f: "return 2", files: map[string]string{"libs/far/far_test.go": "package far\n\nimport \"os\"\n\nfunc TestFar(t *testing.T) { os.ReadFile(os.Getenv(\"FILE\")) }\n"}, in: func(in *testimpact.Input, _ linkedSource) {
			in.Map.Tests = append([]testimpact.Test{{Package: "libs/far", Name: "TestFar", Passed: true, Read: []string{ratesFile}}}, in.Map.Tests...)
			in.Tests["libs/far"] = []string{"TestFar"}
		}, runs: true},
		{name: "nor how one of its own package does that opened it itself", f: "return 2", files: map[string]string{shop + "wild_test.go": "package shop\n\nimport \"os\"\n\nfunc TestWild(t *testing.T) { os.ReadFile(os.Getenv(\"FILE\")) }\n"}, in: func(in *testimpact.Input, _ linkedSource) {
			in.Map.Tests = append(in.Map.Tests, testimpact.Test{Package: "libs/shop", Name: "TestWild", Passed: true, Read: []string{ratesFile}})
			in.Tests["libs/shop"] = append(in.Tests["libs/shop"], "TestWild")
		}, runs: true},
		{name: "the files of the tree are not listed", f: "return 2", in: func(in *testimpact.Input, trees linkedSource) {
			in.Source = struct {
				testimpact.BaseSource
				links
			}{trees.baseSource, trees.links}
		}, runs: true},
		{name: "the map says nothing of whose the file is", f: "return 2", edit: func(beside *testimpact.Test) { beside.Handed = nil }, runs: true},
		{name: "the file goes", f: "return 2", in: func(in *testimpact.Input, trees linkedSource) {
			delete(trees.updated, ratesFile)
			in.Changes[0].Status = 'D'
		}, runs: true},
		{name: "the file comes back that a landing took away", f: "return 2", in: func(in *testimpact.Input, trees linkedSource) {
			delete(trees.base, ratesFile)
			in.Since = []testimpact.Change{{Path: ratesFile, Status: 'D'}}
		}, runs: true},
		{name: "a landing changed the file too", f: "return 2", in: func(in *testimpact.Input, trees linkedSource) {
			trees.base[ratesFile] = "21\n"
			in.Since = []testimpact.Change{{Path: ratesFile, Status: 'M'}}
		}},
		{name: "files landed, and nothing says what the base holds", f: "return 2", in: func(in *testimpact.Input, trees linkedSource) {
			in.Since = []testimpact.Change{{Path: shop + "notes.md", Status: 'A'}}
			in.Source = struct {
				source
				links
			}{trees.source, trees.links}
		}, runs: true},
		{name: "a link leads to the file", f: "return 2", in: func(in *testimpact.Input, trees linkedSource) { trees.links[shop+"now.json"] = ratesFile }, runs: true},
		{name: "a link leads to the file's folder", f: "return 2", in: func(in *testimpact.Input, trees linkedSource) { trees.links["libs/now"] = "libs/shop" }, runs: true},
		{name: "a link leads to the whole tree", f: "return 2", in: func(in *testimpact.Input, trees linkedSource) { trees.links["e2e/repo"] = "." }, runs: true},
		{name: "a link leads to another file", f: "return 2", in: func(in *testimpact.Input, trees linkedSource) { trees.links[shop+"now.json"] = shop + "rates.jsonl" }},
		{name: "the links are not listed", f: "return 2", in: func(in *testimpact.Input, trees linkedSource) { in.Source = linkedSource{trees.baseSource, nil} }, runs: true},
		{name: "the source knows of no links", f: "return 2", in: func(in *testimpact.Input, trees linkedSource) { in.Source = trees.baseSource }, runs: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			picks := slices.DeleteFunc(c.selects(t), func(name string) bool { return name != "TestBeside" && name != "TestReads" })
			want := []string{"TestReads"}
			if c.runs {
				want = []string{"TestBeside", "TestReads"}
			}
			if !slices.Equal(picks, want) {
				t.Errorf("the change picks %q, want %q", picks, want)
			}
		})
	}
}

// A file that landed since the map's commit makes the record of a test that was only
// handed it no older, where the test's code does not come to the file: a change whose reach
// no older record can tell, as a new input of the module's tests (inputuse.go), does not
// run the test for it.
func TestALandedFileThatATestWasHandedMakesItsRecordNoOlder(t *testing.T) {
	t.Parallel()
	const rates = "e2e/a/rates.json"
	for _, c := range []struct {
		name string
		// opens is the file that TestStale opens beside the module's project file.
		opens  string
		handed []string
		runs   bool
	}{
		{name: "its code does not come to the file", opens: "other.json", handed: []string{rates}},
		{name: "its code may open the file", opens: "rates.json", handed: []string{rates}, runs: true},
		{name: "the map says nothing of whose the file is", opens: "other.json", runs: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := staleFixture(t, nil, nil)
			old := maps.Clone(in.Source.(source).old)
			maps.Copy(old, map[string]string{
				rates: "19\n", "e2e/project.json": projectText,
				"libs/q/q.go":     "package q\n\nimport \"os\"\n\nfunc G() int { b, _ := os.ReadFile(\"rates.json\"); return len(b) }\n",
				"libs/p/p.go":     "package p\n\nimport \"os\"\n\nfunc F() int { a, _ := os.ReadFile(\"" + c.opens + "\"); b, _ := os.ReadFile(\"../project.json\"); return len(a) + len(b) }\n",
				"e2e/a/a_test.go": "package a\n\nimport (\n\t\"example.com/repo/libs/p\"\n\t\"example.com/repo/libs/q\"\n)\n\nfunc TestOld(t *testing.T) { q.G() }\n\nfunc TestStale(t *testing.T) { p.F() }\n",
			})
			base := maps.Clone(old)
			base[rates] = "20\n"
			updated := maps.Clone(base)
			updated["e2e/project.json"] = edit(t, projectText, `"{workspaceRoot}/schemas/a.json"`, `"{workspaceRoot}/schemas/b.json"`)
			in.Source = linkedSource{baseSource{source{old: old, updated: updated}, base}, links{}}
			in.Since = []testimpact.Change{{Path: rates, Status: 'M'}}
			in.Changes = []testimpact.Change{{Path: "e2e/project.json", Status: 'M'}}
			stale := passedTest("e2e/a", "TestStale", 10, []string{"libs/p/p.go#F"}, rates)
			stale.ReadBeside, stale.Handed = []string{rates}, c.handed
			in.Map = testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{passedTest("e2e/a", "TestOld", 10, []string{"libs/q/q.go#G"}, rates), stale}, in.Map.Packages)
			in.Tests = map[string][]string{"e2e/a": {"TestOld", "TestStale"}}
			plan := selectPlan(t, in)
			reasons := reasonsByTest(plan)["e2e/a TestStale"]
			if plan.Mode == testimpact.ModeFull || len(reasons) > 0 != c.runs {
				t.Errorf("mode %q (%q), TestStale runs for %q, want it to run: %v", plan.Mode, plan.Full, reasons, c.runs)
			}
		})
	}
}
