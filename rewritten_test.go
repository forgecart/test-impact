// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

const rewrittenFile = "libs/p/p.go"

// goFileWith is a Go file of a package that imports what its text names of these.
func goFileWith(pkg, text string) string {
	imports := ""
	for _, importPath := range []string{"bufio", "embed", "fmt", "maps", "math/rand/v2", "os", "os/exec", "regexp", "slices", "strconv", "strings", "sync", "testing", "testing/fstest", "time", mp + "libs/p", mp + "libs/q"} {
		name := strings.TrimSuffix(importPath, "/v2")
		if name = name[strings.LastIndexByte(name, '/')+1:]; strings.Contains(text, name+".") {
			imports += "\t\"" + importPath + "\"\n"
		}
	}
	return "package " + pkg + "\n\nimport (\n" + imports + ")\n\n" + text + "\n"
}

// rewritten is a landing that rewrites TestF of e2e/a, a test of libs/p, as
// TestG of e2e/b is.
type rewritten struct {
	name string
	// p is the text of libs/p and q that of libs/q; Load calls read where p is
	// not given.
	p, q string
	// was and is are the body of TestF before the landing and after it, and
	// other the one of TestG. TestF calls Load now where is is not given.
	was, is, other string
	// helpers stand beside the tests in their files.
	helpers string
	// had and has are the functions of libs/p that TestF executed before and
	// now, Load and read where has is not given, and did those of TestG.
	had, has, did string
	// want are the functions still marked.
	want string
}

const loading = "func Load() { read() }\n\nfunc read() {}\n"

// recs are the records of the two tests, where each passed.
func (c rewritten) recs(ofF string) []testimpact.Recorded {
	var out []testimpact.Recorded
	for _, did := range []struct{ pkg, name, funcs string }{{"e2e/a", "TestF", ofF}, {"e2e/b", "TestG", c.did}} {
		rec := testimpact.Recorded{Test: testimpact.Test{Package: did.pkg, Name: did.name, Passed: true}}
		for _, fn := range strings.Fields(did.funcs) {
			rec.Funcs = append(rec.Funcs, rewrittenKey(fn))
		}
		out = append(out, rec)
	}
	return out
}

// rewrittenKey is the key of a function of libs/p, or of libs/q for "q.<name>".
func rewrittenKey(fn string) string {
	if of, ok := strings.CutPrefix(fn, "q."); ok {
		return "libs/q/q.go#" + of
	}
	return rewrittenFile + "#" + fn
}

// trees are the workspace before the landing and after it.
func (c rewritten) trees() (old, updated map[string]string) {
	test := func(pkg, name, body string) string {
		return goFileWith(pkg, "func "+name+"(t *testing.T) {\n"+body+"\n}\n\n"+c.helpers)
	}
	old = map[string]string{
		rewrittenFile: goFileWith("p", cmp.Or(c.p, loading)), "libs/q/q.go": goFileWith("q", c.q),
		"e2e/a/a_test.go": test("a", "TestF", c.was), "e2e/b/b_test.go": test("b", "TestG", c.other),
	}
	updated = map[string]string{"e2e/a/a_test.go": test("a", "TestF", cmp.Or(c.is, "p.Load()"))}
	for file, text := range old {
		updated[file] = cmp.Or(updated[file], text)
	}
	return old, updated
}

// marks carries the map before to the landing and returns the functions that
// are marked as executed only sometimes once Rewritten is asked.
func (c rewritten) marks(t *testing.T, change func(before, fresh *testimpact.Map, in *testimpact.Input)) string {
	t.Helper()
	packages := map[string]testimpact.Package{"libs/p": {Imports: []string{"libs/q"}}, "libs/q": {}, "e2e/a": {Imports: []string{"libs/p", "libs/q"}}, "e2e/b": {Imports: []string{"libs/p", "libs/q"}}}
	has := cmp.Or(c.has, "Load read")
	var known []string
	for _, fn := range strings.Fields(c.had + " " + has + " " + c.did) {
		known = append(known, rewrittenKey(fn))
	}
	before, fresh := testimpact.Build("c0", "e2e", known, c.recs(c.had), packages), testimpact.Build("c1", "e2e", nil, c.recs(has), packages)
	old, updated := c.trees()
	in := testimpact.Input{
		Config: fixtureConfig(t), Tests: map[string][]string{"e2e/a": {"TestF"}, "e2e/b": {"TestG"}},
		Source: source{old: old, updated: updated}, Changes: []testimpact.Change{{Path: "e2e/a/a_test.go", Status: 'M'}},
	}
	if change != nil {
		change(before, fresh, &in)
	}
	m, err := testimpact.Carry(in.Config, before, fresh, false, in.Tests, func(key string) bool {
		file, fn, _ := strings.Cut(key, "#")
		text, held := updated[file]
		return held && fn != testimpact.VarsFunc && !strings.Contains(text, fn[strings.LastIndexByte(fn, '.')+1:]+"(")
	}, nil)
	if err != nil {
		t.Fatalf("Carry: %v", err)
	}
	in.Map = m
	m.ForgetSometimes(testimpact.Rewritten(in, before, fresh))
	var names []string
	for _, key := range marked(m) {
		names = append(names, strings.TrimPrefix(strings.Replace(key, "libs/q/q.go#", "q.", 1), rewrittenFile+"#"))
	}
	return strings.Join(names, " ")
}

// A landing had TestF call Load, which leads to read: neither needs a mark
// where no test may come to it in another run than those that did. One may whose
// code leads there and does not do the same in every run.
func TestAMarkOfARewrittenTestGoesWhereNoOtherRunComesToTheFunction(t *testing.T) {
	t.Parallel()
	const (
		again = "func Again(n int) {\n\tif n > 1 {\n\t\tread()\n\t}\n}\n\n" + loading
		tick  = "func Tick() {\n\tif time.Now().Second() == 0 {\n\t\tread()\n\t}\n}\n\n" + loading
		level = "func Level() int { return len(os.Args) }\n"
		// first is what a sync.Map calls for the entries it holds.
		first = "func(k, _ any) bool {\n\t\tif k == 1 {\n\t\t\tread()\n\t\t}\n\t\treturn false\n\t}"
	)
	cases := []rewritten{
		{name: "the test calls it now"},
		{name: "a helper of the test does", is: "helper()", helpers: "func helper() { p.Load() }"},
		{name: "the test no longer calls it", was: "p.Load()", is: "p.Other()", had: "Load read", has: "Other", p: loading + "\nfunc Other() {}\n"},
		{name: "the test, which is not steady, calls it now", is: "p.Load()\nt.Log(len(os.Args))"},
		// The test itself, before the landing or after it.
		{name: "the test called it in some runs before", was: "if len(os.Args) > 9 {\n\tp.Load()\n}", want: "Load read"},
		{name: "a helper of it did", was: "helper(len(os.Args))", helpers: "func helper(n int) {\n\tif n > 9 {\n\t\tp.Load()\n\t}\n}", want: "Load read"},
		{name: "what runs before every test did", is: "p.Load()", helpers: "func TestMain(m *testing.M) {\n\tif len(os.Args) > 9 {\n\t\tp.Load()\n\t}\n}", want: "Load read"},
		{name: "the test called it in some runs before, and names it no longer", was: "if len(os.Args) > 9 {\n\tp.Load()\n}", is: "t.Log()", want: "Load read"},
		{name: "one of two init functions of its file did", is: "p.Load()", helpers: "func init() {\n\tif len(os.Args) > 9 {\n\t\tp.Load()\n\t}\n}\n\nfunc init() {}", want: "Load read"},
		{name: "the old test names it and does the same in every run", was: "if len(\"a\") > 9 {\n\tp.Load()\n}"},
		{name: "a function that it executed before calls it at times", p: tick, was: "p.Tick()", is: "p.Tick()\np.Load()", had: "Tick", has: "Tick Load read", want: "read"},
		{name: "a function that it executed before calls it for what it is given", p: again, was: "p.Again(1)", is: "p.Again(2)", had: "Again", has: "Again read"},
		{name: "what it is given is of the time", p: again, was: "p.Again(time.Now().Second())", is: "p.Again(2)", had: "Again", has: "Again read", want: "read"},
		{name: "the test calls it no longer in some runs", p: tick, was: "p.Tick()", is: "p.Tick()\nt.Log()", had: "Tick read", has: "Tick", want: "read"},
		// Another test.
		{name: "another test comes near it at times", p: tick, other: "p.Tick()", did: "Tick", want: "read"},
		{name: "another test comes near it for what it is given", p: again, other: "p.Again(1)", did: "Again"},
		{name: "another test comes near it for a constant of its file", p: again, other: "p.Again(one)", helpers: "const one = 1", did: "Again"},
		{name: "another test gives it what another function asks for", p: again + "\n" + level, other: "p.Again(p.Level())", did: "Again Level", want: "read"},
		{name: "another test names it and calls it in some runs", other: "if len(os.Args) > 9 {\n\tp.Load()\n}", want: "Load read"},
		{name: "another test calls it for the name of its directory", p: again, other: "p.Again(len(t.TempDir()))", did: "Again", want: "read"},
		{name: "another test calls it for the name of its directory, by an interface of the package", p: again + "\ntype TB interface{ TempDir() string }\n\nfunc Dir(t TB) { Again(len(t.TempDir())) }\n", other: "p.Dir(t)", did: "Dir Again", want: "read"},
		{name: "another test calls it for the time, by a method of its file", p: again, other: "p.Again(fake{}.late())", helpers: "type fake struct{}\n\nfunc (fake) late() int { return time.Now().Second() }", did: "Again", want: "read"},
		{name: "another test starts one that calls it", other: "_ = exec.Command(os.Args[0], \"-test.run=Child\").Run()", helpers: "func TestChild(t *testing.T) { p.Load() }", want: "Load read"},
		{name: "another test starts one by a function that it calls", p: "func Start() { _ = exec.Command(os.Args[0], \"-test.run=Child\").Run() }\n\n" + loading, other: "p.Start()", did: "Start", helpers: "func TestChild(t *testing.T) { p.Load() }", want: "Load read"},
		{name: "another test holds a word that begins like the flag that starts one", other: "t.Log(\"test.run_ended\", len(os.Args))", helpers: "func unused() { p.Load() }"},
		{name: "another test has a name in its code that is not of the package", other: "q.Load()\nt.Log(len(os.Args))", q: "func Load() {}\n"},
		// The way.
		{name: "a goroutine calls it", p: "func Load() { go read() }\n\nfunc read() {}\n", want: "read"},
		{name: "a function that waits does", p: "var c = make(chan int, 1)\n\nfunc Load() {\n\tc := make(chan int, 1)\n\tc <- 1\n\tread()\n}\n\nfunc read() {}\n", want: "read"},
		{name: "a function that receives does", p: "func Load() { <-wait(); read() }\n\nfunc wait() chan int { return nil }\n\nfunc read() {}\n", want: "read"},
		{name: "a select statement does", p: "func Load() {\n\tselect {\n\tdefault:\n\t\tread()\n\t}\n}\n\nfunc read() {}\n", want: "read"},
		{name: "a function literal does", p: "func Load() { func() { read() }() }\n\nfunc read() {}\n"},
		{name: "a function that asks for the time does", p: strings.Replace(tick, "Tick() {", "Tick() {\n\tread()", 1), is: "p.Tick()", has: "Tick read", want: "read"},
		{name: "a function that names a length of time does", p: "const wait = time.Second\n\nfunc Load() { read(2 * time.Second + wait) }\n\nfunc read(time.Duration) {}\n"},
		{name: "a function that asks for chance does", p: "func Load() {\n\tif rand.N(2) == 0 {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n", want: "read"},
		{name: "a function that is handed chance does", p: "func Load(r *rand.Rand) {\n\tif r.IntN(2) == 0 {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n", is: "p.Load(rand.New(nil))", want: "read"},
		{name: "a function that asks another for the time does", p: "func Load() {\n\tif late() {\n\t\tread()\n\t}\n}\n\nfunc late() bool { return time.Now().Second() > 9 }\n\nfunc read() {}\n", has: "Load late read", want: "late read"},
		{name: "a function that asks another package for it does", p: "func Load() {\n\tif q.Late() {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n", q: "func Late() bool { return time.Now().Second() > 9 }\n", has: "Load q.Late read", want: "read q.Late"},
		{name: "a function that asks a method for it does", p: "type T struct{}\n\nfunc Load() {\n\tif (T{}).late() {\n\t\tread()\n\t}\n}\n\nfunc (T) late() bool { return time.Now().Second() > 9 }\n\nfunc read() {}\n", has: "Load T.late read", want: "T.late read"},
		{name: "a function that asks an interface for it does", p: "type T struct{}\n\nfunc Load(c interface{ late() bool }) {\n\tif c.late() {\n\t\tread()\n\t}\n}\n\nfunc (T) late() bool { return time.Now().Second() > 9 }\n\nfunc read() {}\n", is: "p.Load(p.T{})", has: "Load T.late read", want: "T.late read"},
		{name: "a function that asks a method for it, of a value that only names show, does", p: "type T struct{}\n\nfunc Load() {\n\tif slices.MaxFunc([]T{{}}, func(_, _ T) int { return 0 }).late() {\n\t\tread()\n\t}\n}\n\nfunc (T) late() bool { return time.Now().Second() > 9 }\n\nfunc read() {}\n", has: "Load T.late read", want: "T.late read"},
		{name: "a function does whose variable has the name of a method that asks for it", p: "type T struct{}\n\nfunc Load() {\n\tlate := 1\n\tread(late)\n}\n\nfunc Other() { T{}.late() }\n\nfunc (T) late() bool { return time.Now().Second() > 9 }\n\nfunc read(int) {}\n", is: "p.Load()\np.Other()", has: "Load Other T.late read", want: "T.late"},
		// What a function on the way may name.
		{name: "a variable of the package", p: "var on = true\n\nfunc Load() {\n\tif on {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n", want: "read"},
		{name: "a variable of a type of the standard library", p: "var b strings.Builder\n\nfunc Load() {\n\tif b.Len() == 0 {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n", want: "read"},
		{name: "a variable of its own", p: "var on = true\n\nfunc Load() {\n\ton := len(\"a\") > 0\n\tif on {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n"},
		{name: "a variable of another package", p: "func Load() {\n\tif q.On {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n", q: "var On = true\n", want: "read"},
		{name: "a constant, a type and a function of another package", p: "func Load() {\n\tif q.Of(q.On) == q.Mode(1) {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n", q: "const On = 1\n\ntype Mode int\n\nfunc Of(n int) Mode { return Mode(n) }\n", has: "Load q.Of read"},
		{name: "a table that holds it", p: "var table = []func(){read}\n\nfunc Load() { table[0]() }\n\nfunc read() {}\n", want: "read"},
		{name: "a pattern", p: "var one = regexp.MustCompile(\"a\")\n\nfunc Load() {\n\tif one.MatchString(\"a\") {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n"},
		{name: "a pattern that a function sets", p: "var one = regexp.MustCompile(\"a\")\n\nfunc Set() { one = nil }\n\nfunc Load() {\n\tif one != nil {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n", want: "read"},
		{name: "a text of the process", p: "var one = strconv.Itoa(os.Getpid())\n\nfunc Load() {\n\tif one != \"1\" {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n", want: "read"},
		{name: "embedded files", p: "//go:embed p.go\nvar files embed.FS\n\nfunc Load() {\n\tif _, err := files.ReadFile(\"p.go\"); err == nil {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n"},
		{name: "a slice in order", p: "func Load() {\n\tfor _, n := range numbers() {\n\t\tif n == 1 {\n\t\t\tread()\n\t\t}\n\t}\n}\n\nfunc numbers() []int { return []int{1} }\n\nfunc read() {}\n", has: "Load numbers read"},
		{name: "a slice of another package", p: "func Load() {\n\tfor range q.Numbers() {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n", q: "func Numbers() []int { return []int{1} }\n", has: "Load q.Numbers read"},
		{name: "a map", p: "func Load() {\n\tfor n := range numbers() {\n\t\tif n == 1 {\n\t\t\tread()\n\t\t}\n\t\tbreak\n\t}\n}\n\nfunc numbers() map[int]bool { return map[int]bool{1: true, 2: true} }\n\nfunc read() {}\n", has: "Load numbers read", want: "numbers read"},
		{name: "a map that the standard library hands back", p: "func Load() {\n\tm := maps.Clone(map[int]bool{1: true, 2: true})\n\tfor n := range m {\n\t\tif n == 1 {\n\t\t\tread()\n\t\t}\n\t\tbreak\n\t}\n}\n\nfunc read() {}\n", want: "read"},
		{name: "a map as the standard library hands it back", p: "func Load() {\n\tfor n := range maps.Clone(map[int]bool{1: true, 2: true}) {\n\t\tif n == 1 {\n\t\t\tread()\n\t\t}\n\t\tbreak\n\t}\n}\n\nfunc read() {}\n", want: "read"},
		{name: "a map of a type of another package", p: "func Load() {\n\tfor range q.Numbers() {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n", q: "type Set map[int]bool\n\nfunc Numbers() Set { return Set{1: true} }\n", has: "Load q.Numbers read", want: "read q.Numbers"},
		{name: "what is in order", p: "func Load() {\n\tfor range 1 {\n\t\tfor range \"a\" {\n\t\t\tfor range [1]int{} {\n\t\t\t\tfor range &[1]int{} {\n\t\t\t\t\tfor range func(yield func() bool) { yield() } {\n\t\t\t\t\t\tread()\n\t\t\t\t\t}\n\t\t\t\t}\n\t\t\t}\n\t\t}\n\t}\n}\n\nfunc read() {}\n"},
		{name: "the sorted keys of a map", p: "func Load() {\n\tfor range slices.Sorted(maps.Keys(map[int]bool{1: true})) {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n"},
		{name: "the sorted values of a map", p: "func Load() {\n\tfor range slices.Sorted(maps.Values(map[int]int{1: 1})) {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n"},
		{name: "the sorted keys of a map of the time", p: "func Load() {\n\tfor n := range slices.Sorted(maps.Keys(map[int]bool{time.Now().Second(): true})) {\n\t\tif n > 9 {\n\t\t\tread()\n\t\t}\n\t}\n}\n\nfunc read() {}\n", want: "read"},
		{name: "the keys of a map, sorted by chance", p: "func Load() {\n\tfor _, n := range slices.SortedFunc(maps.Keys(map[int]bool{1: true, 2: true}), func(_, _ int) int { return rand.N(3) - 1 }) {\n\t\tif n == 1 {\n\t\t\tread()\n\t\t}\n\t\tbreak\n\t}\n}\n\nfunc read() {}\n", want: "read"},
		{name: "the keys of a map", p: "func Load() {\n\tfor range slices.Collect(maps.Keys(map[int]bool{1: true})) {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n", want: "read"},
		{name: "the values of a map in no order", p: "func Load() {\n\tm := map[int]int{1: 1, 2: 2}\n\tmaps.EqualFunc(m, m, func(a, _ int) bool {\n\t\tif a == 1 {\n\t\t\tread()\n\t\t}\n\t\treturn false\n\t})\n}\n\nfunc read() {}\n", want: "read"},
		{name: "the fields of a type that is not known here", p: "func Load() {\n\tif t := (bufio.ReadWriter{Reader: nil}); t.Reader == nil {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n"},
		{name: "a key of one that is a variable", p: "var name = \"a\"\n\nfunc Load() {\n\tif _, err := (fstest.MapFS{name: nil}).ReadFile(\"a\"); err == nil {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n", want: "read"},
		{name: "a field of one that is made of what the system has", p: "func Load() {\n\tt := bufio.ReadWriter{Reader: bufio.NewReader(os.Stdin)}\n\tif _, err := t.ReadByte(); err == nil {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n", want: "read"},
		{name: "a type of the language beside a value that is not known here", p: "func Load() {\n\tif _, ok := slices.MaxFunc([]any{1}, func(_, _ any) int { return 0 }).(int); ok {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n"},
		// What a value holds that the way comes by.
		{name: "a field of a type that is steady", p: "type T struct {\n\tb  strings.Builder\n\tat *time.Time\n}\n\nfunc Load() {\n\tt := new(T)\n\tif t.b.WriteString(\"a\"); t.b.Len() == 1 && t.at == nil {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n"},
		{name: "a field that goes over what it holds in no order", p: "type T struct{ m sync.Map }\n\nfunc Load() {\n\tnew(T).m.Range(" + first + ")\n}\n\nfunc read() {}\n", want: "read"},
		{name: "another field of a type that has one", p: "type T struct {\n\tn int\n\tm sync.Map\n}\n\nfunc Load() {\n\tif new(T).n == 0 {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n"},
		{name: "a field of an alias of its type", p: "type M = sync.Map\n\ntype T struct{ m []M }\n\nfunc Load() {\n\tnew(T).m[0].Range(" + first + ")\n}\n\nfunc read() {}\n", want: "read"},
		{name: "a field that has one by a key", p: "type T struct{ m map[int]*sync.Map }\n\nfunc Load() {\n\tnew(T).m[1].Range(" + first + ")\n}\n\nfunc read() {}\n", want: "read"},
		{name: "a field that has one for a key", p: "type T struct{ m map[*sync.Map]int }\n\nfunc Load() {\n\tslices.SortedFunc(maps.Keys(new(T).m), nil)[0].Range(" + first + ")\n}\n\nfunc read() {}\n", want: "read"},
		{name: "a field that returns one", p: "type T struct{ m func() *sync.Map }\n\nfunc Load() {\n\tnew(T).m().Range(" + first + ")\n}\n\nfunc read() {}\n", want: "read"},
		{name: "a field of a type that is made of one", p: "type L[E any] struct{ e E }\n\nfunc (l L[E]) get() E { return l.e }\n\ntype T struct{ l L[*sync.Map] }\n\nfunc Load() {\n\tnew(T).l.get().Range(" + first + ")\n}\n\nfunc read() {}\n", has: "Load L.get read", want: "L.get read"},
		{name: "a field of a slice of them", p: "type M []*sync.Map\n\ntype T struct{ m M }\n\nfunc Load() {\n\tnew(T).m[0].Range(" + first + ")\n}\n\nfunc read() {}\n", want: "read"},
		{name: "a field of another package's type, which only its name shows", p: "func Load() {\n\tslices.MaxFunc([]*q.T{{}}, func(_, _ *q.T) int { return 0 }).M.Range(" + first + ")\n}\n\nfunc read() {}\n", q: "type T struct{ M sync.Map }\n", want: "read"},
		{name: "a field of a type whose package has another name than its path", p: "type T struct{ r *rand.Rand }\n\nfunc Load() {\n\tif new(T).r.IntN(2) == 0 {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n", want: "read"},
		{name: "a field of a type of no name, which only its name shows", p: "type T struct{ in struct{ m sync.Map } }\n\nfunc Load() {\n\tslices.MaxFunc([]*T{{}}, func(_, _ *T) int { return 0 }).in.m.Range(" + first + ")\n}\n\nfunc read() {}\n", want: "read"},
		{name: "a type that embeds one", p: "type T struct{ sync.Map }\n\nfunc Load() {\n\tnew(T).Range(" + first + ")\n}\n\nfunc read() {}\n", want: "read"},
		{name: "a method of a type that embeds one", p: "type T struct{ sync.Map }\n\nfunc Load(t interface{ walk() }) { t.walk() }\n\nfunc (t *T) walk() { t.Range(" + first + ") }\n\nfunc read() {}\n", is: "p.Load(new(p.T))", has: "Load T.walk read", want: "T.walk read"},
		// Where names do not tell.
		{name: "an init function calls it", p: loading + "\nfunc init() { read() }\n", want: "read"},
		{name: "an initialiser does", p: "var n = read()\n\nfunc Load() { read() }\n\nfunc read() int { return 1 }\n", want: "read"},
		{name: "a blank variable holds it", p: loading + "\nvar _ = read\n", other: "_ = len(os.Args)", helpers: "func unused() { p.Load() }"},
		{name: "a function literal of a variable", p: "var load = func() {}\n\nfunc Load() { load() }\n", has: "Load " + testimpact.VarsFunc, want: testimpact.VarsFunc},
		{name: "a method that is not exported", p: "type T struct{}\n\nfunc Load() { T{}.read() }\n\nfunc (T) read() {}\n", has: "Load T.read"},
		{name: "an exported method, and what only it leads to", p: "type T struct{}\n\nfunc Load() { T{}.Read() }\n\nfunc (T) Read() { T{}.fill() }\n\nfunc (T) fill() {}\n", has: "Load T.Read T.fill", want: "T.Read T.fill"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := c.marks(t, nil); got != c.want {
				t.Errorf("marked %q, want %q", got, c.want)
			}
		})
	}
}

// What the two maps and the landing say for themselves may keep a mark too.
func TestAMarkOfARewrittenTestStaysForWhatTheMapsSay(t *testing.T) {
	t.Parallel()
	mark := func(m *testimpact.Map, fn string) {
		at, _ := slices.BinarySearch(m.Funcs, rewrittenKey(fn))
		m.Sometimes = append(m.Sometimes, at)
	}
	cases := []struct {
		c      rewritten
		change func(before, fresh *testimpact.Map, in *testimpact.Input)
	}{
		{rewritten{name: "it was marked before", want: "read"}, func(before, _ *testimpact.Map, _ *testimpact.Input) { mark(before, "read") }},
		{rewritten{name: "the landing changed no test file of the package", want: "Load read"}, func(_, _ *testimpact.Map, in *testimpact.Input) { in.Changes[0].Path = "e2e/b/b_test.go" }},
		{rewritten{name: "the landing changed the function alone", want: "Load read"}, func(_, _ *testimpact.Map, in *testimpact.Input) { in.Changes[0].Path = rewrittenFile }},
		{rewritten{name: "the test executed a function of the package that is gone", had: "Fetch", was: "t.Log(len(os.Args))", want: "Load read"}, nil},
		{rewritten{name: "a file of the package does not parse", want: "read"}, func(_, _ *testimpact.Map, in *testimpact.Input) {
			in.Source.(source).updated["libs/p/more.go"] = "package p\n\nfunc { read }\n"
		}},
		{rewritten{name: "another test failed before it came there", other: "p.Load()", did: "Load read"}, func(_, fresh *testimpact.Map, _ *testimpact.Input) {
			at := slices.IndexFunc(fresh.Tests, func(t testimpact.Test) bool { return t.Name == "TestG" })
			fresh.Tests[at].Passed, fresh.Tests[at].Executed = false, nil
		}},
		{rewritten{name: "a function of another package leads there at times", q: "func Run(n int) {\n\tif n > 9 {\n\t\tp.Load()\n\t}\n}\n", other: "q.Run(len(os.Args))", did: "q.Run", want: "Load read"}, func(before, fresh *testimpact.Map, _ *testimpact.Input) {
			for _, m := range []*testimpact.Map{before, fresh} {
				m.Packages["libs/q"], m.Packages["libs/p"] = testimpact.Package{Imports: []string{"libs/p"}}, testimpact.Package{}
			}
		}},
		{rewritten{name: "another test is of the external test package", p: "func Again(n int) {\n\tif n > 1 {\n\t\tread()\n\t}\n}\n\n" + loading, other: "p.Again(1)", did: "Again"}, func(_, _ *testimpact.Map, in *testimpact.Input) {
			for _, tree := range []map[string]string{in.Source.(source).old, in.Source.(source).updated} {
				tree["e2e/b/b_test.go"] = strings.Replace(tree["e2e/b/b_test.go"], "package b\n", "package b_test\n", 1)
				tree["e2e/b/b.go"] = "package b\n"
			}
		}},
		{rewritten{name: "a test file of another test does not parse", want: "Load read"}, func(_, _ *testimpact.Map, in *testimpact.Input) {
			in.Source.(source).updated["e2e/b/more_test.go"] = "package b\n\nfunc { p.Load() }\n"
		}},
		{rewritten{name: "the old test file does not parse", want: "Load read"}, func(_, _ *testimpact.Map, in *testimpact.Input) {
			in.Source.(source).old["e2e/a/a_test.go"] = "package a\n\nfunc {\n"
		}},
		{rewritten{name: "the old test file does not hold the test", want: "Load read"}, func(_, _ *testimpact.Map, in *testimpact.Input) {
			in.Source.(source).old["e2e/a/a_test.go"] = "package a\n"
		}},
		{rewritten{name: "a function that another test executed has no body", did: "Again Made", p: "func Again() {\n\tif false {\n\t\tread()\n\t}\n}\n\nfunc Made()\n\n" + loading, want: "read"}, nil},
		{rewritten{name: "a file has two init functions that another test executed", did: "Again init", p: "func Again() {\n\tif false {\n\t\tread()\n\t}\n}\n\nfunc init() { println(len(os.Args)) }\n\nfunc init() {}\n\n" + loading, want: "read"}, nil},
		{rewritten{name: "the package lends a function by a directive", p: "//go:linkname read other.read\n" + loading, want: "Load read"}, nil},
		{rewritten{name: "the package holds assembly", want: "Load read"}, func(_, _ *testimpact.Map, in *testimpact.Input) {
			in.Source.(source).updated["libs/p/p.s"] = "TEXT ·F(SB),$0\n"
		}},
		{rewritten{name: "a function on the way has no body", p: "func Load() {\n\tif q.Late() {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n", q: "func Late() bool\n", want: "read"}, func(_, _ *testimpact.Map, in *testimpact.Input) {
			in.Source.(source).updated["libs/q/q.s"] = "TEXT ·Late(SB),$0\n"
		}},
		{rewritten{name: "a file that no build takes makes a constant of a variable", p: "func Load() {\n\tif on {\n\t\tread()\n\t}\n}\n\nfunc read() {}\n", want: "read"}, func(_, _ *testimpact.Map, in *testimpact.Input) {
			maps.Copy(in.Source.(source).updated, map[string]string{"libs/p/a.go": "//go:build never\n\npackage p\n\nconst on = true\n", "libs/p/b.go": "package p\n\nvar on = true\n"})
		}},
		{rewritten{name: "a test file that no build takes calls it at times"}, func(_, _ *testimpact.Map, in *testimpact.Input) {
			in.Source.(source).updated["e2e/b/never_test.go"] = "//go:build never\n\npackage b\n\nimport (\n\t\"os\"\n\n\t\"" + mp + "libs/p\"\n)\n\nfunc init() {\n\tif len(os.Args) > 9 {\n\t\tp.Load()\n\t}\n}\n"
		}},
		{rewritten{name: "a package that imports it takes a function by a directive", want: "Load read"}, func(before, fresh *testimpact.Map, in *testimpact.Input) {
			before.Packages["libs/r"], fresh.Packages["libs/r"] = testimpact.Package{Imports: []string{"libs/p"}}, testimpact.Package{Imports: []string{"libs/p"}}
			in.Source.(source).updated["libs/r/r.go"] = "package r\n\nimport _ \"" + mp + "libs/p\"\n\n//go:linkname taken " + mp + "libs/p.read\nfunc taken()\n"
		}},
		{rewritten{name: "a package that imports it holds a file that the tree does not", did: "q.Load", want: "Load read"}, func(before, fresh *testimpact.Map, in *testimpact.Input) {
			before.Packages["libs/q"], fresh.Packages["libs/q"] = testimpact.Package{Imports: []string{"libs/p"}}, testimpact.Package{Imports: []string{"libs/p"}}
			delete(in.Source.(source).updated, "libs/q/q.go")
		}},
		{rewritten{name: "the tests ran against one program", want: "Load read"}, func(before, fresh *testimpact.Map, _ *testimpact.Input) { before.Imported, fresh.Imported = true, true }},
		{rewritten{name: "generated code that the tree does not hold imports the package", want: "Load read"}, func(before, fresh *testimpact.Map, in *testimpact.Input) {
			before.Packages["gen/made"], fresh.Packages["gen/made"] = testimpact.Package{Imports: []string{"libs/p"}}, testimpact.Package{Imports: []string{"libs/p"}}
			in.Config.Generated.Dirs = []string{"gen"}
		}},
	}
	for _, c := range cases {
		t.Run(c.c.name, func(t *testing.T) {
			t.Parallel()
			if got := c.c.marks(t, c.change); got != c.c.want {
				t.Errorf("marked %q, want %q", got, c.c.want)
			}
		})
	}
}
