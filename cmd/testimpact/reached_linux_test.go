// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/clock"
)

// The tests of this file hold a plan against the go command: a workspace is
// recorded, a change is made to it, and every test that passed before the
// change and fails after it has to be among the picks. The workspaces are of
// one module, libs, whose import paths start with fixturePrefix.
const (
	reachedLibs   = "libs"
	reachedConfig = "reached.testimpact.yaml"
)

// realWorkspace is a workspace in a directory of the test's own, whose
// tests the go command builds and runs as in
// TestAChangeOutsideTheModuleFailsItsPickedTest (cache_test.go).
type realWorkspace struct {
	t *testing.T
	// dir holds the workspace, root, and what is made of it.
	dir, root string
	world     world
}

func newRealWorkspace(t *testing.T, files map[string]string) *realWorkspace {
	t.Helper()
	dir := t.TempDir()
	started := &system{clock: clock.System()}
	t.Cleanup(started.close)
	out, err := started.output(t.Context(), dir, false, "go", "env", "GOCACHE")
	if err != nil {
		t.Fatalf("ask the go command for its build cache: %v", err)
	}
	cache := strings.TrimSpace(string(out))
	if cache == "" || cache == "off" {
		cache = filepath.Join(dir, "gocache")
	}
	w := &realWorkspace{t: t, dir: dir, root: filepath.Join(dir, "ws")}
	w.world = world{
		// The coverage test file goes to a cache directory of the test's
		// own (coverInitHome), not the user's.
		getenv: func(name string) string {
			switch name {
			case "XDG_CACHE_HOME":
				return filepath.Join(dir, "cache")
			case eventVariable:
				// The run that tests this module may be one of a merge queue.
				return ""
			}
			return os.Getenv(name)
		},
		programs: cacheHolePrograms{system: started, env: []string{
			"GOENV=off", "GOPROXY=off", "GOFLAGS=", "GOTOOLCHAIN=local", "CGO_ENABLED=0",
			"GOWORK=" + filepath.Join(w.root, "go.work"),
			"GOCACHE=" + cache,
			"GOMODCACHE=" + filepath.Join(dir, "gomodcache"),
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		}},
		clock: started.clock, links: ownModules, tests: started,
		budget: func() budget { return newCgroupBudget(os.DirFS("/"), runtime.NumCPU()) },
	}
	if err := os.MkdirAll(w.root, 0o700); err != nil {
		t.Fatalf("make the workspace: %v", err)
	}
	w.git("init", "-q")
	w.commit(files)
	return w
}

func (w *realWorkspace) git(args ...string) string {
	w.t.Helper()
	out, err := w.world.programs.output(w.t.Context(), w.root, true, "git", args...)
	if err != nil {
		w.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit writes the files, removes those whose text is "", and returns the
// commit that holds it.
func (w *realWorkspace) commit(files map[string]string) string {
	w.t.Helper()
	for name, text := range files {
		file := filepath.Join(w.root, filepath.FromSlash(name))
		if text == "" {
			if err := os.Remove(file); err != nil {
				w.t.Fatalf("remove a file of the workspace: %v", err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			w.t.Fatalf("write the workspace: %v", err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			w.t.Fatalf("write the workspace: %v", err)
		}
	}
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "files")
	return w.git("rev-parse", "HEAD")
}

// run runs a subcommand of testimpact on the workspace.
func (w *realWorkspace) run(subcommand string, args ...string) {
	w.t.Helper()
	var stdout, stderr bytes.Buffer
	if err := command(w.t.Context(), append([]string{subcommand, "-root", w.root}, args...), w.world, &stdout, &stderr); err != nil {
		w.t.Fatalf("testimpact %s: %v\n%s\n%s", subcommand, err, stdout.String(), stderr.String())
	}
}

// record records the tests of the module and returns the map's file.
func (w *realWorkspace) record() string {
	w.t.Helper()
	file := filepath.Join(w.dir, "map.json.gz")
	w.run("record", "-config", filepath.Join(w.root, reachedConfig), "-module", reachedLibs, "-jobs", "2", "-out", file)
	return file
}

// plan plans what differs between the commit base and the last one, as a
// gate does. Where base is "" it plans as a recording does: what differs since
// the map's commit.
func (w *realWorkspace) plan(recorded, base string) testimpact.Plan {
	w.t.Helper()
	file := filepath.Join(w.dir, "plan.json")
	args := []string{"-config", filepath.Join(w.root, reachedConfig), "-module", reachedLibs, "-map", recorded, "-head", "HEAD", "-out", file}
	if base != "" {
		args = append(args, "-base", base)
	}
	w.run("plan", args...)
	data, err := os.ReadFile(file)
	if err != nil {
		w.t.Fatalf("read the plan: %v", err)
	}
	var plan testimpact.Plan
	if err := json.Unmarshal(data, &plan); err != nil {
		w.t.Fatalf("read the plan: %v", err)
	}
	return plan
}

// picks returns the tests that such a plan picks, each "<package> <test>",
// sorted.
func (w *realWorkspace) picks(recorded, base string) []string {
	w.t.Helper()
	plan := w.plan(recorded, base)
	if plan.Mode == testimpact.ModeFull {
		w.t.Fatalf("the plan runs every test: %q", plan.Full)
	}
	var picks []string
	for _, pick := range plan.Picks {
		picks = append(picks, pick.Package+" "+pick.Name)
	}
	slices.Sort(picks)
	return picks
}

// land makes a change to the workspace as a landing on the commit of the map
// recorded, and the next map as a trunk's recording does: the tests that a
// plan of the change picks are recorded, and every other is carried. It
// returns the map's file and the picks.
func (w *realWorkspace) land(change map[string]string, recorded string) (next string, picks []string) {
	w.t.Helper()
	w.commit(change)
	picks = w.picks(recorded, "")
	next = filepath.Join(w.dir, "next.json.gz")
	plan, shard := filepath.Join(w.dir, "plan.json"), filepath.Join(w.dir, "shard.json.gz")
	merge := []string{"-config", filepath.Join(w.root, reachedConfig), "-previous", recorded, "-plan", plan, "-out", next}
	if len(picks) > 0 {
		w.run("record", "-config", filepath.Join(w.root, reachedConfig), "-module", reachedLibs, "-jobs", "2", "-plan", plan, "-out", shard)
		merge = append(merge, shard)
	}
	w.run("merge", merge...)
	return next, picks
}

// results runs every test of the module as go test does and returns how
// each ended, "pass" or "fail", by "<package> <test>". What a test runs below
// it, as a fuzz target its corpus files, is that test's. None is taken from the
// go command's cache, which asks for no file outside the module.
func (w *realWorkspace) results() map[string]string {
	w.t.Helper()
	// go test fails where a test does; what it says of each is read.
	out, runErr := w.world.programs.output(w.t.Context(), filepath.Join(w.root, reachedLibs), false, "go", "test", "-count=1", "-json", "./...")
	ended := map[string]string{}
	for dec := json.NewDecoder(bytes.NewReader(out)); ; {
		var event struct{ Action, Package, Test string }
		if err := dec.Decode(&event); err == io.EOF {
			break
		} else if err != nil {
			w.t.Fatalf("read what go test says: %v\n%s", err, out)
		}
		if event.Test != "" && !strings.Contains(event.Test, "/") && (event.Action == "pass" || event.Action == "fail") {
			ended[strings.TrimPrefix(event.Package, fixturePrefix)+" "+event.Test] = event.Action
		}
	}
	if len(ended) == 0 {
		w.t.Fatalf("go test ran no test: %v\n%s", runErr, out)
	}
	return ended
}

// holds makes a change to the workspace as it is at the commit base, where
// its tests end as before says, and undoes it: exactly the tests of breaks
// that passed fail with it, and a plan of it over the map recorded picks
// exactly those of picks, the ones that fail among them.
func (w *realWorkspace) holds(name string, change, before map[string]string, recorded, base string, breaks, picks []string) {
	w.t.Helper()
	w.commit(change)
	var broke []string
	for test, ended := range w.results() {
		if ended == "fail" && before[test] == "pass" {
			broke = append(broke, test)
		}
	}
	slices.Sort(broke)
	if !slices.Equal(broke, breaks) {
		w.t.Errorf("%s: the change breaks %q, want %q", name, broke, breaks)
	}
	got := w.picks(recorded, base)
	if !slices.Equal(got, picks) {
		w.t.Errorf("%s: the plan picks %q, want %q", name, got, picks)
	}
	for _, test := range broke {
		if !slices.Contains(got, test) {
			w.t.Errorf("%s: the change breaks %s, which the plan leaves out", name, test)
		}
	}
	w.git("reset", "-q", "--hard", base)
}

// reachedModule returns the files that each workspace of these tests holds,
// with the entries given in its config.
func reachedModule(config string) map[string]string {
	return map[string]string{
		"go.work":     "go 1.27\n\nuse ./libs\n",
		"libs/go.mod": "module " + fixturePrefix + "libs\n\ngo 1.27\n",
		reachedConfig: "version: 1\notherFiles: reached\nmodule:\n  prefix: " + fixturePrefix + "\nbuild: {constraints: gate, cgo: false}\n" + config,
		// reg is a registry that packages write to as they start.
		"libs/reg/reg.go": "package reg\n\nvar names []string\n\nfunc Add(name string) int {\n\tnames = append(names, name)\n\treturn len(names)\n}\n\nfunc Names() []string { return names }\n",
	}
}

// Every form in which the code may name a key of a keyed file: a sum, a
// function's own constants, a constant that each build declares, a package
// that holds no function and names the key as the binary starts, and a
// function that a landing added after the recording. The key goes, its value
// changes, and the order of the keys changes.
func TestAKeyThatBreaksARecordedTestPicksIt(t *testing.T) {
	t.Parallel()
	const all = `{"build.f": "F", "kept.f": "F", "landed.f": "F", "order.f": "F", "own.f": "F", "reg.f": "F", "sum.f": "F"}` + "\n"
	const lib = fixturePrefix + "libs/"
	const app = "package app\n\nimport \"" + lib + `text"

const space = "sum."

func Sum() string { return text.Text(space + "f") }

func Own() string {
	const own = "own."
	const key = own + "f"
	return text.Text(key)
}

func Build() string { return text.Text(perBuild) }

func Kept() string { return text.Text("kept.f") }

func Whole() string { return text.Raw() }
`
	files := reachedModule("keyedEmbeds:\n  - paths: [libs/text/data/]\n    every: [\"libs/text/text.go#Raw\"]\n    why: \"the texts by key\"\n")
	maps.Copy(files, map[string]string{
		"libs/text/data/app.json": all,
		"libs/text/text.go": `package text

import (
	"embed"
	"encoding/json"
)

//go:embed data
var files embed.FS

func Raw() string {
	body, err := files.ReadFile("data/app.json")
	if err != nil {
		panic(err)
	}
	return string(body)
}

func Text(key string) string {
	body, err := files.ReadFile("data/app.json")
	if err != nil {
		panic(err)
	}
	texts := map[string]string{}
	if err := json.Unmarshal(body, &texts); err != nil {
		panic(err)
	}
	return texts[key]
}
`,
		"libs/text/text_test.go":  "package text\n\nimport \"testing\"\n\nfunc TestRules(t *testing.T) {\n\tif Text(\"kept.f\") == \"\" {\n\t\tt.Fatal(\"no text\")\n\t}\n}\n",
		"libs/app/app.go":         app,
		"libs/app/build_linux.go": "package app\n\nconst perBuild = \"build.f\"\n",
		"libs/app/build_other.go": "//go:build !linux\n\npackage app\n\nconst perBuild = \"other.f\"\n",
		"libs/app/app_test.go": `package app

import (
	"strings"
	"testing"
)

func want(t *testing.T, got string) {
	if got != "F" {
		t.Fatalf("got %q", got)
	}
}

func TestSum(t *testing.T)   { want(t, Sum()) }
func TestOwn(t *testing.T)   { want(t, Own()) }
func TestBuild(t *testing.T) { want(t, Build()) }
func TestKept(t *testing.T)  { want(t, Kept()) }

func TestWhole(t *testing.T) {
	if !strings.HasPrefix(Whole(), "{\"build.f\": ") {
		t.Fatal(Whole())
	}
}
`,
		"libs/decl/decl.go":      "package decl\n\nimport \"" + lib + "reg\"\n\nvar _ = reg.Add(\"reg.f\")\n",
		"libs/shop/shop.go":      "package shop\n\nimport (\n\t_ \"" + lib + "decl\"\n\t\"" + lib + "reg\"\n\t\"" + lib + "text\"\n)\n\nfunc All() bool {\n\tfor _, name := range reg.Names() {\n\t\tif text.Text(name) != \"F\" {\n\t\t\treturn false\n\t\t}\n\t}\n\treturn true\n}\n",
		"libs/shop/shop_test.go": "package shop\n\nimport \"testing\"\n\nfunc TestAll(t *testing.T) {\n\tif !All() {\n\t\tt.Fatal(\"a name has no text\")\n\t}\n}\n\nfunc TestNone(t *testing.T) {}\n",
		"libs/till/till.go":      "package till\n\nimport \"" + lib + "text\"\n\nfunc Sell() string { return text.Text(\"kept.f\") }\n",
		"libs/till/till_test.go": "package till\n\nimport \"testing\"\n\nfunc TestSell(t *testing.T) {\n\tif Sell() != \"F\" {\n\t\tt.Fatal(Sell())\n\t}\n}\n",
	})
	w := newRealWorkspace(t, files)
	base := w.git("rev-parse", "HEAD")
	recorded := w.record()
	before := w.results()
	named := []string{"libs/app TestBuild", "libs/app TestOwn", "libs/app TestSum", "libs/shop TestAll"}
	whole := "libs/app TestWhole"
	picks := func(more ...string) []string {
		return slices.Sorted(slices.Values(append(more, whole, "libs/text TestRules")))
	}
	for _, c := range []struct {
		name, texts   string
		breaks, picks []string
	}{
		// TestWhole sees that the first key is another one.
		{"the keys went", `{"kept.f": "F", "order.f": "F"}` + "\n", slices.Sorted(slices.Values(append([]string{whole}, named...))), picks(named...)},
		// All but that of kept.f, which the replacer passes over whole.
		{"their values changed", strings.NewReplacer(`"kept.f": "F"`, `"kept.f": "F"`, `"F"`, `"G"`).Replace(all), named, picks(named...)},
		{"their order changed", `{"order.f": "F", "build.f": "F", "kept.f": "F", "landed.f": "F", "own.f": "F", "reg.f": "F", "sum.f": "F"}` + "\n", []string{whole}, picks()},
	} {
		w.holds(c.name, map[string]string{"libs/text/data/app.json": c.texts}, before, recorded, base, c.breaks, c.picks)
	}

	// The record of TestSell holds no code of libs/app, which its function
	// comes to since the landing.
	landed := w.commit(map[string]string{
		"libs/app/app.go":   app + "\nfunc Landed() string { return text.Text(\"landed.f\") }\n",
		"libs/till/till.go": "package till\n\nimport \"" + lib + "app\"\n\nfunc Sell() string { return app.Landed() }\n",
	})
	w.holds("a key went that a landed function names", map[string]string{"libs/text/data/app.json": strings.Replace(all, `"landed.f": "F", `, "", 1)}, w.results(), recorded, landed,
		[]string{"libs/till TestSell"},
		// Landed stands for every function of its package.
		picks("libs/app TestBuild", "libs/app TestKept", "libs/app TestOwn", "libs/app TestSum", "libs/till TestSell"))

	// The function that the landing has TestSell come to stood already: the
	// map holds it, and holds of TestSell that it did not execute it.
	w.git("reset", "-q", "--hard", base)
	landed = w.commit(map[string]string{"libs/till/till.go": "package till\n\nimport \"" + lib + "app\"\n\nfunc Sell() string { return app.Own() }\n"})
	w.holds("a key went that a function names to which a landing brought a test", map[string]string{"libs/text/data/app.json": strings.Replace(all, `"own.f": "F", `, "", 1)}, w.results(), recorded, landed,
		[]string{"libs/app TestOwn", "libs/till TestSell"}, picks("libs/app TestOwn", "libs/till TestSell"))
}

// A test file's import that makes a package start in another order: each
// package under test counts, as it starts, the names that others registered
// before it. One of them now waits for a package that only its external test
// package waited for, one has its first test file and with it the testing
// package, one no longer waits for what it did, and one gains an import that
// it waited for already. Two lose a package from their binary: one with the
// test function that named it, and one with a file that held nothing else.
func TestAnImportThatMovesAPackageInTheStartOrderPicksTheTestsItBreaks(t *testing.T) {
	t.Parallel()
	const lib = fixturePrefix + "libs/"
	files := reachedModule("")
	// A package that starts once what it imports has: later than the testing
	// package for text/template, and before it for regexp and flag.
	for name, after := range map[string]string{"zeta": "text/template", "zinc": "flag", "zulu": "regexp"} {
		files["libs/"+name+"/"+name+".go"] = "package " + name + "\n\nimport (\n\t_ \"" + after + "\"\n\n\t\"" + lib + "reg\"\n)\n\nconst Name = \"" + name + "\"\n\nfunc init() { reg.Add(Name) }\n"
	}
	// counting is a package that counts the names as it starts, and tests a
	// test of it that wants so many.
	counting := func(name string) string {
		return "package " + name + "\n\nimport \"" + lib + "reg\"\n\nvar seen int\n\nfunc init() { seen = len(reg.Names()) }\n\nfunc Seen() int { return seen }\n"
	}
	tests := func(clause, test, seen, want string, imports ...string) string {
		text := "package " + clause + "\n\nimport (\n\t\"testing\"\n\n"
		for _, path := range imports {
			text += "\t" + path + "\n"
		}
		return text + ")\n\nfunc " + test + "(t *testing.T) {\n\tif got := " + seen + "; got != " + want + " {\n\t\tt.Fatalf(\"%d names were registered before the package started\", got)\n\t}\n}\n"
	}
	blank := func(name string) string { return "_ \"" + lib + name + "\"" }
	named := func(name string) string { return "\"" + lib + name + "\"" }
	for _, name := range []string{"cart", "desk", "fair", "gate", "hall", "lane", "page"} {
		files["libs/"+name+"/"+name+".go"] = counting(name)
	}
	maps.Copy(files, map[string]string{
		"libs/cart/cart_test.go":   tests("cart", "TestInside", "Seen()", "0"),
		"libs/cart/out_test.go":    tests("cart_test", "TestOutside", "cart.Seen()", "0", named("cart"), blank("zeta")),
		"libs/desk/out_test.go":    tests("desk_test", "TestOutside", "desk.Seen()", "0", named("desk"), blank("zulu")),
		"libs/fair/fair_test.go":   tests("fair", "TestInside", "Seen()", "1", blank("zeta")),
		"libs/fair/out_test.go":    tests("fair_test", "TestOutside", "fair.Seen()", "1", named("fair"), blank("zeta")),
		"libs/gate/gate_test.go":   tests("gate", "TestInside", "Seen()", "1"),
		"libs/gate/other_test.go":  "package gate\n\nimport _ \"" + lib + "zeta\"\n",
		"libs/gate/out_test.go":    tests("gate_test", "TestOutside", "gate.Seen()", "1", named("gate"), blank("zeta")),
		"libs/hall/hall_test.go":   tests("hall", "TestInside", "Seen()", "1"),
		"libs/hall/name_test.go":   "package hall\n\nimport (\n\t\"testing\"\n\n\t" + named("zeta") + "\n)\n\nfunc TestName(t *testing.T) { _ = zeta.Name }\n",
		"libs/lane/lane_test.go":   tests("lane", "TestInside", "Seen()", "1"),
		"libs/lane/other_test.go":  "package lane\n\nimport _ \"" + lib + "zeta\"\n",
		"libs/page/export_test.go": "package page\n\nfunc Inner() int { return seen }\n",
		"libs/page/out_test.go":    tests("page_test", "TestOutside", "page.Inner()", "0", named("page"), blank("zinc")),
	})
	w := newRealWorkspace(t, files)
	base := w.git("rev-parse", "HEAD")
	recorded := w.record()
	w.holds("imports that came and went", map[string]string{
		"libs/cart/cart_test.go":   tests("cart", "TestInside", "Seen()", "0", blank("zeta")),
		"libs/desk/first_test.go":  "package desk\n\nimport \"testing\"\n\nfunc TestFirst(t *testing.T) {}\n",
		"libs/fair/fair_test.go":   tests("fair", "TestInside", "Seen()", "1"),
		"libs/gate/gate_test.go":   tests("gate", "TestInside", "Seen()", "1", blank("zeta")),
		"libs/hall/name_test.go":   "package hall\n\nimport \"testing\"\n\nfunc TestName(t *testing.T) {}\n",
		"libs/lane/other_test.go":  "",
		"libs/page/export_test.go": "package page\n\nimport _ \"path/filepath\"\n\nfunc Inner() int { return seen }\n",
	}, w.results(), recorded, base,
		[]string{"libs/cart TestInside", "libs/cart TestOutside", "libs/desk TestOutside", "libs/fair TestInside", "libs/fair TestOutside", "libs/hall TestInside", "libs/lane TestInside", "libs/page TestOutside"},
		[]string{"libs/cart TestInside", "libs/cart TestOutside", "libs/desk TestFirst", "libs/desk TestOutside", "libs/fair TestInside", "libs/fair TestOutside", "libs/hall TestInside", "libs/hall TestName", "libs/lane TestInside", "libs/page TestOutside"})
}

// A test file's import that comes to another binary than the one recorded, for
// a landing came between: one took a package from the binary, which the import
// brings back with what it registers, and one brought a package that starts
// between the one under test and what that waits for now. And an import that
// takes the package clause of another: the test that names it did not change.
func TestATestFilesImportAfterALandingPicksTheTestsItBreaks(t *testing.T) {
	t.Parallel()
	const lib = fixturePrefix + "libs/"
	// source is a file of the package clause given, with its imports.
	source := func(clause, body string, paths ...string) string {
		text := "package " + clause + "\n\nimport (\n"
		for _, path := range paths {
			text += "\t" + path + "\n"
		}
		return text + ")\n" + body
	}
	blank := func(name string) string { return "_ \"" + lib + name + "\"" }
	const reg, testkit = `"` + lib + `reg"`, `"testing"`
	word := func(name string) string {
		return source("fair", "\nfunc TestWord(t *testing.T) {\n\tif words.Word() != Word {\n\t\tt.Fatal(words.Word())\n\t}\n}\n", testkit, `"`+lib+name+`"`)
	}
	const once = "\nfunc TestOnce(t *testing.T) {\n\tif names := reg.Names(); len(names) != 1 {\n\t\tt.Fatal(names)\n\t}\n}\n"
	const more = "\nfunc TestMore(t *testing.T) {}\n"
	const out = "\nfunc TestOut(t *testing.T) { _ = desk.Seen() }\n"
	files := reachedModule("")
	maps.Copy(files, map[string]string{
		"libs/kit/kit.go":         source("kit", "\nfunc init() { reg.Add(\"kit\") }\n", reg),
		"libs/cart/cart.go":       source("cart", "", blank("kit")),
		"libs/cart/cart_test.go":  source("cart", once, testkit, reg),
		"libs/cart/more_test.go":  source("cart", more, testkit),
		"libs/late/late.go":       source("late", "\nfunc init() { reg.Add(\"late\") }\n\nfunc Kit(testing.TB) {}\n", testkit, reg),
		"libs/zest/zest.go":       source("zest", "\nfunc Kit(testing.TB) {}\n", testkit),
		"libs/desk/desk.go":       source("desk", "\nvar seen int\n\nfunc init() { seen = len(reg.Names()) }\n\nfunc Seen() int { return seen }\n", reg),
		"libs/desk/desk_test.go":  source("desk", "\nfunc TestSeen(t *testing.T) {\n\tif Seen() != 0 {\n\t\tt.Fatal(Seen())\n\t}\n}\n", testkit),
		"libs/desk/help_test.go":  "package desk\n",
		"libs/desk/out_test.go":   source("desk_test", out, testkit, `"`+lib+`desk"`),
		"libs/alpha/words.go":     "package words\n\nfunc Word() string { return \"alpha\" }\n",
		"libs/beta/words.go":      "package words\n\nfunc Word() string { return \"beta\" }\n",
		"libs/fair/fair.go":       "package fair\n\nconst Word = \"alpha\"\n",
		"libs/fair/fair_test.go":  word("alpha"),
		"libs/fair/other_test.go": source("fair", more, testkit, blank("alpha")),
	})
	w := newRealWorkspace(t, files)
	recorded := w.record()
	landed := w.commit(map[string]string{
		"libs/cart/cart.go":     source("cart", "\nfunc init() { reg.Add(\"kit\") }\n", reg),
		"libs/desk/out_test.go": source("desk_test", out, testkit, `"`+lib+`desk"`, blank("late")),
	})
	w.holds("imports of test files after a landing", map[string]string{
		"libs/cart/more_test.go": source("cart", more, testkit, blank("kit")),
		"libs/desk/help_test.go": source("desk", "", blank("zest")),
		"libs/fair/fair_test.go": word("beta"),
	}, w.results(), recorded, landed,
		[]string{"libs/cart TestOnce", "libs/desk TestSeen", "libs/fair TestWord"},
		[]string{"libs/cart TestMore", "libs/cart TestOnce", "libs/desk TestOut", "libs/desk TestSeen", "libs/fair TestMore", "libs/fair TestWord"})
}

// Two landings, each of which moves the pin of a tool, whose module is none of
// the workspace. The first tool is the selector, marked once: a test file's new
// import after it picks no test, for what it brings does nothing at start. The
// second generates code, and its new version writes its first file, into
// libs/alfa: no map knows it, and the repository does not hold it. It brings
// libs/late into the binary of libs/desk, and with the same import libs/desk
// starts after libs/late, where it started before: that breaks TestSeen.
func TestATestFilesImportAfterALandedPinPicksTheTestsItBreaks(t *testing.T) {
	t.Parallel()
	const lib, selector, plug = fixturePrefix + "libs/", "tools/pins/selector/go.mod", "tools/pins/plug/go.mod"
	version := func(v string) string {
		return "module example.com/pins/tool\n\ngo 1.27\n\nrequire example.com/tool " + v + "\n"
	}
	files := reachedModule("fullRun:\n  - {path: " + selector + ", why: \"it decides which tests run\", once: true}\n")
	maps.Copy(files, map[string]string{
		".gitignore": "*_gen.go\n", selector: version("v1.0.0"), plug: version("v1.0.0"),
		"libs/late/late.go":      "package late\n\nimport (\n\t\"testing\"\n\n\t\"" + lib + "reg\"\n)\n\nfunc init() { reg.Add(\"late\") }\n\nfunc Kit(testing.TB) {}\n",
		"libs/zest/zest.go":      "package zest\n\nimport \"testing\"\n\nfunc Kit(testing.TB) {}\n",
		"libs/alfa/alfa.go":      "package alfa\n\nfunc Alfa() int { return 1 }\n",
		"libs/desk/desk.go":      "package desk\n\nimport \"" + lib + "reg\"\n\nvar seen int\n\nfunc init() { seen = len(reg.Names()) }\n\nfunc Seen() int { return seen }\n",
		"libs/desk/desk_test.go": "package desk\n\nimport \"testing\"\n\nfunc TestSeen(t *testing.T) {\n\tif Seen() != 0 {\n\t\tt.Fatal(Seen())\n\t}\n}\n",
		"libs/desk/help_test.go": "package desk\n",
		"libs/desk/out_test.go":  "package desk_test\n\nimport (\n\t\"testing\"\n\n\t\"" + lib + "alfa\"\n\t\"" + lib + "desk\"\n)\n\nfunc TestOut(t *testing.T) { _, _ = desk.Seen(), alfa.Alfa() }\n",
	})
	w := newRealWorkspace(t, files)
	recorded := w.record()
	gains := map[string]string{"libs/desk/help_test.go": "package desk\n\nimport _ \"" + lib + "zest\"\n"}
	landed := w.commit(map[string]string{selector: version("v1.1.0")})
	w.holds("an import after the selector's pin moved", gains, w.results(), recorded, landed, nil, nil)
	landed = w.commit(map[string]string{plug: version("v1.1.0"), "libs/alfa/plug_gen.go": "package alfa\n\nimport _ \"" + lib + "late\"\n\nfunc Plugged() int { return 1 }\n"})
	w.holds("an import after a generator's pin moved", gains, w.results(), recorded, landed, []string{"libs/desk TestSeen"}, []string{"libs/desk TestOut", "libs/desk TestSeen"})
}

// Two landings, one after the other. The first brings a package that does
// nothing at start into test binaries, and its plan leaves their tests out:
// the next map carries their records. The second has that package act as a
// process starts, which each test of those binaries sees.
func TestWhatALandingBringsIntoABinaryReachesItsTestsWithTheNext(t *testing.T) {
	t.Parallel()
	const lib = fixturePrefix + "libs/"
	const none = "\tif names := reg.Names(); len(names) != 0 {\n\t\tt.Fatal(names)\n\t}\n"
	// quiet is a package that registers nothing before Note is called; more
	// comes before Note.
	quiet := func(name, more string) string {
		return "package " + name + "\n\nimport \"" + lib + "reg\"\n\nconst Name = \"" + name + "\"\n" + more + "\nfunc Note() { reg.Add(Name) }\n"
	}
	acts := func(name string) string { return quiet(name, "\nfunc init() { Note() }\n") }
	// tests is a test file of the package name that imports the paths.
	tests := func(name string, paths ...string) string {
		text := "package " + name + "\n\nimport (\n\t\"testing\"\n\n\t\"" + lib + "reg\"\n"
		for _, path := range paths {
			text += "\t_ \"" + lib + path + "\"\n"
		}
		return text + ")\n\nfunc TestFirst(t *testing.T) {\n" + none + "}\n\nfunc TestSecond(t *testing.T) {\n" + none + "}\n"
	}
	// libs/shop runs something at start and sorts after what it comes to
	// import, so that the import moves no package.
	shop := func(paths ...string) string {
		text := "package shop\n\nimport (\n\t\"" + lib + "reg\"\n"
		for _, path := range paths {
			text += "\t_ \"" + lib + path + "\"\n"
		}
		return text + ")\n\nfunc init() { println() }\n\nfunc Shop() []string { return reg.Names() }\n"
	}
	files := reachedModule("")
	maps.Copy(files, map[string]string{
		"libs/ant/ant.go": quiet("ant", ""), "libs/bee/bee.go": quiet("bee", ""), "libs/cat/cat.go": quiet("cat", "\nvar made = Make()\n\nfunc Make() int { return 1 }\n"),
		"libs/shop/shop.go": shop(), "libs/shop/shop_test.go": tests("shop"),
		"libs/till/till.go": "package till\n", "libs/till/till_test.go": tests("till"),
	})
	w := newRealWorkspace(t, files)
	base := w.git("rev-parse", "HEAD")
	recorded := w.record()
	ofShop, ofTill := []string{"libs/shop TestFirst", "libs/shop TestSecond"}, []string{"libs/till TestFirst", "libs/till TestSecond"}
	for _, c := range []struct {
		name          string
		first, second map[string]string
		// breaks is what the second landing breaks, which its plan has to
		// pick, and lands how many of these the first one's plan picks.
		breaks []string
		lands  int
	}{
		{
			"a test file's import, and then an init function",
			map[string]string{"libs/till/till_test.go": tests("till", "ant")}, map[string]string{"libs/ant/ant.go": acts("ant")},
			ofTill, 1,
		},
		{
			"an import of the package's own file, and then an init function",
			map[string]string{"libs/shop/shop.go": shop("bee")}, map[string]string{"libs/bee/bee.go": acts("bee")},
			ofShop, 1,
		},
		{
			"a pure initialiser's function, which then acts",
			map[string]string{"libs/till/till_test.go": tests("till", "cat")}, map[string]string{"libs/cat/cat.go": quiet("cat", "\nvar made = Make()\n\nfunc Make() int { return reg.Add(Name) }\n")},
			ofTill, 2,
		},
	} {
		next, picks := w.land(c.first, recorded)
		if len(picks) != c.lands || slices.ContainsFunc(picks, func(test string) bool { return !slices.Contains(c.breaks, test) }) {
			t.Errorf("%s: the plan of the first landing picks %q, want %d of %q", c.name, picks, c.lands, c.breaks)
		}
		landed := w.git("rev-parse", "HEAD")
		w.holds(c.name, c.second, w.results(), next, landed, c.breaks, c.breaks)
		w.git("reset", "-q", "--hard", base)
	}
}

// A test that another one starts in a child process fails there alone, and
// passes by itself: the pattern it is started by is written out, made by a
// helper of another file, or made of the names of a table. A helper that
// compares the running test's name with those of others starts none.
func TestATestThatAnotherStartsPicksItToo(t *testing.T) {
	t.Parallel()
	source := func(body string, paths ...string) string {
		text := "package at\n\nimport (\n"
		for _, path := range append(paths, `"testing"`) {
			text += "\t" + path + "\n"
		}
		return text + ")\n" + body + "\nfunc TestApart(t *testing.T) {}\n"
	}
	// started is a test that does its work in a child process alone.
	const started = "\nfunc TestStarted(t *testing.T) {\n\tif os.Getenv(\"CHILD\") != \"\" && 1+1 != 2 {\n\t\tt.Fatal()\n\t}\n}\n"
	const child = "\nfunc child(t *testing.T, pattern string) {\n\tc := exec.Command(os.Args[0], pattern)\n\tc.Env = append(os.Environ(), \"CHILD=1\")\n\tif err := c.Run(); err != nil {\n\t\tt.Fatal(err)\n\t}\n}\n"
	const patient = "\nfunc patience(t *testing.T) int {\n\tswitch t.Name() {\n\tcase \"TestSlow\", \"TestSlower\":\n\t\treturn 2\n\t}\n\treturn 1\n}\n\nfunc TestSlow(t *testing.T) {\n\tif patience(t) != 2 {\n\t\tt.Fatal()\n\t}\n}\n\n" +
		"func TestSlower(t *testing.T) { _ = patience(t) }\n\nfunc TestQuick(t *testing.T) { _ = patience(t) }\n"
	files := reachedModule("")
	maps.Copy(files, map[string]string{
		"libs/written/at_test.go":   source(started+child+"\nfunc TestParent(t *testing.T) { child(t, \"-test.run=^TestStarted$\") }\n", `"os"`, `"os/exec"`),
		"libs/helped/at_test.go":    source(started+"\nfunc TestParent(t *testing.T) { childOf(t, \"TestStarted\") }\n", `"os"`),
		"libs/helped/child_test.go": strings.Replace(source(child+"\nfunc childOf(t *testing.T, name string) { child(t, \"-test.run=^\"+name+\"$\") }\n", `"os"`, `"os/exec"`), "TestApart", "TestBeside", 1),
		"libs/listed/at_test.go":    source(started+child+"\nvar children = []string{\"TestStarted\"}\n\nfunc TestParent(t *testing.T) {\n\tfor _, name := range children {\n\t\tchild(t, \"-test.run=\"+name)\n\t}\n}\n", `"os"`, `"os/exec"`),
		"libs/compared/at_test.go":  source(patient),
		"libs/written/written.go":   "package at\n",
		"libs/helped/helped.go":     "package at\n",
		"libs/listed/listed.go":     "package at\n",
		"libs/compared/compared.go": "package at\n",
	})
	w := newRealWorkspace(t, files)
	base := w.git("rev-parse", "HEAD")
	recorded := w.record()
	broken := map[string]string{}
	for _, name := range []string{"written", "helped", "listed"} {
		file := "libs/" + name + "/at_test.go"
		broken[file] = strings.Replace(files[file], "1+1 != 2", "1+1 != 3", 1)
	}
	parents := []string{"libs/helped TestParent", "libs/listed TestParent", "libs/written TestParent"}
	both := []string{"libs/helped TestParent", "libs/helped TestStarted", "libs/listed TestParent", "libs/listed TestStarted", "libs/written TestParent", "libs/written TestStarted"}
	before := w.results()
	w.holds("the tests that others start changed alone", broken, before, recorded, base, parents, both)
	for file, text := range broken {
		broken[file] = text + "\nfunc unused() {}\n"
	}
	w.holds("and the file has a new helper", broken, before, recorded, base, parents, both)
	w.holds("a test that a helper compares the running test's name with", map[string]string{
		"libs/compared/at_test.go": strings.Replace(files["libs/compared/at_test.go"], "if patience(t) != 2 {", "if patience(t) != wanted() {", 1) + "\nfunc wanted() int { return 3 }\n",
	}, before, recorded, base, []string{"libs/compared TestSlow"}, []string{"libs/compared TestSlow"})
}

// A struct type gains a field, and every test that can tell runs: the ones
// that print a value of it, encode one that holds it, compare it as an
// interface, hand it on by one of its methods to code that prints it, or read
// a field that it hides now; by code of the test files too, which another test
// runs in a child process, or a file that only builds with them. One that
// builds a value and reads its name cannot tell, and runs only where no other
// test compiles its package, or where names do not tell.
func TestAFieldThatATypeGainsPicksTheTestsThatSeeIt(t *testing.T) {
	t.Parallel()
	const lib = fixturePrefix + "libs/"
	// pack is a package with a function that TestSees asks, which wants what
	// it says without the field, and a test that only names the type.
	pack := func(imports, code, want string) map[string]string {
		text := "import (\n"
		for _, path := range strings.Fields(imports) {
			text += "\t\"" + path + "\"\n"
		}
		return map[string]string{
			"at.go":      "package at\n\n" + text + "\t\"" + lib + "box\"\n)\n\n" + code + "\n\nfunc Name() string { return box.New().Name }\n",
			"at_test.go": "package at\n\nimport \"testing\"\n\nfunc TestSees(t *testing.T) {\n\tif got := Sees(); got != " + want + " {\n\t\tt.Errorf(\"got %s\", got)\n\t}\n}\n\nfunc TestNames(t *testing.T) {\n\tif Name() != \"b\" {\n\t\tt.Fatal()\n\t}\n}\n",
		}
	}
	files := reachedModule("")
	for name, of := range map[string]map[string]string{
		"printed":  pack("fmt", "func Sees() string { return fmt.Sprint(box.New()) }", `"{b}"`),
		"stored":   pack("encoding/json", "type crate struct{ Boxes []*box.Box }\n\nfunc Sees() string {\n\tb := box.New()\n\tdata, _ := json.Marshal(crate{Boxes: []*box.Box{&b}})\n\treturn string(data)\n}", "`{\"Boxes\":[{\"Name\":\"b\"}]}`"),
		"labeled":  pack(lib+"show", "func Sees() string { return show.Whole(box.New()) }", `"{b}"`),
		"generic":  pack(lib+"show", "func Sees() string { return show.Pair[box.Box]{A: box.New()}.Text() }", `"{b}"`),
		"compared": pack("", "func Sees() (text string) {\n\tdefer func() {\n\t\tif recover() != nil {\n\t\t\ttext = \"cannot\"\n\t\t}\n\t}()\n\tvar a, b any = box.New(), box.New()\n\tif a == b {\n\t\treturn \"same\"\n\t}\n\treturn \"other\"\n}", `"same"`),
		"hidden":   pack("fmt", "type low struct{ inner }\n\ntype inner struct{ Size string }\n\ntype mix struct {\n\tbox.Box\n\tlow\n}\n\nfunc Sees() string {\n\tm := mix{low: low{inner{\"low\"}}}\n\treturn fmt.Sprint(m.Size)\n}", `"low"`),
		"early":    pack("fmt", "var text = fmt.Sprint(box.New())\n\nfunc Sees() string { return text }", `"{b}"`),
	} {
		for file, body := range of {
			files["libs/"+name+"/"+file] = strings.Replace(body, "package at", "package "+name, 1)
		}
	}
	maps.Copy(files, map[string]string{
		"libs/box/box.go":       "package box\n\ntype Box struct {\n\tName string\n}\n\nfunc New() Box { return Box{Name: \"b\"} }\n\nfunc (b Box) Label() string { return b.Name }\n",
		"libs/show/show.go":     "package show\n\nimport \"fmt\"\n\ntype Labeled interface{ Label() string }\n\nfunc Whole(l Labeled) string { return fmt.Sprint(l) }\n\nfunc Label(l Labeled) string { return l.Label() }\n\ntype Pair[E any] struct{ A, B E }\n\nfunc (p Pair[E]) Text() string { return fmt.Sprint(p.A) }\n",
		"libs/named/named.go":   "package named\n\nimport (\n\t\"" + lib + "box\"\n\t\"" + lib + "show\"\n)\n\nfunc Label() string { return show.Label(box.New()) }\n",
		"libs/named/at_test.go": "package named\n\nimport \"testing\"\n\nfunc TestNames(t *testing.T) {\n\tif Label() != \"b\" {\n\t\tt.Fatal()\n\t}\n}\n\nfunc TestApart(t *testing.T) {}\n",
		"libs/again/again.go":   "package again\n\nimport (\n\t\"os\"\n\t\"os/exec\"\n)\n\nfunc Run(test string) error {\n\tc := exec.Command(os.Args[0], \"-test.run=\"+test+\"$\")\n\tc.Env = append(os.Environ(), \"CHILD=1\")\n\treturn c.Run()\n}\n",
		"libs/child/child.go":   "package child\n\nimport (\n\t\"fmt\"\n\n\t\"" + lib + "box\"\n)\n\nfunc Sees() string { return fmt.Sprint(box.New()) }\n",
		"libs/child/at_test.go": "package child\n\nimport (\n\t\"os\"\n\t\"testing\"\n\n\t\"" + lib + "again\"\n\t\"" + lib + "box\"\n)\n\nfunc name(b box.Box) string { return b.Name }\n\nfunc TestHelper(t *testing.T) {\n\tif os.Getenv(\"CHILD\") != \"\" && Sees() != \"{\"+name(box.New())+\"}\" {\n\t\tt.Fatal()\n\t}\n}\n\n" +
			"func TestSees(t *testing.T) {\n\tif err := again.Run(\"Helper\"); err != nil {\n\t\tt.Fatal(err)\n\t}\n}\n\nfunc TestApart(t *testing.T) {}\n",
		"libs/lent/lent.go": "package lent\n\nfunc Text() string { return text() }\n",
		"libs/lent/at_test.go": "package lent\n\nimport (\n\t\"fmt\"\n\t\"testing\"\n\n\t\"" + lib + "box\"\n)\n\nfunc text() string { return fmt.Sprint(box.New()) }\n\nfunc TestSees(t *testing.T) {\n\tif Text() != \"{b}\" {\n\t\tt.Fatal()\n\t}\n}\n\n" +
			"func TestNames(t *testing.T) {\n\tif box.New().Name != \"b\" {\n\t\tt.Fatal()\n\t}\n}\n\nfunc TestApart(t *testing.T) {}\n",
		"libs/tested/tested.go": "package tested\n",
		"libs/tested/at_test.go": "package tested\n\nimport (\n\t\"fmt\"\n\t\"testing\"\n\n\t\"" + lib + "box\"\n)\n\nfunc text(b box.Box) string { return fmt.Sprint(b) }\n\nfunc TestSees(t *testing.T) {\n\tif text(box.New()) != \"{b}\" {\n\t\tt.Fatal()\n\t}\n}\n\n" +
			"func TestNames(t *testing.T) {\n\tif box.New().Name != \"b\" {\n\t\tt.Fatal()\n\t}\n}\n",
	})
	w := newRealWorkspace(t, files)
	base := w.git("rev-parse", "HEAD")
	recorded := w.record()
	sees := []string{"libs/child TestSees", "libs/compared TestSees", "libs/early TestSees", "libs/generic TestSees", "libs/hidden TestSees", "libs/labeled TestSees", "libs/lent TestSees", "libs/printed TestSees", "libs/stored TestSees", "libs/tested TestSees"}
	picks := slices.Sorted(slices.Values(append(slices.Clone(sees), "libs/early TestNames", "libs/lent TestNames", "libs/named TestNames")))
	w.holds("a field that comes", map[string]string{
		"libs/box/box.go": strings.Replace(files["libs/box/box.go"], "\tName string\n", "\tName string\n\tSize []int\n", 1),
	}, w.results(), recorded, base, sees, picks)
}

// A file that only test files embed, and every way in which a test comes to
// what the variable holds: by its name, through a helper, a variable that
// holds it, a method of a type of the test files, or an exported helper that
// the external test package names, with a dot import too; as the test binary
// starts, through an interface that the package's own code calls, from a Go
// file that only builds with the tests and names the variable or what reads
// it, and in a child process that another test starts, by itself or by a
// function of the package. A package may embed its own sources, and one that
// lost what its pattern takes builds no test at all, whether a test reads it
// or none does. Where the package's own code embeds the file too, a test may
// read the variable of the test file and run none of that code.
func TestAFileATestFileEmbedsPicksTheTestsItBreaks(t *testing.T) {
	t.Parallel()
	const lib = fixturePrefix + "libs/"
	// source is a test file of the package clause given, with its imports.
	source := func(clause, body string, paths ...string) string {
		text := "package " + clause + "\n\nimport (\n"
		for _, path := range append(paths, `"testing"`) {
			text += "\t" + path + "\n"
		}
		return text + ")\n" + body
	}
	const embed, golden = `_ "embed"`, "\n//go:embed golden.txt\nvar golden string\n"
	// wants is a test that wants what the file held when it was recorded.
	wants := func(test, got string) string {
		return "\nfunc " + test + "(t *testing.T) {\n\tif got := " + got + "; got != \"one\\n\" {\n\t\tt.Fatal(got)\n\t}\n}\n"
	}
	const apart = "\nfunc TestApart(t *testing.T) {}\n"
	// helper is a test that reads the file in a child process alone.
	const helper = "\nfunc TestHelper(t *testing.T) {\n\tif os.Getenv(\"CHILD\") != \"\" && golden != \"one\\n\" {\n\t\tt.Fatal(golden)\n\t}\n}\n"
	files := reachedModule("")
	for _, name := range []string{"kit", "till", "shown", "plain", "lent", "child", "again", "both"} {
		files["libs/"+name+"/golden.txt"] = "one\n"
	}
	maps.Copy(files, map[string]string{
		"libs/kit/kit.go": "package kit\n\ntype note struct{ golden string }\n\nfunc (n note) String() string { return n.golden }\n",
		"libs/kit/kit_test.go": source("kit", golden+"\nvar copied = golden\n\ntype suite struct{}\n\nfunc (suite) text() string { return golden }\n\nfunc read() string { return golden }\n"+
			wants("TestDirect", "golden")+wants("TestHelped", "read()")+wants("TestCopied", "copied")+wants("TestSuite", "new(suite).text()")+apart, embed),
		"libs/kit/export_test.go": "package kit\n\nfunc Golden() string { return read() }\n",
		"libs/kit/dot_test.go":    source("kit_test", wants("TestDot", "Golden()"), `. "`+lib+`kit"`),
		"libs/kit/out_test.go":    source("kit_test", wants("TestOut", "kit.Golden()")+"\nfunc TestNone(t *testing.T) {}\n", `"`+lib+`kit"`),

		"libs/till/till.go":      "package till\n",
		"libs/till/till_test.go": source("till", golden+"\nvar size int\n\nfunc TestMain(m *testing.M) {\n\tsize = len(golden)\n\tm.Run()\n}\n\nfunc TestSize(t *testing.T) {\n\tif size != 4 {\n\t\tt.Fatal(size)\n\t}\n}\n"+apart+"\nfunc TestText(t *testing.T) { _ = golden }\n", embed),

		"libs/shown/shown.go":      "package shown\n\nimport \"fmt\"\n\ntype Label struct{}\n\nfunc Print() string { return fmt.Sprint(Label{}) }\n",
		"libs/shown/label_test.go": source("shown", golden+"\nfunc (Label) String() string { return golden }\n"+wants("TestPrint", "Print()")+apart+"\nfunc TestText(t *testing.T) { _ = golden }\n", embed),

		"libs/plain/plain.go":      "package plain\n\nfunc Text() string { return golden }\n",
		"libs/plain/plain_test.go": source("plain", golden+wants("TestPlain", "Text()")+apart+"\nfunc TestText(t *testing.T) { _ = golden }\n", embed),

		"libs/lent/lent.go": "package lent\n\nimport \"fmt\"\n\nfunc Read() string { return read() }\n\nfunc Print() string { return fmt.Sprint(note{}) }\n\nfunc Held() string { return held[0] }\n\n" +
			"func Key() (last string) {\n\tfor last = range map[string]bool{golden: true} {\n\t}\n\treturn last\n}\n",
		"libs/lent/lent_test.go": source("lent", golden+"\nfunc read() string { return golden }\n\ntype note struct{}\n\nfunc (note) String() string { return golden }\n\nvar held = []string{golden}\n"+
			wants("TestRead", "Read()")+wants("TestPrint", "Print()")+wants("TestHeld", "Held()")+wants("TestKey", "Key()")+apart+"\nfunc TestText(t *testing.T) { _ = golden }\n", embed),

		"libs/child/child.go": "package child\n",
		"libs/child/child_test.go": source("child", golden+helper+`
func TestParent(t *testing.T) {
	c := exec.Command(os.Args[0], "-test.run=^TestHelper$")
	c.Env = append(os.Environ(), "CHILD=1")
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
}
`+apart, embed, `"os"`, `"os/exec"`),

		"libs/again/again.go":      "package again\n\nimport (\n\t\"os\"\n\t\"os/exec\"\n)\n\n// Again runs the tests that match in a child process.\nfunc Again(match string) error {\n\tc := exec.Command(os.Args[0], \"-test.run=\"+match)\n\tc.Env = append(os.Environ(), \"CHILD=1\")\n\treturn c.Run()\n}\n",
		"libs/again/again_test.go": source("again", golden+helper+"\nfunc TestParent(t *testing.T) {\n\tif err := Again(\"Helper$\"); err != nil {\n\t\tt.Fatal(err)\n\t}\n}\n"+apart, embed, `"os"`),

		"libs/both/both.go":      "package both\n\nimport _ \"embed\"\n\n//go:embed golden.txt\nvar text string\n\nfunc Text() string { return text }\n",
		"libs/both/both_test.go": source("both", golden+wants("TestCode", "Text()")+wants("TestOwn", "golden")+apart, embed),

		"libs/own/own.go":      "package own\n\nfunc One() int { return 1 }\n",
		"libs/own/own_test.go": source("own", "\n//go:embed *.go\nvar sources embed.FS\n\nfunc TestNoPanic(t *testing.T) {\n\tfiles, _ := sources.ReadDir(\".\")\n\tfor _, file := range files {\n\t\tif body, _ := sources.ReadFile(file.Name()); strings.Contains(string(body), \"pan\"+\"ic(\") {\n\t\t\tt.Error(file.Name())\n\t\t}\n\t}\n}\n"+apart, `"embed"`, `"strings"`),

		"libs/gone/data/only.txt": "one\n",
		"libs/gone/gone.go":       "package gone\n",
		"libs/gone/gone_test.go":  source("gone", "\n//go:embed data\nvar data embed.FS\n\nfunc TestData(t *testing.T) { _ = data }\n"+apart, `"embed"`),

		"libs/pace/data/only.txt": "one\n",
		"libs/pace/pace.go":       "package pace\n",
		"libs/pace/pace_test.go":  source("pace", "\n//go:embed data\nvar data embed.FS\n\nfunc BenchmarkData(b *testing.B) { _ = data }\n"+apart, `"embed"`),
	})
	w := newRealWorkspace(t, files)
	base := w.git("rev-parse", "HEAD")
	recorded := w.record()
	before := w.results()
	// of names tests of the package libs/<name>.
	of := func(name string, tests ...string) []string {
		for at, test := range tests {
			tests[at] = "libs/" + name + " " + test
		}
		return tests
	}
	all := func(tests ...[]string) []string { return slices.Sorted(slices.Values(slices.Concat(tests...))) }
	readers := of("kit", "TestCopied", "TestDirect", "TestDot", "TestHelped", "TestOut", "TestSuite")
	changed := map[string]string{"libs/own/own.go": "package own\n\nfunc One() int { return 1 }\n\nfunc Two() int { panic(2) }\n"}
	for file := range files {
		if strings.HasSuffix(file, "/golden.txt") {
			changed[file] = "two!!\n"
		}
	}
	w.holds("the files changed, and a package's own source", changed, before, recorded, base,
		all(readers, of("till", "TestSize"), of("shown", "TestPrint"), of("plain", "TestPlain"), of("lent", "TestHeld", "TestKey", "TestPrint", "TestRead"), of("child", "TestParent"), of("again", "TestParent"),
			of("both", "TestCode", "TestOwn"), of("own", "TestNoPanic")),
		all(readers, of("till", "TestApart", "TestSize", "TestText"), of("shown", "TestApart", "TestPrint", "TestText"), of("plain", "TestApart", "TestPlain", "TestText"),
			of("lent", "TestApart", "TestHeld", "TestKey", "TestPrint", "TestRead", "TestText"), of("child", "TestApart", "TestHelper", "TestParent"), of("again", "TestApart", "TestHelper", "TestParent"),
			of("both", "TestCode", "TestOwn"), of("own", "TestNoPanic")))
	// Of libs/gone and libs/pace, which do not build now, go test names no test.
	w.holds("a package's own source came, and the only files of two patterns went", map[string]string{
		"libs/own/two.go": "package own\n\nfunc Two() int { panic(2) }\n", "libs/gone/data/only.txt": "", "libs/pace/data/only.txt": "",
	}, before, recorded, base, of("own", "TestNoPanic"), all(of("own", "TestNoPanic"), of("gone", "TestData"), of("pace", "TestApart")))
}

// A recording sees which files a test opens, but not that it looks for one that is
// not there. Here such a file comes: the first corpus file of a fuzz target, a text
// file that a test can do without, and a Go file in testdata. A test file of each
// package embeds the package's testdata, which one other test reads. The next map
// knows who opened the file. No map knows what a test opens since a landing after
// it changed the test: here a file that came with the landing and goes again, and
// one that was there before and changes.
func TestAFilePicksTheTestsWhoseRecordCannotSayThatTheyOpenIt(t *testing.T) {
	t.Parallel()
	// source is a test file that embeds the package's testdata, with a test that
	// reads the variable, and the code given.
	source := func(name, code string, paths ...string) string {
		text := "package " + name + "\n\nimport (\n"
		for _, path := range append(paths, "embed", "testing") {
			text += "\t\"" + path + "\"\n"
		}
		return text + ")\n\n//go:embed testdata\nvar data embed.FS\n\nfunc TestData(t *testing.T) { _ = data }\n" + code
	}
	// asks is a test that fails where the error of reading the file, and its text,
	// are as said, and one that does nothing.
	asks := func(file, are string) string {
		return "\nfunc TestMore(t *testing.T) {\n\tif body, err := os.ReadFile(\"testdata/" + file + "\"); err " + are + " {\n\t\tt.Fatal(string(body), err)\n\t}\n}\n\nfunc TestApart(t *testing.T) {}\n"
	}
	corpus := func(text string) map[string]string {
		return map[string]string{"libs/parse/testdata/fuzz/FuzzParse/first": "go test fuzz v1\nstring(\"" + text + "\")\n"}
	}
	files := reachedModule("")
	maps.Copy(files, map[string]string{
		"libs/parse/parse.go":      "package parse\n",
		"libs/parse/parse_test.go": source("parse", "\nfunc FuzzParse(f *testing.F) {\n\tf.Fuzz(func(t *testing.T, text string) {\n\t\tif text == \"two\" {\n\t\t\tt.Fatal(text)\n\t\t}\n\t})\n}\n"),
		"libs/text/text.go":        "package text\n",
		"libs/text/text_test.go":   source("text", asks("more.txt", "== nil"), "os"),
		"libs/code/code.go":        "package code\n",
		"libs/code/code_test.go":   source("code", asks("more.go", "== nil"), "os"),
	})
	for _, name := range []string{"parse", "text", "code"} {
		files["libs/"+name+"/testdata/kept.txt"] = "one\n"
	}
	w := newRealWorkspace(t, files)
	base := w.git("rev-parse", "HEAD")
	recorded := w.record()
	came := corpus("two")
	maps.Copy(came, map[string]string{"libs/text/testdata/more.txt": "two\n", "libs/code/testdata/more.go": "package more\n"})
	w.holds("the files came", came, w.results(), recorded, base,
		[]string{"libs/code TestMore", "libs/parse FuzzParse", "libs/text TestMore"},
		[]string{"libs/code TestApart", "libs/code TestData", "libs/code TestMore", "libs/parse FuzzParse", "libs/parse TestData", "libs/text TestApart", "libs/text TestData", "libs/text TestMore"})

	// Of libs/parse the plan picks both tests in any case, one for the file it
	// opened: a recording credits an open to each test that ran beside it.
	next, _ := w.land(corpus("one"), recorded)
	w.holds("a file changed that came with the landing before", corpus("two"), w.results(), next, w.git("rev-parse", "HEAD"),
		[]string{"libs/parse FuzzParse"}, []string{"libs/parse FuzzParse", "libs/parse TestData"})

	w.git("reset", "-q", "--hard", base)
	landed := w.commit(map[string]string{
		"libs/text/testdata/more.txt": "one\n",
		"libs/text/text_test.go":      source("text", asks("more.txt", "!= nil"), "os"),
		"libs/code/code_test.go":      source("code", asks("kept.txt", "== nil && string(body) == \"two\\n\""), "os"),
	})
	w.holds("files that tests open only since a landing", map[string]string{"libs/text/testdata/more.txt": "", "libs/code/testdata/kept.txt": "two\n"}, w.results(), recorded, landed,
		[]string{"libs/code TestMore", "libs/text TestMore"},
		[]string{"libs/code TestData", "libs/code TestMore", "libs/text TestData", "libs/text TestMore"})
}
