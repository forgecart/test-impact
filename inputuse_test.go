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
	// test is the test file of TestStale, where it is another one, and ran are
	// functions that TestStale executed beside F. opened is set where TestApart opened
	// the project file, whose record is not old, and elsewhere where it executed
	// libs/q/q.go Walk.
	test              string
	ran               []string
	opened, elsewhere bool
	// want is a part of the reason that TestStale runs for; "" where it does not run.
	want string
}

func TestATestWithAnOlderRecordRunsForANewInputWhereItsCodeMayOpenTheFile(t *testing.T) {
	t.Parallel()
	const (
		q      = "libs/q/q.go"
		walks  = "package q\n\nimport \"os\"\n\nfunc G() int { return Walk(\"..\") }\n\nfunc Walk(dir string) int {\n\te, _ := os.ReadDir(dir)\n\tb, _ := os.ReadFile(dir + \"/\" + e[0].Name())\n\treturn len(b)\n}\n"
		walked = "its code can come to libs/q/q.go Walk, which reads a folder (os.ReadDir), and to libs/q/q.go Walk, which may open a file"
		byQ    = "\t\"example.com/repo/libs/q\"\n"
		byOS   = "\t\"os\"\n"
		more   = "package p\n\nimport \"example.com/repo/libs/q\"\n\nfunc Both() int { return plain() + More() }\n\nfunc plain() int { return F() }\n\nfunc More() int { return q.G() }\n"
		unseen = "what its code can come to now is not known: "
	)
	// embeds is libs/q with a file, all, that G may use, and test a test file of
	// e2e/a whose tests are the declarations given.
	embeds := func(file, all, g string) map[string]string {
		return map[string]string{q: "package q\n\nimport (\n\t_ \"embed\"\n\t\"os\"\n)\n\n//go:embed " + file + "\nvar all string\n\nfunc G() int { " + g + " }\n\nfunc Walk(dir string) int { e, _ := os.ReadDir(dir); b, _ := os.ReadFile(e[0].Name()); return len(b) }\n", "libs/q/" + file: all}
	}
	test := func(imports, decls string) string {
		return "package a\n\nimport (\n" + imports + "\t\"example.com/repo/libs/p\"\n)\n\n" + decls
	}
	const (
		reads  = "e, _ := os.ReadDir(\".\"); b, _ := os.ReadFile(e[0].Name()); _ = b"
		stale  = "func TestStale(t *testing.T) { p.F(); " + reads + " }\n"
		opened = "libs/q/q.go G, which may open a file"
	)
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
		{name: "it puts something into the middle of the name", imports: "\t\"fmt\"\n" + byOS, f: "b, _ := os.ReadFile(fmt.Sprintf(\"../e2e/project%s.json\", \"\")); return len(b)", want: "its code can come to libs/p/p.go F and libs/p/p.go F, which may make its name of \"../e2e/project%s.json\" and \"../e2e/project%s.json\""},
		{name: "it puts something into the middle of another name", imports: "\t\"fmt\"\n" + byOS, f: "b, _ := os.ReadFile(fmt.Sprintf(\"../e2e/profile%s.json\", \"\")); return len(b)"},
		{name: "it reads a folder", imports: byOS, f: "e, _ := os.ReadDir(\"..\"); b, _ := os.ReadFile(e[0].Name()); return len(b)", want: "its code can come to libs/p/p.go F, which reads a folder (os.ReadDir), and to libs/p/p.go F, which may open a file"},
		{name: "it reads the names of a folder alone", imports: byOS, f: "e, _ := os.ReadDir(\"..\"); return len(e)"},
		{name: "it asks how large the files of a folder are", imports: byOS, f: "e, _ := os.ReadDir(\"..\"); i, _ := e[0].Info(); return int(i.Size())", want: "its code can come to libs/p/p.go F, which reads a folder (os.ReadDir), and to libs/p/p.go F, which may ask how large a file is"},
		{name: "it takes a folder for a file system", imports: byOS, f: "_ = os.DirFS(\"..\"); return 2", want: "its code can come to libs/p/p.go F, which may come to files that it does not name (os.DirFS)"},
		{name: "it reads a folder by a name without its package", imports: "\t. \"os\"\n", f: "e, _ := ReadDir(\"..\"); b, _ := ReadFile(e[0].Name()); return len(b)", want: "(os.ReadDir)"},
		{name: "it reads a folder that is open", imports: byOS, f: "d, _ := os.Open(\"..\"); e, _ := d.Readdirnames(-1); return len(e)", want: "its code can come to libs/p/p.go F, which reads a folder that is open, and to libs/p/p.go F, which may open a folder"},
		{name: "it asks a value for a folder, and opens none", f: "var in interface{ ReadDir(string) []string }; return len(in.ReadDir(\"..\"))"},
		{name: "it starts a program", imports: "\t\"os/exec\"\n", f: "return len(exec.Command(\"git\", \"ls-files\").Args)", want: "(os/exec.Command)"},
		{name: "it asks a library from outside for files", imports: "\t\"golang.org/x/tools/go/packages\"\n", f: "l, _ := packages.Load(nil); return len(l)", want: "(golang.org/x/tools/go/packages.Load)"},
		{name: "it names a file whose text holds the name", stood: map[string]string{"e2e/list.txt": "e2e/project.json\n"}, imports: byOS, f: "b, _ := os.ReadFile(\"../../e2e/list.txt\"); return len(b)", want: "its code can come to libs/p/p.go F, which may name e2e/list.txt, whose text holds its name, and to libs/p/p.go F, which may open a file"},
		{name: "it names a file whose text does not", stood: map[string]string{"e2e/list.txt": "e2e/main.go\n"}, imports: byOS, f: "b, _ := os.ReadFile(\"../../e2e/list.txt\"); return len(b)"},
		{name: "a function that reads a folder and that it ran before, for a flag may hand it another", stood: map[string]string{q: walks, "libs/p/more.go": more}, f: "return 2", test: test("", "func TestStale(t *testing.T) { p.Both() }\n"), ran: []string{"libs/p/more.go#Both", "libs/p/more.go#plain", "libs/p/more.go#More", q + "#G", q + "#Walk"}, want: walked},
		{name: "a flag two calls away leads the test to a function that reads a folder", stood: map[string]string{q: walks, "libs/p/more.go": "package p\n\nfunc Ready() bool { return on() }\n\nfunc on() bool { return F() == 2 }\n"}, f: "return 2", test: test(byQ, "func TestStale(t *testing.T) {\n\tif p.Ready() {\n\t\tq.Walk(\"..\")\n\t}\n}\n"), ran: []string{"libs/p/more.go#Ready", "libs/p/more.go#on"}, elsewhere: true, want: walked},
		{name: "a function that reads a folder, which the landing calls", stood: map[string]string{q: walks}, imports: byQ, f: "return q.G()", want: walked},
		{name: "a function that reads a folder since the landing", stood: text("func G() int { return 1 }"), landed: map[string]string{q: walks}, imports: byQ, f: "return q.G()", ran: []string{q + "#G"}, want: walked},
		{name: "the test reads the folder of its package", f: "return 2", test: test(byOS, stale)},
		{name: "the test reads a folder above the tree", f: "return 2", test: test(byOS, "func TestStale(t *testing.T) { p.F(); "+strings.Replace(reads, "\".\"", "\"../../..\"", 1)+" }\n"), want: "its code can come to e2e/a/a_test.go TestStale, which reads a folder (os.ReadDir)"},
		{name: "the test moves, and reads the folder it is in", f: "return 2", test: test(byOS, strings.Replace(stale, "p.F(); ", "p.F(); t.Chdir(\"..\"); ", 1)), want: "its code can come to e2e/a/a_test.go TestStale, which reads a folder (os.ReadDir)"},
		{name: "TestMain moves, and the test reads the folder it is in", f: "return 2", test: test(byOS, "func TestMain(m *testing.M) { os.Chdir(\"..\"); os.Exit(m.Run()) }\n\n"+stale), want: "its code can come to e2e/a/a_test.go TestStale, which reads a folder (os.ReadDir)"},
		{name: "the test moves, and takes the folder it is in for a file system", f: "return 2", test: test(byOS, "func TestStale(t *testing.T) { p.F(); t.Chdir(\"..\"); _ = os.DirFS(\".\") }\n"), want: "its code can come to e2e/a/a_test.go TestStale, which may come to files that it does not name (os.DirFS)"},
		{name: "an embedded text names the folder", stood: embeds("dir.txt", "testdata\n", "return Walk(all)"), landed: map[string]string{"libs/q/dir.txt": "..\n"}, test: test(byQ, "func TestStale(t *testing.T) { q.G() }\n"), f: "return 2", ran: []string{q + "#G", q + "#Walk"}, want: "its code can come to libs/q/q.go Walk, which reads a folder (os.ReadDir)"},
		{name: "an embedded list names the file", stood: embeds("list.txt", "other\n", "b, _ := os.ReadFile(all); return len(b)"), landed: map[string]string{"libs/q/list.txt": "other project.json\n"}, test: test(byQ, "func TestStale(t *testing.T) { q.G() }\n"), f: "return 2", ran: []string{q + "#G"}, want: "its code can come to libs/q/q.go all, which embeds a file whose text names project.json, and to " + opened},
		{name: "an embedded list names a file whose text holds the name", stood: map[string]string{"e2e/more.txt": "project.json\n"}, landed: embeds("list.txt", "e2e/more.txt\n", "b, _ := os.ReadFile(all); return len(b)"), imports: byQ, f: "return q.G()", want: "its code can come to libs/q/q.go all, which embeds a file that names e2e/more.txt, whose text holds its name, and to " + opened},
		{name: "an embedded text names the file, and nothing opens one", stood: embeds("words.txt", "Mend project.json.\n", "return len(all)"), imports: byQ, f: "return q.G()"},
		{name: "the file itself is embedded", stood: map[string]string{"e2e/e2e.go": "package e2e\n\nimport _ \"embed\"\n\n//go:embed project.json\nvar project string\n\nfunc Len() int { return len(project) }\n"}, imports: "\t\"example.com/repo/e2e\"\n", f: "return e2e.Len()", want: "its code can come to e2e/e2e.go project, which embeds project.json"},
		{name: "the test starts its own binary, whose other test opens the file", imports: byOS, f: "b, _ := os.ReadFile(\"../e2e/project.json\"); return len(b)", test: test("\t\"os\"\n\t\"os/exec\"\n", "func TestStale(t *testing.T) { exec.Command(os.Args[0], \"-test.run=^TestHelper$\").Run() }\n\nfunc TestHelper(t *testing.T) { p.F() }\n"), want: "its code can come to e2e/a/a_test.go TestStale, which may come to files that it does not name (os/exec.Command)"},
		{name: "start code of a package that it links opens the file", landed: text("import \"os\"\n\nfunc init() { b, _ := os.ReadFile(\"../../e2e/project.json\"); os.Setenv(\"TEXT\", string(b)) }"), f: "return 2", want: "every run of its binary starts with libs/q/q.go init, which names project.json"},
		{name: "start code calls what opens the file, by a name that a constant holds", landed: text("import \"os\"\n\nconst name = \"../../e2e/project.json\"\n\nvar _ = ask(name)\n\nfunc ask(file string) bool { _, err := os.ReadFile(file); return err == nil }"), f: "return 2", want: "every run of its binary starts with libs/q/q.go name, which names project.json"},
		{name: "start code calls a function that a variable holds", landed: text("import \"os\"\n\nvar ask = func() bool { return read(\"..\") > 0 }\n\nfunc init() { ask() }\n\nfunc read(dir string) int { e, _ := os.ReadDir(dir); b, _ := os.ReadFile(e[0].Name()); return len(b) }"), f: "return 2", want: "every run of its binary starts with libs/q/q.go read, which reads a folder (os.ReadDir), and to libs/q/q.go read, which may open a file"},
		{name: "start code puts away what opens the file, and the test does not come to it", landed: text("import \"os\"\n\nvar all []func() int\n\nfunc init() { all = append(all, read) }\n\nfunc read() int { b, _ := os.ReadFile(\"../../e2e/project.json\"); return len(b) }\n\nfunc Run() int { return all[0]() }"), f: "return 2"},
		{name: "start code puts away what opens the file, and the landing comes to it", landed: text("import \"os\"\n\nvar all []func() int\n\nfunc init() { all = append(all, read) }\n\nfunc read() int { b, _ := os.ReadFile(\"../../e2e/project.json\"); return len(b) }\n\nfunc Run() int { return all[0]() }"), imports: byQ, f: "return q.Run()", want: "its code can come to libs/q/q.go read, which names project.json"},
		{name: "start code holds a part of the name, and the test another", stood: text("import \"strings\"\n\nvar Kind = strings.ToUpper(\"pr\")"), imports: "\t\"fmt\"\n", f: "return len(fmt.Sprintf(\"%d.json\", 1))"},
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
			if c.test != "" {
				trees.old["e2e/a/a_test.go"], trees.updated["e2e/a/a_test.go"] = c.test, c.test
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
				apart = append(apart, q+"#Walk")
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
