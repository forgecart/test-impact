// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"fmt"
	"go/build"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forgecart/test-impact"
)

// tracedStart builds a program of a tree, whose main.go it holds, and returns
// the packages that ran something at start, in the order in which the runtime
// says that they did.
func tracedStart(t *testing.T, tree map[string]string) []string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range treeWith(tree, map[string]string{"go.mod": "module example.com/repo\n\ngo 1.27\n"}) {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatalf("write the program: %v", err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatalf("write the program: %v", err)
		}
	}
	program := filepath.Join(dir, "program.exe")
	compile := exec.CommandContext(t.Context(), "go", "build", "-o", program, ".")
	compile.Dir = dir
	compile.Env = append(os.Environ(), "CGO_ENABLED=0", "GOPROXY=off", "GOFLAGS=", "GOWORK=off", "GOTOOLCHAIN=local", "GODEBUG=")
	if out, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("build the program: %v\n%s", err, out)
	}
	run := exec.CommandContext(t.Context(), program)
	run.Env = append(os.Environ(), "GODEBUG=inittrace=1")
	out, err := run.CombinedOutput()
	if err != nil {
		t.Fatalf("run the program: %v\n%s", err, out)
	}
	var started []string
	for line := range strings.Lines(string(out)) {
		if fields := strings.Fields(line); len(fields) > 2 && fields[0] == "init" && strings.HasPrefix(fields[2], "@") && fields[1] != "main" {
			started = append(started, fields[1])
		}
	}
	return started
}

// The plan works out which packages of a binary run something at start, and in
// which order, as the toolchain has them do. The runtime says of a real program
// what it ran and when, of the standard library and of packages that hold one
// declaration each. Where the source does not show what the compiler does with a
// value, the plan says so: only there may the two differ. A toolchain that lays
// out other values, or that orders the packages otherwise, fails here.
func TestThePlanWorksOutTheOrderInWhichAProgramStarts(t *testing.T) {
	t.Parallel()
	const low = "import \"example.com/repo/libs/low\"\n\n"
	held := []struct{ text, runs string }{
		{"const C = 1", "no"},
		{"var V int", "no"},
		{"func init() {}", "no"},
		{"func init() { println() }", "yes"},
		{"var v int\n\nfunc init() { v = 1 }", "yes"},
		{"var on bool\n\nfunc init() {\n\tif on {\n\t\tprintln()\n\t}\n}", "may"},
		{"func init() {\n\tif false {\n\t\tprintln()\n\t}\n}", "may"},
		{"var V = 1 + 2", "no"},
		{"var V, W = true, \"a\" + \"b\"", "no"},
		{"var V error = nil", "no"},
		{"var V = map[string]int{\"a\": 1}", "yes"},
		{"var V = map[string]int{}", "yes"},
		{"var _ = map[string]int{\"a\": 1}", "no"},
		{"type names map[string]int\n\nvar V = names{\"a\": 1}", "may"},
		{"const one, two = 1, one + 1\n\nvar V = [4]uint8{one, 3: two}", "no"},
		{"type kind string\n\nconst a kind = \"a\"\n\nvar V = []kind{a, kind(\"b\"), \"c\"}", "no"},
		{"type point struct{ x, y int }\n\nvar V = []point{{1, 2}, {y: 3}}", "no"},
		{"type point struct{ x, y int }\n\nvar V = []*point{{1, 2}, nil, {y: 3}}", "no"},
		{"type point struct{ x, y int }\n\nvar V = &point{x: 1}", "no"},
		{"type table [2]row\n\ntype row []string\n\nvar V = table{{\"a\"}, {\"b\", \"c\"}}", "no"},
		{"var V = []any{1, \"a\", nil}", "no"},
		{"var V = []map[string]int{{\"a\": 1}}", "may"},
		{"var V = struct{ at map[string]int }{map[string]int{\"a\": 1}}", "may"},
		{"func f() int { return 1 }\n\nvar V = f", "no"},
		{"func f() int { return 1 }\n\nvar V = []func() int{f, func() int { return 2 }}", "no"},
		{"func f() int { return 1 }\n\nvar V = f()", "may"},
		{"var a = 1\n\nvar V = a", "may"},
		{"type T struct{}\n\nfunc (*T) M() {}\n\nvar _ interface{ M() } = (*T)(nil)", "no"},
		{"type T[E any] struct{ at *E }\n\nvar _ = &T[int]{}", "no"},
		{low + "var V = []int{low.One}", "no"},
		{low + "var V = low.F", "no"},
		{low + "var V = low.At", "yes"},
		{low + "var V = !low.On.Is && low.On.Is", "yes"},
		{low + "var V = low.At == 1 || true", "may"},
		{low + "var _ = low.At", "may"},
		{low + "var V = &low.At", "may"},
		{low + "var n int\n\nfunc init() {\n\tif low.On.Is {\n\t\tn = 1\n\t}\n}", "yes"},
		{low + "func init() {\n\tif low.One == 2 {\n\t\tprintln()\n\t}\n}", "may"},
	}
	std := []string{"compress/gzip", "encoding/json", "go/types", "html/template", "image/gif", "log/slog", "math/big", "os/exec", "regexp", "testing", "text/tabwriter", "unicode/utf8"}
	body := "\nimport (\n"
	for _, importPath := range std {
		body += "\t_ \"" + importPath + "\"\n"
	}
	tree := map[string]string{"libs/low/low.go": "package low\n\nconst One = 1\n\nvar At int\n\nvar On struct{ Is bool }\n\nfunc F() {}\n"}
	for i, h := range held {
		tree[fmt.Sprintf("libs/v%02d/v.go", i)] = "package v\n\n" + h.text + "\n"
		body += fmt.Sprintf("\t_ \"%slibs/v%02d\"\n", mp, i)
	}
	// Some that wait for others, of the workspace and of the standard library.
	for name, imports := range map[string][]string{"apps/early": {"image/gif", mp + "libs/v03"}, "apps/late": {"unicode/utf8", mp + "libs/v10"}, "libs/both": {mp + "apps/early", "errors"}, "libs/after": {mp + "libs/low"}} {
		tree[name+"/n.go"] = linkGraph{map[string][]string{"n": imports}, map[string]bool{"n": true}}.file("n", "n")
		body += "\t_ \"" + mp + name + "\"\n"
	}
	body += ")\n"
	program := treeWith(tree, map[string]string{"main.go": "package main\n" + body + "\nfunc main() {}\n"})
	tested := treeWith(tree, map[string]string{"e2e/a/a_test.go": "package a\n" + body})
	started := tracedStart(t, program)
	if !slices.Contains(started, "runtime") || !slices.Contains(started, mp+"libs/v03") {
		t.Fatalf("the program says that it started %q, want the runtime and libs/v03 among them", started)
	}

	src := toolchain{source: source{old: tested, updated: tested}, read: map[string]*build.Package{}}
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{passedTest("e2e/a", "TestOrder", 10, nil)}, importersIn(tested))
	m.SetLinked(map[string][]string{"e2e/a": linkedBy(src, tested, "e2e/a")})
	order, why := testimpact.StartOrderOf(testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: testsOf(m), Source: src}, "e2e/a")
	if why != "" {
		t.Fatalf("the order cannot be told: %s", why)
	}
	for i, h := range held {
		at := fmt.Sprintf("%slibs/v%02d", mp, i)
		runs := order.Runs[at]
		if runs == "" {
			// It has no place at all.
			runs = "no"
		}
		if runs != h.runs {
			t.Errorf("%q runs something at start: %s, want %s", h.text, runs, h.runs)
		}
	}
	// A program may not import what go test has a test binary do beside testing.
	linked, _ := src.Outside(std...)
	for _, p := range order.Order {
		if ran := slices.Contains(started, p); order.Runs[p] == "yes" && !ran && (strings.HasPrefix(p, mp) || slices.Contains(linked, p)) || order.Runs[p] == "no" && ran {
			t.Errorf("%s runs something at start: %s, and the program says %v", p, order.Runs[p], ran)
		}
	}
	for _, p := range started {
		if !slices.Contains(order.Order, p) {
			t.Errorf("%s runs something at start, and has no place in the order", p)
		}
	}
	sure := func(of []string) []string {
		return slices.DeleteFunc(slices.Clone(of), func(p string) bool { return !slices.Contains(started, p) || slices.Contains(order.Doubt, p) })
	}
	if got, want := sure(order.Order), sure(started); !slices.Equal(got, want) {
		t.Errorf("the packages start as %q, want %q", got, want)
	}
	if share := len(order.Doubt); share*10 > len(order.Order) {
		t.Errorf("%d of %d packages may start earlier than worked out: %q", share, len(order.Order), order.Doubt)
	}
	t.Logf("%d packages, of which %d run something at start; in doubt: %q", len(order.Order), len(started), order.Doubt)
}

// The packages that the cases of the order change: libs/money makes a text of an
// amount, and libs/fees says it in its error once it imports libs/money.
const (
	moneyFile  = "package money\n\nimport \"strconv\"\n\nfunc Text(cents int) string { return strconv.Itoa(cents) }\n"
	feesFile   = "package fees\n\nimport \"errors\"\n\nfunc Of(cents int) (int, error) {\n\tif cents < 0 {\n\t\treturn 0, errors.New(\"below zero\")\n\t}\n\treturn cents / 100, nil\n}\n"
	amountFile = "package fees\n\nimport (\n\t\"errors\"\n\n\t\"example.com/repo/libs/money\"\n)\n\nfunc Of(cents int) (int, error) {\n\tif cents < 0 {\n\t\treturn 0, errors.New(\"below zero: \" + money.Text(cents))\n\t}\n\treturn cents / 100, nil\n}\n"
)

// blankImports is a file of the package of a name that imports the paths, and
// notesStart one that has its package note a name as it starts, and that imports
// the packages beside.
func blankImports(clause string, paths ...string) string {
	text := "package " + clause + "\n"
	for _, p := range paths {
		text += "\nimport _ \"" + p + "\"\n"
	}
	return text
}

func notesStart(clause, name string, waits ...string) string {
	return blankImports(clause, waits...) + "\nimport \"example.com/repo/libs/log\"\n\nfunc init() { log.Order = append(log.Order, \"" + name + "\") }\n"
}

// linksLibs is the test file of e2e/a, which imports the packages of libs and
// notes that it started.
func linksLibs(names ...string) string {
	text := "package a\n\nimport (\n\t\"testing\"\n\n\t\"example.com/repo/libs/log\"\n"
	for _, name := range names {
		text += "\t_ \"" + mp + "libs/" + name + "\"\n"
	}
	return text + ")\n\nfunc init() { log.Order = append(log.Order, \"tests\") }\n\nfunc TestOrder(t *testing.T) { _ = log.Order }\n"
}

// An import between two packages that a binary links, a value that gives one of
// them its place, and an import of a test file pick the tests of the binary
// where two packages that act at start change places, and no test where none do,
// whatever waits for the importer. Every case goes to the toolchain as well: a
// program that links what the test binary does notes what acts in the order in
// which it starts.
func TestAChangeOfTheOrderReachesTheTestsWhereTwoPackagesThatActChangePlaces(t *testing.T) {
	t.Parallel()
	type files = map[string]string
	const (
		order = ": the packages may start in another order: "
		gains = "its binary links the package libs/fees, which imports " + mp + "libs/money, a package that the binary links already, for the first time in libs/fees/fees.go" + order
		// filled is a package that only makes a value when it starts.
		filled = "package zeal\n\nvar Names = map[string]int{\"zero\": 0}\n"
	)
	importing, notes, tests := blankImports, notesStart, linksLibs
	shop := func(sets ...files) files {
		return mergeFiles(append([]files{{"libs/money/money.go": moneyFile, "libs/fees/fees.go": feesFile, "e2e/a/a_test.go": tests("money", "fees")}}, sets...))
	}
	says := files{"libs/fees/fees.go": amountFile}
	for _, c := range []struct {
		name         string
		old, updated files
		// was and is are what the program notes, is "" where that is was.
		was, is string
		// why is the reason of the pick, "" for none.
		why string
		// made are the directories of generated code (Generated.Dirs).
		made []string
	}{
		{name: "neither of the two does anything, and the test file does", old: shop(), updated: says, was: "tests"},
		{name: "the imported one alone acts", old: shop(files{"libs/money/note.go": notes("money", "money")}), updated: says, was: "money tests"},
		{name: "the importer alone acts", old: shop(files{"libs/bell/b.go": notes("bell", "bell"), "libs/zeal/z.go": filled, "e2e/a/a_test.go": tests("bell", "zeal")}), updated: files{"libs/bell/zeal.go": importing("bell", mp+"libs/zeal")}, was: "bell tests"},
		{
			name: "both act", old: shop(files{"libs/money/note.go": notes("money", "money"), "libs/fees/note.go": notes("fees", "fees")}), updated: says, was: "fees money tests", is: "money fees tests",
			why: gains + "libs/fees starts later than libs/money now, and libs/fees/note.go has an init function, and libs/money/note.go has an init function",
		},
		{name: "the import goes again, and neither of the two acts", old: shop(says), updated: files{"libs/fees/fees.go": feesFile}, was: "tests"},
		{
			name: "the import goes again, and both act", old: shop(says, files{"libs/money/note.go": notes("money", "money"), "libs/fees/note.go": notes("fees", "fees")}), updated: files{"libs/fees/fees.go": feesFile}, was: "money fees tests", is: "fees money tests",
			why: "its binary links the package libs/fees, whose file libs/fees/fees.go no longer imports " + mp + "libs/money" + order + "libs/fees starts earlier than libs/money now, and libs/fees/note.go has an init function, and libs/money/note.go has an init function",
		},
		{
			name: "the importer passes a third package, and both act", old: shop(files{"libs/fees/note.go": notes("fees", "fees"), "libs/house/h.go": notes("house", "house", "errors"), "e2e/a/a_test.go": tests("money", "fees", "house")}), updated: says, was: "fees house tests", is: "house fees tests",
			why: gains + "libs/fees starts later than libs/house now, and libs/fees/note.go has an init function, and libs/house/h.go has an init function",
		},
		{
			name: "what waits for the importer passes one that acts, and acts itself", old: shop(files{"libs/gate/g.go": importing("gate", mp+"libs/fees"), "libs/gate/note.go": notes("gate", "gate"), "libs/house/h.go": notes("house", "house", "errors"), "e2e/a/a_test.go": tests("money", "gate", "house")}), updated: says, was: "gate house tests", is: "house gate tests",
			why: gains + "libs/gate starts later than libs/house now, and libs/gate/note.go has an init function, and libs/house/h.go has an init function",
		},
		{
			name: "an initialiser of the importer reads a variable of another package, and the one it passed acts",
			old: shop(files{
				"libs/fees/seen.go": "package fees\n\nimport \"example.com/repo/libs/log\"\n\nvar Seen = log.Order\n", "libs/house/h.go": notes("house", "house", "errors"),
				"e2e/a/a_test.go": tests("money", "fees", "house"),
			}),
			updated: says, was: "house tests",
			why: gains + "libs/fees starts later than libs/house now, and an initialiser of libs/fees/seen.go reads log.Order, which another package may have changed by then, and libs/house/h.go has an init function",
		},
		{name: "such an initialiser, and the one it passed does nothing", old: shop(files{"libs/bell/b.go": "package bell\n\nimport \"example.com/repo/libs/log\"\n\nvar Seen = log.Order\n", "libs/zeal/z.go": filled, "e2e/a/a_test.go": tests("bell", "zeal")}), updated: files{"libs/bell/zeal.go": importing("bell", mp+"libs/zeal")}, was: "tests"},
		{
			name:    "one that acts waits last for a package that may have a place or not",
			old:     shop(files{"libs/maybe/m.go": "package maybe\n\nvar zero = 0\n\nvar List = []int{zero}\n", "libs/house/h.go": importing("house", mp+"libs/maybe"), "libs/house/note.go": notes("house", "house"), "e2e/a/a_test.go": tests("money", "fees", "house")}),
			updated: says, was: "house tests", why: gains + "the test files of e2e/a start later, and e2e/a/a_test.go has an init function",
		},
		{
			name:    "a package that may have a place or not, which none waits for last",
			old:     shop(files{"libs/maybe/m.go": "package maybe\n\nvar zero = 0\n\nvar List = []int{zero}\n", "libs/house/h.go": importing("house", mp+"libs/maybe", "strconv"), "libs/house/note.go": notes("house", "house"), "e2e/a/a_test.go": tests("money", "fees", "house")}),
			updated: says, was: "house tests",
		},
		{
			name: "the tree does not show what one package imports", old: shop(files{"libs/made/m.go": importing("made", "strconv"), "e2e/a/a_test.go": tests("money", "fees", "made")}), updated: says, was: "tests", made: []string{"made"},
			why: gains + "the test files of e2e/a start later, and e2e/a/a_test.go has an init function",
		},
		{name: "a value gives a package its place, and no two that act change places", old: shop(files{"libs/names/n.go": "package names\n", "libs/early/e.go": importing("early", mp+"libs/names"), "libs/house/h.go": notes("house", "house"), "e2e/a/a_test.go": tests("early", "house")}), updated: files{"libs/names/n.go": "package names\n\nvar Names = map[string]int{\"zero\": 0}\n"}, was: "house tests"},
		{name: "a test file gains the import of a package that the binary links, and no two that act change places", old: shop(files{"e2e/a/more_test.go": "package a\n"}), updated: files{"e2e/a/more_test.go": importing("a", "text/tabwriter")}, was: "tests"},
		{name: "a test file loses the import of one that the external test package still has, and no two that act change places", old: shop(files{"e2e/a/more_test.go": importing("a", mp+"libs/zeal"), "e2e/a/outer_test.go": importing("a_test", mp+"libs/zeal"), "libs/zeal/z.go": filled}), updated: files{"e2e/a/more_test.go": "package a\n"}, was: "tests"},
		{name: "a file for one system alone gains the import", old: shop(files{"libs/money/note.go": notes("money", "money"), "libs/fees/note.go": notes("fees", "fees")}), updated: files{"libs/fees/fees_windows.go": importing("fees", mp+"libs/money")}, was: "fees money tests"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old := notingTree(c.old)
			updated := treeWith(old, c.updated)
			if was := startedAs(t, old); was != c.was {
				t.Errorf("the packages started as %q before, want %q", was, c.was)
			}
			is := c.is
			if is == "" {
				is = c.was
			}
			if got := startedAs(t, updated); got != is {
				t.Errorf("the packages start as %q, want %q", got, is)
			}
			in := notingInput(t, old, updated)
			in.Config.Generated.Dirs = c.made
			plan := besideNew(t, in)
			reasons := allOf(plan, "e2e/a TestOrder")
			if c.why == "" && len(plan.Picks) != 0 || c.why != "" && (len(plan.Picks) != 1 || !slices.Contains(reasons, c.why)) {
				t.Errorf("picked %v (%q), want e2e/a TestOrder for %q", pickedIDs(plan), reasons, c.why)
			}
		})
	}
}

// A binary of some hundred packages, each of which may import those before it,
// and of which one in three acts at start: two imports that come at once pick its
// test where what acts starts in another order for them, and else none. The time
// says what such a binary costs a plan, which works its order out once, however
// many of its packages import another.
func TestAnImportInALargeBinaryIsJudgedByWhatChangesPlaces(t *testing.T) {
	t.Parallel()
	const size, early = 600, 40
	rnd := rand.New(rand.NewPCG(1, 138))
	g := linkGraph{imports: map[string][]string{"strconv": nil}, starts: map[string]bool{"strconv": true}}
	var dirs []string
	for i := range size {
		dir := fmt.Sprintf("libs/p%03d", rnd.IntN(1000))
		if g.imports[mp+dir] != nil {
			continue
		}
		imports := []string{"strconv"}
		for range 8 * min(i/early, 1) {
			if below := mp + dirs[rnd.IntN(len(dirs))]; !slices.Contains(imports, below) {
				imports = append(imports, below)
			}
		}
		// The early ones, which nearly all others wait for, do nothing and wait for
		// none of these.
		g.imports[mp+dir], g.starts[mp+dir] = imports, i >= early && rnd.IntN(3) == 0
		dirs = append(dirs, dir)
	}
	old := map[string]string{"/strconv/s.go": g.file("strconv", "strconv"), "/testing/t.go": "package testing\n\nimport _ \"strconv\"\n"}
	var all []string
	for _, dir := range dirs {
		old[dir+"/p.go"] = g.file("p", mp+dir)
		all = append(all, mp+dir)
	}
	g.imports["main"] = all
	old["e2e/shop/shop_test.go"] = "package shop\n\nimport \"testing\"\n\nfunc init() { println() }\n\nfunc TestShop(t *testing.T) {}\n"
	old["e2e/shop/deps_test.go"] = linkGraph{map[string][]string{"shop": all}, nil}.file("shop", "shop")
	was := g.order()
	quiet, moved := 0, 0
	var spent time.Duration
	for at := 1; at < len(dirs) && (quiet < 10 || moved < 10); at++ {
		// Two imports come in one change: every other time to two of the packages
		// that most others wait for.
		importers := []string{dirs[at], dirs[len(dirs)-at]}
		if at%2 == 0 {
			importers = []string{dirs[1+rnd.IntN(early-1)], dirs[1+rnd.IntN(early-1)]}
		}
		updated, after := maps.Clone(old), linkGraph{maps.Clone(g.imports), g.starts}
		for _, dir := range importers {
			below := mp + dirs[rnd.IntN(slices.Index(dirs, dir)+1)]
			if below != mp+dir && !slices.Contains(g.imports[mp+dir], below) {
				after.imports[mp+dir] = append(slices.Clone(g.imports[mp+dir]), below)
				updated[dir+"/p.go"] = after.file("p", mp+dir)
			}
		}
		changes := changesBetween(old, updated)
		same := slices.Equal(was, after.order())
		if len(changes) == 0 || same && quiet == 10 || !same && moved == 10 {
			continue
		}
		m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{passedTest("e2e/shop", "TestShop", 10, nil)}, importersIn(old))
		m.SetLinked(map[string][]string{"e2e/shop": append([]string{mp + "e2e/shop", "testing", "strconv"}, all...)})
		start := time.Now()
		plan := besideNew(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: testsOf(m), Source: beyond{source{old: old, updated: updated}}, Changes: changes})
		spent += time.Since(start)
		if picked := len(plan.Picks) > 0; picked == same {
			t.Errorf("%v: picked %v (%q), and that what acts starts in its order is %v", changes, pickedIDs(plan), reasonsOf(plan), same)
		}
		if same {
			quiet++
		} else {
			moved++
		}
	}
	if quiet < 10 || moved < 10 {
		t.Fatalf("%d changes left the order as it was and %d did not, want 10 of each", quiet, moved)
	}
	t.Logf("a binary of %d packages: %d changes left the order as it was and %d did not, %s for each plan", len(dirs), quiet, moved, (spent / time.Duration(quiet+moved)).Round(time.Millisecond))
}

// Each pass of the tests is a binary of its own: where the order differs in the
// one that a variant's tags build, the tests run, and where it does in none, no
// test does.
func TestTheOrderIsWorkedOutForEachPassOfTheTests(t *testing.T) {
	t.Parallel()
	const slow = "//go:build slow\n\npackage a\n\nimport _ \"example.com/repo/libs/b\"\n"
	for _, c := range []struct {
		name string
		tags []string
		// b is what libs/b does at start beside its imports.
		b, why string
	}{
		{"a file that a variant builds gains the import", []string{"slow"}, noting("b", ""), "libs/a starts later than libs/b now, and libs/a/a.go has an init function, and libs/b/b.go has an init function"},
		{"the package it imports does nothing at start", []string{"slow"}, "package b\n\nvar Names = map[string]int{\"b\": 1}\n", ""},
		{"no variant builds the file", []string{"other"}, noting("b", ""), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old := notingTree(map[string]string{"libs/b/b.go": c.b})
			in := notingInput(t, old, treeWith(old, map[string]string{"libs/a/slow.go": slow}))
			in.Config.Variants = []testimpact.Variant{{Name: "more", Tags: c.tags}}
			plan := besideNew(t, in)
			want := "its binary links the package libs/a, which imports " + mp + "libs/b, a package that the binary links already, for the first time in libs/a/slow.go: the packages may start in another order: " + c.why
			if reasons := allOf(plan, "e2e/a TestOrder"); c.why == "" && len(plan.Picks) != 0 || c.why != "" && !slices.Contains(reasons, want) {
				t.Errorf("picked %v (%q), want e2e/a TestOrder for %q", pickedIDs(plan), reasons, c.why)
			}
		})
	}
}
