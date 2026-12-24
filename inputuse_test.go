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

// The cases of this file are a project file with one more input, and TestStale
// (staleFixture), whose record is older than the code it runs: libs/p/p.go F. It
// runs where that code may open the file.

// inputCase is the code of a case.
type inputCase struct {
	name string
	// stood are files of both trees, and landed files as a landing made them; f is
	// what F does since, and imports what its file imports.
	stood, landed map[string]string
	imports, f    string
	// ran are functions that TestStale executed beside F, elsewhere is set where
	// TestApart executed libs/q/q.go G, and opened is set where
	// it opened the project file, by the record of a test that is not old.
	ran               []string
	elsewhere, opened bool
	// want is a part of the reason that TestStale runs for; "" where it does not run.
	want string
}

func TestATestWithAnOlderRecordRunsForANewInputWhereItsCodeMayOpenTheFile(t *testing.T) {
	t.Parallel()
	const (
		q      = "libs/q/q.go"
		walks  = "package q\n\nimport \"os\"\n\nfunc G() int { e, _ := os.ReadDir(\"..\"); return len(e) }\n"
		byQ    = "\t\"example.com/repo/libs/q\"\n"
		byOS   = "\t\"os\"\n"
		more   = "package p\n\nimport \"example.com/repo/libs/q\"\n\nfunc Both() int { return plain() + More() }\n\nfunc plain() int { return F() }\n\nfunc More() int { return q.G() }\n"
		unseen = "what its code can come to now is not known: "
	)
	handed := func(dir string) string {
		return "package q\n\nimport \"os\"\n\nfunc G() int { return walk(At()) }\n\nfunc At() string { return \"" + dir + "\" }\n\nfunc walk(dir string) int { e, _ := os.ReadDir(dir); return len(e) }\n"
	}
	text := func(decl string) map[string]string { return map[string]string{q: "package q\n\n" + decl + "\n"} }
	for _, c := range []inputCase{
		{name: "it opens nothing", f: "return 2"},
		{name: "it opens another file", imports: byOS, f: "b, _ := os.ReadFile(\"../a.json\"); return len(b)"},
		{name: "it names the file", imports: byOS, f: "b, _ := os.ReadFile(\"../e2e/project.json\"); return len(b)", want: "its code can come to libs/p/p.go F, which names project.json"},
		{name: "it names a constant that holds the name", stood: text("const Name = \"project.json\""), imports: byQ, f: "return len(q.Name)", want: "its code can come to libs/q/q.go Name, which names project.json"},
		{name: "a constant that nothing it comes to names holds the name", stood: text("const Name = \"project.json\"\n\nfunc G() int { return 1 }"), imports: byQ, f: "return q.G()"},
		{name: "it makes the name of two texts", stood: text("const Name = \"project\""), imports: "\t\"fmt\"\n" + byOS + byQ, f: "b, _ := os.ReadFile(fmt.Sprintf(\"../%s.json\", q.Name)); return len(b)", want: "its code can come to libs/q/q.go Name and libs/p/p.go F, which may make its name of \"project\" and \"../%s.json\""},
		{name: "it makes the name by an addition", stood: text("const Name = \"../e2e/proj\""), imports: byOS + byQ, f: "b, _ := os.ReadFile(q.Name + \"ect\" + \".json\"); return len(b)", want: "which may make its name of"},
		{name: "it holds the end of the name alone", imports: "\t\"fmt\"\n", f: "return len(fmt.Sprintf(\"%d.json\", 1))"},
		{name: "it reads a folder", imports: byOS, f: "e, _ := os.ReadDir(\"..\"); return len(e)", want: "its code can come to libs/p/p.go F, which may come to files that it does not name (os.ReadDir)"},
		{name: "it reads a folder by a name without its package", imports: "\t. \"os\"\n", f: "e, _ := ReadDir(\"..\"); return len(e)", want: "(os.ReadDir)"},
		{name: "it reads a folder that is open", imports: byOS, f: "d, _ := os.Open(\"..\"); e, _ := d.Readdirnames(-1); return len(e)", want: "reads a folder (Readdirnames)"},
		{name: "it starts a program", imports: "\t\"os/exec\"\n", f: "return len(exec.Command(\"git\", \"ls-files\").Args)", want: "(os/exec.Command)"},
		{name: "it asks a library from outside for files", imports: "\t\"golang.org/x/tools/go/packages\"\n", f: "l, _ := packages.Load(nil); return len(l)", want: "(golang.org/x/tools/go/packages.Load)"},
		{name: "it names a file whose text holds the name", stood: map[string]string{"e2e/list.txt": "e2e/project.json\n"}, imports: byOS, f: "b, _ := os.ReadFile(\"../../e2e/list.txt\"); return len(b)", want: "which may name e2e/list.txt, whose text holds its name"},
		{name: "it names a file whose text does not", stood: map[string]string{"e2e/list.txt": "e2e/main.go\n"}, imports: byOS, f: "b, _ := os.ReadFile(\"../../e2e/list.txt\"); return len(b)"},
		{name: "a function that reads a folder and that it ran before", stood: map[string]string{q: walks, "libs/p/more.go": more}, f: "return 2", ran: []string{"libs/p/more.go#Both", "libs/p/more.go#plain", "libs/p/more.go#More", q + "#G"}},
		{name: "a function that reads a folder, which the landing calls", stood: map[string]string{q: walks}, imports: byQ, f: "return q.G()", elsewhere: true, want: "which is not as it was when the map was recorded, or names what is not, and can come to libs/q/q.go G, which may come to files"},
		{
			name: "a function that reads the folder that it is handed, which a landing changed", f: "return 2",
			stood: map[string]string{q: handed("testdata"), "libs/p/more.go": more}, landed: map[string]string{q: handed("..")},
			ran:  []string{q + "#G", q + "#At", q + "#walk"},
			want: "its code can come to libs/q/q.go G, which is not as it was when the map was recorded, or names what is not, and can come to libs/q/q.go walk",
		},
		{name: "a function that reads a folder, and that no test ran", stood: map[string]string{q: walks}, imports: byQ, f: "return q.G()", want: "its code can come to libs/q/q.go G, which may come to files"},
		{name: "a function that reads a folder since the landing", stood: text("func G() int { return 1 }"), landed: map[string]string{q: walks}, imports: byQ, f: "return q.G()", ran: []string{q + "#G"}, want: "its code can come to libs/q/q.go G, which may come to files"},
		{name: "its code does not parse", stood: map[string]string{"libs/p/more.go": "package p\n\nfunc {\n"}, f: "return 2", want: unseen + "libs/p/more.go does not parse"},
		{name: "a test whose code does not say so opened the file", f: "return 2", opened: true, want: unseen + "the record of e2e/b TestApart says that it opened the file, and no text of its code does"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := staleFixture(t, nil, nil)
			trees := in.Source.(source)
			for _, tree := range []map[string]string{trees.old, trees.updated} {
				tree["e2e/project.json"] = projectText
				tree["e2e/a/a_test.go"] = "package a\n\nimport (\n\t\"example.com/repo/libs/p\"\n\t\"example.com/repo/libs/q\"\n)\n\nfunc TestOld(t *testing.T) { q.G() }\n\nfunc TestStale(t *testing.T) { p.F() }\n"
				tree["e2e/b/b_test.go"] = "package b\n\nimport \"example.com/repo/libs/z\"\n\nfunc TestApart(t *testing.T) { z.Z() }\n"
				maps.Copy(tree, c.stood)
			}
			if c.stood["libs/p/more.go"] == more {
				// The test calls it.
				for _, tree := range []map[string]string{trees.old, trees.updated} {
					tree["e2e/a/a_test.go"] = strings.Replace(tree["e2e/a/a_test.go"], "p.F() }", "p.Both() }", 1)
				}
			}
			maps.Copy(trees.updated, c.landed)
			for file := range c.landed {
				in.Since = append(in.Since, testimpact.Change{Path: file, Status: 'M'})
			}
			imports := ""
			if c.imports != "" {
				imports = "import (\n" + c.imports + ")\n\n"
			}
			trees.updated["libs/p/p.go"] = "package p\n\n" + imports + "func F() int { " + c.f + " }\n"
			trees.updated["e2e/project.json"] = edit(t, projectText, `"{workspaceRoot}/schemas/a.json"`, `"{workspaceRoot}/schemas/b.json"`)
			in.Changes = []testimpact.Change{{Path: "e2e/project.json", Status: 'M'}}
			apart := []string{"libs/z/z.go#Z"}
			if c.elsewhere {
				apart = append(apart, q+"#G")
			}
			tests := []testimpact.Recorded{
				passedTest("e2e/a", "TestStale", 10, append([]string{"libs/p/p.go#F"}, c.ran...)),
				passedTest("e2e/b", "TestApart", 10, apart),
			}
			in.Map = testimpact.Build("c0", "e2e", []string{q + "#G"}, tests, in.Map.Packages)
			if c.opened {
				at := slices.IndexFunc(in.Map.Tests, func(test testimpact.Test) bool { return test.Name == "TestApart" })
				in.Map.Tests[at].Read = []string{"e2e/project.json"}
			}
			in.Tests = map[string][]string{"e2e/a": {"TestStale"}, "e2e/b": {"TestApart"}}
			for _, level := range []string{"", "came"} {
				in.Levels = testimpact.Levels{Stale: level}
				plan := selectPlan(t, in)
				got := strings.Join(reasonsByTest(plan)["e2e/a TestStale"], "; ")
				if plan.Mode == testimpact.ModeFull || (got == "") != (c.want == "") || !strings.Contains(got, c.want) {
					t.Errorf("stale=%q: mode %q (%q), TestStale runs for %q, want %q", level, plan.Mode, plan.Full, got, c.want)
				}
			}
		})
	}
}
