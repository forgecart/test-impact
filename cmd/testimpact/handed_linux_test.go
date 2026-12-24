// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

// The tests of a package ran beside one that opens a file, and each a second time,
// whole, while nobody opened it. A change of what the file holds runs of them those
// that open it in other runs: one that finds no copy of it that an earlier test
// left, one that asks another process of its own binary, and one that opens it
// through a link. One that asks for no more than whether the file is there runs where
// the file goes. The test that opens nothing runs only where one of these cannot be told
// from it.
func TestAChangedFilePicksEachTestThatItBreaksOfThoseThatWereHandedIt(t *testing.T) {
	t.Parallel()
	const dir = "libs/shop/"
	const rates, terms, link = dir + "rates.json", dir + "terms/v2.json", dir + "terms.json"
	// kept is where a test looks for a copy first, and test one that does.
	kept := func(name string) string { return "cache/" + name }
	test := func(name, got string) string {
		return "\nfunc " + name + "(t *testing.T) {\n\tif got := " + got + "; got != \"19\\n\" {\n\t\tt.Fatalf(\"%q\", got)\n\t}\n}\n"
	}
	files := reachedModule("")
	maps.Copy(files, map[string]string{
		".gitignore": "cache/\n",
		rates:        "19\n",
		terms:        "19\n",
		dir + "shop.go": `package shop

import (
	"os"
	"os/exec"
	"sync"
)

func text(name string) string {
	body, _ := os.ReadFile(name)
	return string(body)
}

func Rates() string { return text("rates.json") }

var (
	once sync.Once
	read string
)

func Once() string {
	once.Do(func() { read = Rates() })
	return read
}

func Kept(name string, fill func() string) string {
	if body, err := os.ReadFile(name); err == nil {
		return string(body)
	}
	return fill()
}

func Copied() string { return Kept("` + kept("copied") + `", Rates) }

func Asked() string {
	return Kept("` + kept("asked") + `", func() string {
		answer, _ := exec.Command(os.Args[0], "-test.run=^TestAnswers$").Output()
		return string(answer[:min(3, len(answer))])
	})
}

func Terms() string { return Kept("` + kept("terms") + `", func() string { return text("terms.json") }) }

func There() string {
	if _, err := os.Stat(string([]byte{114, 97, 116, 101, 115, 46, 106, 115, 111, 110})); err != nil {
		return ""
	}
	return "19\n"
}

func Plain() string { return "19" + "\n" }
`,
		dir + "shop_test.go": "package shop\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n" +
			test("TestReads", "Rates()") + test("TestOnce", "Once()") + test("TestCopied", "Copied()") + test("TestAsked", "Asked()") +
			test("TestReadsTerms", "text(\"terms/v2.json\")") + test("TestTerms", "Terms()") + test("TestThere", "There()") + test("TestPlain", "Plain()") +
			"\nfunc TestAnswers(t *testing.T) { os.Stdout.WriteString(Rates()) }\n",
	})
	w := newRealWorkspace(t, files)
	if err := os.Symlink("terms/v2.json", filepath.Join(w.root, filepath.FromSlash(link))); err != nil {
		t.Fatalf("link a file of the workspace: %v", err)
	}
	base := w.commit(nil)
	cache := filepath.Join(w.root, filepath.FromSlash(dir), "cache")
	fill := func() {
		if err := os.MkdirAll(cache, 0o700); err != nil {
			t.Fatalf("make the cache: %v", err)
		}
		for _, name := range []string{"copied", "asked", "terms"} {
			if err := os.WriteFile(filepath.Join(cache, name), []byte("19\n"), 0o600); err != nil {
				t.Fatalf("fill the cache: %v", err)
			}
		}
	}
	file := func(name string) string { return filepath.Join(w.dir, name) }
	record := func(out string) {
		fill()
		w.run("record", "-config", filepath.Join(w.root, reachedConfig), "-module", reachedLibs, "-jobs", "1", "-out", file(out))
	}
	record("first.json.gz")
	// As a recording leaves it that ran the tests side by side.
	first, problem := readMap(file("first.json.gz"))
	if first == nil {
		t.Fatalf("read the first map: %s", problem)
	}
	for i := range first.Tests {
		for _, opened := range []string{rates, terms} {
			if test := &first.Tests[i]; !slices.Contains(test.Read, opened) {
				test.Read, test.ReadBeside = append(test.Read, opened), append(test.ReadBeside, opened)
			}
		}
		slices.Sort(first.Tests[i].Read)
	}
	if err := writeMap(first, file("beside.json.gz"), io.Discard); err != nil {
		t.Fatalf("write the first map: %v", err)
	}
	record("second.json.gz")
	recorded := file("map.json.gz")
	w.run("merge", "-config", filepath.Join(w.root, reachedConfig), "-previous", file("beside.json.gz"), "-out", recorded, file("second.json.gz"))
	m, problem := readMap(recorded)
	if m == nil {
		t.Fatalf("read the map: %s", problem)
	}
	all := []string{"libs/shop TestAnswers", "libs/shop TestAsked", "libs/shop TestCopied", "libs/shop TestOnce", "libs/shop TestPlain", "libs/shop TestReads", "libs/shop TestReadsTerms", "libs/shop TestTerms", "libs/shop TestThere"}
	handed := map[string][]string{}
	for _, test := range m.Tests {
		handed[test.ID()] = test.Handed
	}
	opens := []string{"libs/shop TestAnswers", "libs/shop TestOnce", "libs/shop TestReads"}
	for _, name := range all {
		want := []string{rates, terms}
		switch {
		case slices.Contains(opens, name):
			want = []string{terms}
		case name == "libs/shop TestReadsTerms":
			want = []string{rates}
		}
		if !slices.Equal(handed[name], want) {
			t.Errorf("%s was handed %q, want %q", name, handed[name], want)
		}
	}
	// Each change meets a computer on which no test left anything.
	holds := func(name string, change map[string]string, breaks, picks []string) {
		t.Helper()
		fill()
		before := w.results()
		if err := os.RemoveAll(cache); err != nil {
			t.Fatalf("empty the cache: %v", err)
		}
		w.holds(name, change, before, recorded, base, breaks, picks)
	}
	broken := []string{"libs/shop TestAsked", "libs/shop TestCopied", "libs/shop TestOnce", "libs/shop TestReads"}
	holds("what the file holds", map[string]string{rates: "20\n"}, broken, append([]string{"libs/shop TestAnswers"}, broken...))
	holds("the file goes", map[string]string{rates: ""}, append(slices.Clone(broken), "libs/shop TestThere"), all)
	holds("a file that a link leads to", map[string]string{terms: "20\n"}, []string{"libs/shop TestReadsTerms", "libs/shop TestTerms"}, all)
}

// The links of a commit are those that it holds, and those of the working tree also the
// ones that no commit holds yet.
func TestTheLinksOfATreeAreThoseOfItsFiles(t *testing.T) {
	t.Parallel()
	w := newRealWorkspace(t, map[string]string{"a/b.txt": "b", "c.txt": "c"})
	link := func(file, to string) {
		if err := os.Symlink(to, filepath.Join(w.root, filepath.FromSlash(file))); err != nil {
			t.Fatalf("link a file of the workspace: %v", err)
		}
	}
	link("a/now.txt", "b.txt")
	link("a/repo", "..")
	link("now", "a")
	link("gone", "c.txt")
	link("out", "/etc/hosts")
	w.commit(nil)
	committed := map[string]string{"a/now.txt": "a/b.txt", "a/repo": ".", "now": "a", "gone": "c.txt"}
	if err := os.Remove(filepath.Join(w.root, "gone")); err != nil {
		t.Fatalf("remove a link: %v", err)
	}
	link("new", "a/b.txt")
	for head, want := range map[string]map[string]string{"HEAD": committed, "": {"a/now.txt": "a/b.txt", "a/repo": ".", "now": "a", "new": "a/b.txt"}} {
		tree := &trees{git: &git{ctx: t.Context(), root: w.root, programs: w.world.programs}, root: w.root, head: head}
		if links, ok := tree.Links(); !ok || !reflect.DeepEqual(links, want) {
			t.Errorf("the links of %q lead to %v (%v), want %v", head, links, ok, want)
		}
	}
	nowhere := &trees{git: &git{ctx: t.Context(), root: t.TempDir(), programs: w.world.programs}, head: "HEAD"}
	if links, ok := nowhere.Links(); ok {
		t.Errorf("the links of a folder that is no repository were listed: %v", links)
	}
}
