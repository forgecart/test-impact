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

// The cases of this file are a method or a field that changed, came or
// went: it reaches the code that may read it on a value, by its name alone,
// and not the code that names another package's declaration of that name.

// memberTree is a workspace in which libs/queue/fast.go declares the type
// Fast, whose method Jobs is the one the cases change:
//
//	libs/queue   the package of Fast, and of Slow, which has a method Jobs too
//	libs/jobs    another package, which declares a type Jobs and a function New
//	libs/desk    a package that builds with both, in the file the case gives
//
// e2e/x TestDesk executed libs/desk's Read and the methods Read calls,
// e2e/x TestOther nothing of these.
func memberTree(desk, fast string, more map[string]string) map[string]string {
	tree := map[string]string{
		"libs/queue/fast.go":  fast,
		"libs/queue/queue.go": "package queue\n\ntype Lister interface{ Jobs() int }\n\ntype Slow struct{}\n\nfunc (Slow) Jobs() int { return 2 }\n",
		"libs/jobs/jobs.go":   "package jobs\n\ntype Jobs struct{ N int }\n\nfunc New() Jobs { return Jobs{} }\n",
		"libs/desk/desk.go":   desk,
		"e2e/x/x_test.go":     "package x\n\nimport \"testing\"\n\nfunc TestDesk(t *testing.T) {}\n\nfunc TestOther(t *testing.T) {}\n",
	}
	maps.Copy(tree, more)
	return tree
}

const (
	fastWith    = "package queue\n\ntype Fast struct{}\n\nfunc (Fast) Jobs() int { return 1 }\n"
	fastWithout = "package queue\n\ntype Fast struct{}\n"
	fastSigned  = "package queue\n\ntype Fast struct{}\n\nfunc (Fast) Jobs() int64 { return 1 }\n"
)

// memberPicks selects over memberTree for a change of libs/queue/fast.go
// from fastWith to updated.
func memberPicks(t *testing.T, desk, updated string, more map[string]string) ([]string, map[string]string) {
	t.Helper()
	return treePicks(t, memberTree(desk, fastWith, more), memberTree(desk, updated, more))
}

// treePicks selects over two trees like memberTree for the change of the
// files that differ between them.
func treePicks(t *testing.T, old, updated map[string]string) ([]string, map[string]string) {
	t.Helper()
	return partPicks(t, partSource{source: source{old: old, updated: updated}})
}

// partSource is a source that leaves a file of the tree under test out of
// what it lists, or cannot read one; neither where the two are "".
type partSource struct {
	source
	unlisted, unread string
}

func (s partSource) GoFiles(dir string) []string {
	return slices.DeleteFunc(s.source.GoFiles(dir), func(file string) bool { return file == s.unlisted })
}

func (s partSource) New(file string) []byte {
	if file == s.unread {
		return nil
	}
	return s.source.New(file)
}

// partPicks is treePicks over the trees of a source.
func partPicks(t *testing.T, src partSource) ([]string, map[string]string) {
	t.Helper()
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/x", Name: "TestDesk", Passed: true}, Funcs: []string{"libs/desk/desk.go#Read", "libs/desk/desk.go#box.read", "libs/desk/desk.go#desk.jobs", "libs/desk/desk.go#lister.read"}},
		{Test: testimpact.Test{Package: "e2e/x", Name: "TestOther", Passed: true}, Funcs: []string{"libs/jobs/jobs.go#New"}},
	}, map[string]testimpact.Package{
		"e2e/x":      {Imports: []string{"libs/desk"}},
		"libs/desk":  {Imports: []string{"libs/queue", "libs/jobs"}},
		"libs/queue": {},
		"libs/jobs":  {},
	})
	var changes []testimpact.Change
	for file, body := range src.updated {
		if was, had := src.old[file]; !had {
			changes = append(changes, testimpact.Change{Path: file, Status: 'A'})
		} else if was != body {
			changes = append(changes, testimpact.Change{Path: file, Status: 'M'})
		}
	}
	for file := range src.old {
		if _, has := src.updated[file]; !has {
			changes = append(changes, testimpact.Change{Path: file, Status: 'D'})
		}
	}
	plan := selectPlan(t, testimpact.Input{
		Config:  fixtureConfig(t),
		Map:     m,
		Tests:   map[string][]string{"e2e/x": {"TestDesk", "TestOther"}},
		Source:  src,
		Changes: changes,
	})
	if plan.Mode == testimpact.ModeFull {
		t.Fatalf("the plan runs every test: %q", plan.Full)
	}
	return picked(plan)
}

// A selector on the name of an import names a declaration of that package:
// jobs.Jobs is a type of libs/jobs, whatever became of the method Jobs of a
// type of libs/queue.
func TestASelectorOnAnImportIsNoUseOfAMember(t *testing.T) {
	t.Parallel()
	const named, unnamed = "import jobs \"example.com/repo/libs/jobs\"", "import \"example.com/repo/libs/jobs\""
	cases := []struct {
		name string
		desk string
		more map[string]string
	}{
		{"a type of an import the file names", "package desk\n\n" + named + "\n\nfunc Read() int { return jobs.Jobs{}.N }\n", nil},
		{"a type of an import that has its path's name", "package desk\n\n" + unnamed + "\n\nfunc Read() int { return jobs.Jobs{}.N }\n", nil},
		{
			"a type of an import whose package clause is not its path's name", "package desk\n\nimport \"example.com/repo/libs/work-jobs\"\n\nfunc Read() int { return work.Jobs(1) }\n",
			map[string]string{"libs/work-jobs/work.go": "package work\n\nfunc Jobs(n int) int { return n }\n"},
		},
		{"a type of an import of another module", "package desk\n\nimport \"example.org/lib/jobs/v2\"\n\nfunc Read() int { return jobs.Jobs(1) }\n", nil},
		{"a parameter's type", "package desk\n\n" + named + "\n\nfunc Read(all jobs.Jobs) int { return all.N }\n", nil},
		{"a function literal's result", "package desk\n\n" + named + "\n\nfunc Read() int { return func() jobs.Jobs { return jobs.New() }().N }\n", nil},
		{"a field that has the import's name, beside its type", "package desk\n\n" + named + "\n\ntype desk struct{ jobs jobs.Jobs }\n\nfunc Read() int { return desk{jobs: jobs.Jobs{}}.jobs.N }\n", nil},
		{"a method that has the import's name", "package desk\n\n" + named + "\n\ntype desk struct{}\n\nfunc (desk) jobs(v jobs.Jobs) int { return v.N }\n\nfunc Read() int { return desk{}.jobs(jobs.Jobs{}) }\n", nil},
		{"an interface's method that has it", "package desk\n\n" + named + "\n\ntype source interface{ jobs() jobs.Jobs }\n\nfunc Read(s source) int { return s.jobs().N }\n", nil},
		{"an import that has the type's name", "package desk\n\nimport Fast \"example.com/repo/libs/jobs\"\n\nfunc Read() int { return Fast.Jobs{}.N }\n", nil},
		{"a type that holds one", "package desk\n\n" + named + "\n\ntype held []jobs.Jobs\n\nfunc Read() int { return len(held{}) }\n", nil},
		{"a variable that holds one", "package desk\n\n" + named + "\n\nvar held = jobs.Jobs{N: 1}\n\nfunc Read() int { return held.N }\n", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			for change, updated := range map[string]string{"went": fastWithout, "changed its signature": fastSigned} {
				if got, reasons := memberPicks(t, c.desk, updated, c.more); len(got) > 0 {
					t.Errorf("the method %s: picked %q (%q), want no test: no code reads a method Jobs", change, got, reasons)
				}
			}
		})
	}
}

// Whatever may read the member on a value is a use of it, where an import
// of the file has the name of the operand too.
func TestAMemberIsFollowedToWhateverMayReadIt(t *testing.T) {
	t.Parallel()
	const head = "package desk\n\nimport (\n\t\"example.com/repo/libs/queue\"\n\n\tjobs \"example.com/repo/libs/jobs\"\n)\n\nvar _ = jobs.Jobs{}\n\n"
	cases := []struct {
		name string
		desk string
		more map[string]string
	}{
		{"a call through an interface", head + "func Read(q queue.Lister) int { return q.Jobs() }\n", nil},
		{"a call of another type's method of that name", head + "func Read() int { return queue.Slow{}.Jobs() }\n", nil},
		{"a method value", head + "func Read(q queue.Lister) func() int { return q.Jobs }\n", nil},
		{"a method expression of an imported type", head + "func Read() func(queue.Slow) int { return queue.Slow.Jobs }\n", nil},
		{"a method a type gets by embedding", head + "type both struct{ queue.Lister }\n\nfunc Read(b both) int { return b.Jobs() }\n", nil},
		{"a field that holds a function", head + "type table struct{ Jobs func() int }\n\nfunc Read(t table) int { return t.Jobs() }\n", nil},
		{"a key of a literal", head + "type table struct{ Jobs int }\n\nfunc Read() int { return len([]table{{Jobs: 1}}) }\n", nil},
		{"a key of a literal, in a file that writes the name nowhere else", "package desk\n\nimport \"example.com/repo/libs/queue\"\n\nvar _ = queue.Slow{}\n\ntype table struct{ Jobs int }\n\nfunc Read() int { return len([]table{{Jobs: 1}}) }\n", nil},
		{"a type parameter's method", head + "func Read[Q queue.Lister](q Q) int { return q.Jobs() }\n", nil},
		{"an assertion to an interface that has it", head + "func Read(v any) int { return v.(interface{ Jobs() int }).Jobs() }\n", nil},
		{"a variable of another package", head + "func Read() int { return queue.Default.Jobs() }\n", map[string]string{"libs/queue/default.go": "package queue\n\nvar Default Lister = Slow{}\n"}},
		{"a parameter that has the import's name", head + "func Read(jobs queue.Lister) int { return jobs.Jobs() }\n", nil},
		{"a receiver that has it", head + "type lister struct{ queue.Slow }\n\nfunc (jobs lister) read() int { return jobs.Jobs() }\n\nfunc Read() int { return lister{}.read() }\n", nil},
		{"a named result that has it", head + "func Read() (jobs queue.Slow) { _ = jobs.Jobs(); return }\n", nil},
		{"a variable that has it", head + "func Read() int { jobs := queue.Slow{}; return jobs.Jobs() }\n", nil},
		{"a declared variable that has it", head + "func Read() int { var jobs queue.Slow; return jobs.Jobs() }\n", nil},
		{"a range variable that has it", head + "func Read(all []queue.Slow) (n int) { for _, jobs := range all { n += jobs.Jobs() }; return n }\n", nil},
		{"a range key that has it", head + "func Read(all map[queue.Slow]bool) (n int) { for jobs := range all { n += jobs.Jobs() }; return n }\n", nil},
		{"a type switch's variable that has it", head + "func Read(v any) int { switch jobs := v.(type) { case queue.Lister: return jobs.Jobs() }; return 0 }\n", nil},
		{"a variable of an if that has it", head + "func Read(v any) int { if jobs, ok := v.(queue.Lister); ok { return jobs.Jobs() }; return 0 }\n", nil},
		{"a variable a select receives that has it", head + "func Read(c chan queue.Slow) int { select { case jobs := <-c: return jobs.Jobs() } }\n", nil},
		{"a parameter of a function literal that has it", head + "func Read() int { return func(jobs queue.Slow) int { return jobs.Jobs() }(queue.Slow{}) }\n", nil},
		{"a parameter of a function literal in the operand of a selector", head + "type box struct{ f func(queue.Slow) int }\n\nfunc (b box) read() int { return b.f(queue.Slow{}) }\n\nfunc Read() int { return box{func(jobs queue.Slow) int { return jobs.Jobs() }}.read() }\n", nil},
		{"a parameter of a function literal by a key", head + "type box struct{ f func(queue.Slow) int }\n\nfunc Read() box { return box{f: func(jobs queue.Slow) int { return jobs.Jobs() }} }\n", nil},
		{"a parameter of a function literal in a key", head + "func Read() map[int]bool { return map[int]bool{func(jobs queue.Slow) int { return jobs.Jobs() }(queue.Slow{}): true} }\n", nil},
		{"a name no file declares, as one of generated code no commit holds", "package desk\n\nfunc Read() int { return jobs.Jobs() }\n", nil},
		{"a type parameter that has it, in a method expression", head + "func Read[jobs queue.Lister](v jobs) int { return jobs.Jobs(v) }\n", nil},
		{"a receiver's type parameter that has it", head + "type box[T queue.Lister] struct{ v T }\n\nfunc (b box[jobs]) read() int { return jobs.Jobs(b.v) }\n\nfunc Read() int { return box[queue.Slow]{}.read() }\n", nil},
		{"a local type that has it, in a method expression", head + "func Read() int { type jobs struct{ queue.Slow }; return jobs.Jobs(jobs{}) }\n", nil},
		{"a local constant that has it", head + "type count int\n\nfunc (count) Jobs() int { return 1 }\n\nfunc Read() int { const jobs = count(1); return jobs.Jobs() }\n", nil},
		{
			"a variable of generated code no commit holds, that has the path's name of an import whose package has another",
			"package desk\n\nimport \"example.com/repo/libs/crew/jobs\"\n\nfunc Read() int { crew.Start(); return jobs.Jobs() }\n",
			map[string]string{"libs/crew/jobs/crew.go": "package crew\n\nfunc Start() {}\n"},
		},
		{
			"a variable of the package that has the path's name of another module's package, which has another",
			"package desk\n\nimport \"example.org/crew/jobs\"\n\nfunc Read() int { crew.Start(); return jobs.Jobs() }\n",
			map[string]string{"libs/desk/own.go": "package desk\n\nimport \"example.com/repo/libs/queue\"\n\nvar jobs queue.Lister = queue.Slow{}\n"},
		},
		{
			"a variable a dot import brings, that has the path's name of another module's package, which has another",
			"package desk\n\nimport (\n\t\"example.org/crew/Jobber\"\n\n\t. \"example.com/repo/libs/queue\"\n)\n\nfunc Read() int { crew.Start(); return Jobber.Jobs() }\n",
			map[string]string{"libs/queue/jobber.go": "package queue\n\nvar Jobber Lister = Slow{}\n"},
		},
		{
			"a name a file that does not parse may declare",
			"package desk\n\nimport \"example.org/crew/jobs\"\n\nfunc Read() int { crew.Start(); return jobs.Jobs() }\n",
			map[string]string{"libs/desk/own.go": "package desk\n\nvar jobs = {\n"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, reasons := memberPicks(t, c.desk, fastWithout, c.more)
			if !slices.Contains(got, "TestDesk") {
				t.Fatalf("picked %q, want TestDesk: it executed Read, which may read the method on a value", got)
			}
			if !strings.Contains(reasons["TestDesk"], "Jobs") {
				t.Errorf("reason %q, want one that names Jobs", reasons["TestDesk"])
			}
		})
	}
}

// deskReads are functions of libs/desk that may read a member Jobs on a
// value, but on none that code which stayed can have made of the type Fast.
var deskReads = map[string]string{
	"a call through an interface":   "import \"example.com/repo/libs/queue\"\n\nfunc Read(q queue.Lister) int { return q.Jobs() }\n",
	"another type's method":         "import \"example.com/repo/libs/queue\"\n\nfunc Read() int { return queue.Slow{}.Jobs() }\n",
	"a field that has the name":     "import \"example.com/repo/libs/queue\"\n\ntype config struct{ Jobs *queue.Slow }\n\nfunc Read(c config) bool { return c.Jobs == nil }\n",
	"a literal's key that has it":   "type table struct{ Jobs int }\n\nfunc Read() table { return table{Jobs: 1} }\n",
	"a method value of an operand":  "import \"example.com/repo/libs/queue\"\n\nfunc Read(q queue.Lister) func() int { return q.Jobs }\n",
	"an assertion to its interface": "func Read(v any) bool { _, ok := v.(interface{ Jobs() int }); return ok }\n",
}

// A method, or a field, that went with its type is followed to no code that
// stayed: a value of the type came from code that named it, and that code
// changed.
func TestAMethodThatWentWithItsTypeIsFollowedNowhere(t *testing.T) {
	t.Parallel()
	const spare = "package queue\n\ntype Spare struct{}\n"
	trees := map[string]func(old, updated map[string]string){
		"from its file": func(_, updated map[string]string) { updated["libs/queue/fast.go"] = spare },
		"with its file": func(_, updated map[string]string) { delete(updated, "libs/queue/fast.go") },
		"with the file that declared it, apart from its method's": func(old, updated map[string]string) {
			old["libs/queue/fast.go"] = "package queue\n\nfunc (*Fast) Jobs() int { return 1 }\n"
			old["libs/queue/type.go"] = fastWithout
			updated["libs/queue/fast.go"] = "package queue\n"
		},
		"with a field of that name, embedding another type": func(old, updated map[string]string) {
			old["libs/queue/fast.go"] = spare + "\ntype Fast struct {\n\tSpare\n\tJobs *Slow\n}\n"
			updated["libs/queue/fast.go"] = spare
		},
		"with another file's declaration of it": func(old, updated map[string]string) {
			old["libs/queue/fast.go"] = "package queue\n\nfunc (Fast) Jobs() int { return 1 }\n"
			old["libs/queue/type.go"], updated["libs/queue/type.go"] = fastWithout, spare
			delete(updated, "libs/queue/fast.go")
		},
	}
	for from, change := range trees {
		for name, desk := range deskReads {
			t.Run("it went "+from+": "+name, func(t *testing.T) {
				t.Parallel()
				old, updated := memberTree("package desk\n\n"+desk, fastWith, nil), memberTree("package desk\n\n"+desk, fastWith, nil)
				change(old, updated)
				if got, reasons := treePicks(t, old, updated); len(got) > 0 {
					t.Errorf("picked %q (%q), want no test", got, reasons)
				}
			})
		}
	}
}

// Where code that stayed may still hold a value of the type, or did and
// changed, the tests that executed it are reached.
func TestAMethodThatWentFromATypeThatMayStayIsFollowed(t *testing.T) {
	t.Parallel()
	const desk = "package desk\n\nimport \"example.com/repo/libs/queue\"\n\nfunc Read(q queue.Lister) int { return q.Jobs() }\n"
	cases := []struct {
		name string
		// desk is libs/desk/desk.go in both trees; edit changes the two.
		desk   string
		edit   func(old, updated map[string]string)
		reason string // part of TestDesk's
	}{
		{"the type stays", desk, func(_, updated map[string]string) { updated["libs/queue/fast.go"] = fastWithout }, "uses Fast, Jobs"},
		{"a type that embeds another stays, and lost a field", desk, func(old, updated map[string]string) {
			old["libs/queue/fast.go"] = "package queue\n\ntype Fast struct {\n\tSpare\n\tJobs *Slow\n}\n\ntype Spare struct{}\n"
			updated["libs/queue/fast.go"] = "package queue\n\ntype Fast struct{ Spare }\n\ntype Spare struct{}\n"
		}, "uses Fast, Jobs"},
		{"the type moved to another file", desk, func(_, updated map[string]string) {
			delete(updated, "libs/queue/fast.go")
			updated["libs/queue/moved.go"] = fastWithout
		}, "uses Fast, Jobs"},
		{"the type moved to a file that was there", desk, func(_, updated map[string]string) {
			updated["libs/queue/fast.go"] = "package queue\n"
			updated["libs/queue/queue.go"] += "\ntype Fast struct{}\n"
		}, "uses Fast, Jobs"},
		{"the type moved to a test file", desk, func(_, updated map[string]string) {
			delete(updated, "libs/queue/fast.go")
			updated["libs/queue/fast_test.go"] = fastWithout
		}, "uses Fast, Jobs"},
		{"an alias has its name", desk, func(_, updated map[string]string) {
			updated["libs/queue/fast.go"] = "package queue\n\ntype Fast = Slow\n"
		}, "uses Fast, Jobs"},
		{"the type is one of a group of another file", desk, func(old, updated map[string]string) {
			old["libs/queue/fast.go"] = "package queue\n\nfunc (Fast) Jobs() int { return 1 }\n"
			old["libs/queue/types.go"] = "package queue\n\ntype (\n\tFast struct{}\n\tSpare struct{}\n)\n"
			updated["libs/queue/types.go"] = old["libs/queue/types.go"] + "\nvar Last = 1\n"
			delete(updated, "libs/queue/fast.go")
		}, "uses Fast, Jobs"},
		{"a file that does not parse may declare it", desk, func(old, updated map[string]string) {
			old["libs/queue/broken.go"], updated["libs/queue/broken.go"] = "package queue\n\ntype {\n", "package queue\n\ntype {\n"
			delete(updated, "libs/queue/fast.go")
		}, "uses Fast, Jobs"},
		{"no file of the repository declared it, as generated code no commit holds", desk, func(old, updated map[string]string) {
			old["libs/queue/fast.go"] = "package queue\n\nfunc (Fast) Jobs() int { return 1 }\n"
			updated["libs/queue/fast.go"] = "package queue\n"
		}, "uses Fast, Jobs"},
		{"nor did it, where another package lost a type of its name", desk, func(old, updated map[string]string) {
			old["libs/queue/fast.go"] = "package queue\n\nfunc (Fast) Jobs() int { return 1 }\n"
			old["libs/jobs/fast.go"] = "package jobs\n\ntype Fast struct{}\n"
			updated["libs/queue/fast.go"] = "package queue\n"
		}, "uses Fast, Jobs"},
		{"nor did it, where the external test package lost a type of its name", desk, func(old, updated map[string]string) {
			old["libs/queue/fast.go"] = "package queue\n\nfunc (Fast) Jobs() int { return 1 }\n"
			old["libs/queue/queue_test.go"] = "package queue_test\n\ntype Fast struct{}\n"
			updated["libs/queue/fast.go"], updated["libs/queue/queue_test.go"] = "package queue\n", "package queue_test\n"
		}, "uses Fast, Jobs"},
		{"nor did it, where the template of generated code lost it", desk, func(old, updated map[string]string) {
			old["libs/queue/fast.go"] = "package queue\n\nfunc (Fast) Jobs() int { return 1 }\n"
			old["libs/queue/fast.go.tmpl"] = "package queue\n\ntype Fast struct{}\n"
			updated["libs/queue/fast.go"], updated["libs/queue/fast.go.tmpl"] = "package queue\n", "package queue\n\ntype Fast struct{ N int }\n"
		}, "uses Fast, Jobs"},
		{"the receiver was an alias, and its type stays", desk, func(old, updated map[string]string) {
			old["libs/queue/fast.go"] = "package queue\n\ntype Fast = Quick\n\nfunc (Fast) Jobs() int { return 1 }\n"
			old["libs/queue/quick.go"], updated["libs/queue/quick.go"] = "package queue\n\ntype Quick struct{}\n", "package queue\n\ntype Quick struct{}\n"
			delete(updated, "libs/queue/fast.go")
		}, "uses Fast, Jobs"},
		{"the receiver was an alias on one system, whose type stays, and a type on the others", desk, func(old, updated map[string]string) {
			old["libs/queue/fast.go"] = "package queue\n\nfunc (Fast) Jobs() int { return 1 }\n"
			old["libs/queue/fast_linux.go"] = "package queue\n\ntype Fast = Quick\n"
			old["libs/queue/fast_others.go"] = "//go:build !linux\n\npackage queue\n\ntype Fast struct{}\n"
			old["libs/queue/quick.go"], updated["libs/queue/quick.go"] = "package queue\n\ntype Quick struct{}\n", "package queue\n\ntype Quick struct{}\n"
			delete(updated, "libs/queue/fast.go")
		}, "uses Fast, Jobs"},
		{"the type has a predeclared name", desk, func(old, updated map[string]string) {
			old["libs/queue/fast.go"] = "package queue\n\ntype error struct{}\n\nfunc (error) Jobs() int { return 1 }\n"
			delete(updated, "libs/queue/fast.go")
		}, "uses error, Jobs"},
		{"the function that made the value makes another type's now", "package desk\n\nimport \"example.com/repo/libs/queue\"\n\ntype desk struct{}\n\nfunc Read() int { return desk{}.jobs().Jobs() }\n", func(old, updated map[string]string) {
			old["libs/desk/desk.go"] += "\nfunc (desk) jobs() queue.Lister { return queue.Fast{} }\n"
			updated["libs/desk/desk.go"] += "\nfunc (desk) jobs() queue.Lister { return queue.Slow{} }\n"
			delete(updated, "libs/queue/fast.go")
		}, "executed libs/desk/desk.go desk.jobs, which changed"},
		{"the variable that held the value holds another", "package desk\n\nimport \"example.com/repo/libs/queue\"\n\nfunc Read() int { return queue.Default.Jobs() }\n", func(old, updated map[string]string) {
			old["libs/queue/default.go"] = "package queue\n\nvar Default Lister = Fast{}\n"
			updated["libs/queue/default.go"] = "package queue\n\nvar Default Lister = Slow{}\n"
			delete(updated, "libs/queue/fast.go")
		}, "uses Default"},
		{"the type that embedded it gets the method of another", "package desk\n\nimport \"example.com/repo/libs/queue\"\n\nfunc Read(b queue.Both) int { return b.Jobs() }\n", func(old, updated map[string]string) {
			old["libs/queue/both.go"] = "package queue\n\ntype Both struct {\n\tFast\n\tinner\n}\n\ntype inner struct{ Slow }\n"
			updated["libs/queue/both.go"] = "package queue\n\ntype Both struct{ inner }\n\ntype inner struct{ Slow }\n"
			delete(updated, "libs/queue/fast.go")
		}, "uses Both"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old, updated := memberTree(c.desk, fastWith, nil), memberTree(c.desk, fastWith, nil)
			c.edit(old, updated)
			got, reasons := treePicks(t, old, updated)
			if !slices.Contains(got, "TestDesk") {
				t.Fatalf("picked %q, want TestDesk", got)
			}
			if !strings.Contains(reasons["TestDesk"], c.reason) {
				t.Errorf("reason %q, want one that holds %q", reasons["TestDesk"], c.reason)
			}
		})
	}
}

// A type did not go from a package the source does not show whole.
func TestAMethodOfATypeThatMayStandInAFileNotReadIsFollowed(t *testing.T) {
	t.Parallel()
	const desk, moved = "package desk\n\nimport \"example.com/repo/libs/queue\"\n\nfunc Read(q queue.Lister) int { return q.Jobs() }\n", "libs/queue/moved.go"
	old, updated := memberTree(desk, fastWith, nil), memberTree(desk, fastWith, map[string]string{moved: fastWithout})
	delete(updated, "libs/queue/fast.go")
	trees := source{old: old, updated: updated}
	for name, src := range map[string]partSource{
		"a changed file is not listed": {source: trees, unlisted: moved},
		"a listed file is not read":    {source: trees, unread: moved},
	} {
		if got, _ := partPicks(t, src); !slices.Contains(got, "TestDesk") {
			t.Errorf("%s: picked %q, want TestDesk", name, got)
		}
	}
}

// A landing since the map's commit is judged alike, for which records are
// older than their code: a migration of the change picks those again.
func TestALandingThatTookAMethodWithItsTypeLeavesTheRecordsOfOtherCode(t *testing.T) {
	t.Parallel()
	const desk = "package desk\n\nimport \"example.com/repo/libs/queue\"\n\nfunc Read(q queue.Lister) int { return q.Jobs() }\n"
	for landed, c := range map[string]struct {
		body   string // libs/queue/fast.go after the landing, "" for none
		status byte
		want   bool
	}{
		"the method with its type": {"", 'D', false},
		"the method alone":         {fastWithout, 'M', true},
	} {
		t.Run(landed, func(t *testing.T) {
			t.Parallel()
			old, updated := memberTree(desk, fastWith, nil), memberTree(desk, c.body, nil)
			if c.body == "" {
				delete(updated, "libs/queue/fast.go")
			}
			updated["db/migrations/team/2.sql"] = "CREATE TABLE marks (id int PRIMARY KEY);\n"
			plan := selectPlan(t, testimpact.Input{
				Config: exampleConfig(t),
				Map: testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
					{Test: testimpact.Test{Package: "e2e/x", Name: "TestDesk", Passed: true}, Funcs: []string{"libs/desk/desk.go#Read"}},
				}, map[string]testimpact.Package{"e2e/x": {Imports: []string{"libs/desk"}}, "libs/desk": {Imports: []string{"libs/queue"}}, "libs/queue": {}}),
				Tests:   map[string][]string{"e2e/x": {"TestDesk"}},
				Source:  source{old: old, updated: updated},
				Changes: []testimpact.Change{{Path: "db/migrations/team/2.sql", Status: 'A'}},
				Since:   []testimpact.Change{{Path: "libs/queue/fast.go", Status: c.status}},
			})
			if got := len(plan.Picks) > 0; got != c.want {
				t.Errorf("picked %+v, want TestDesk: %v", plan.Picks, c.want)
			}
		})
	}
}

// A test whose record is older than its code may hold a value of the type by
// code no record of it shows: a landing had its function call what makes the
// value, and the change makes another there. Its code is searched by the
// member's name, and that of no other test.
func TestAMemberThatWentWithItsTypeIsFollowedWhereTheRecordIsOld(t *testing.T) {
	t.Parallel()
	const (
		empty = "package desk\n\nfunc Read() int { return 0 }\n"
		look  = "package desk\n\nimport \"example.com/repo/libs/queue\"\n\nfunc Look(q queue.Lister, t struct{ Jobs int }) int { return q.Jobs() + t.Jobs }\n"
		calls = "package desk\n\nimport \"example.com/repo/libs/queue\"\n\nfunc Read() int { return queue.Make().Jobs() }\n"
		reads = "package desk\n\nimport \"example.com/repo/libs/queue\"\n\nfunc Read() int { return queue.Make().Jobs }\n"
	)
	cases := []struct {
		name string
		// read is libs/desk/desk.go after the landing; fast and maker are
		// libs/queue/fast.go and libs/queue/make.go until the change, after
		// which fast.go is gone and make.go is remade.
		read, fast, maker, remade string
	}{
		{"a method", calls, fastWith, "package queue\n\nfunc Make() Lister { return Fast{} }\n", "package queue\n\nfunc Make() Lister { return Slow{} }\n"},
		{
			"a field of a type that embeds another", reads, "package queue\n\ntype Fast struct {\n\tSlow\n\tJobs int\n}\n",
			"package queue\n\nfunc Make() Fast { return Fast{Jobs: 1} }\n", "package queue\n\ntype Quick struct{ Jobs int }\n\nfunc Make() Quick { return Quick{Jobs: 2} }\n",
		},
	}
	for _, c := range cases {
		for landed, want := range map[string][]string{"its function": {"TestDesk"}, "another file": nil} {
			t.Run(c.name+", after a landing changed "+landed, func(t *testing.T) {
				t.Parallel()
				old := memberTree(empty, c.fast, map[string]string{"libs/queue/make.go": c.maker, "libs/desk/look.go": look, "libs/jobs/more.go": "package jobs\n"})
				base := maps.Clone(old)
				since := testimpact.Change{Path: "libs/jobs/more.go", Status: 'M'}
				if len(want) > 0 {
					since.Path = "libs/desk/desk.go"
				}
				base[since.Path] = map[string]string{"libs/desk/desk.go": c.read, "libs/jobs/more.go": "package jobs\n\nconst More = 1\n"}[since.Path]
				updated := maps.Clone(base)
				delete(updated, "libs/queue/fast.go")
				updated["libs/queue/make.go"] = c.remade
				plan := selectPlan(t, testimpact.Input{
					Config: fixtureConfig(t),
					Map: testimpact.Build("c0", "e2e", []string{"libs/queue/make.go#Make"}, []testimpact.Recorded{
						{Test: testimpact.Test{Package: "e2e/x", Name: "TestDesk", Passed: true}, Funcs: []string{"libs/desk/desk.go#Read"}},
						{Test: testimpact.Test{Package: "e2e/x", Name: "TestOther", Passed: true}, Funcs: []string{"libs/desk/look.go#Look"}},
					}, map[string]testimpact.Package{"e2e/x": {Imports: []string{"libs/desk"}}, "libs/desk": {Imports: []string{"libs/queue"}}, "libs/queue": {}, "libs/jobs": {}}),
					Tests:   map[string][]string{"e2e/x": {"TestDesk", "TestOther"}},
					Source:  baseSource{source: source{old: old, updated: updated}, base: base},
					Changes: []testimpact.Change{{Path: "libs/queue/fast.go", Status: 'D'}, {Path: "libs/queue/make.go", Status: 'M'}},
					Since:   []testimpact.Change{since},
				})
				got, reasons := picked(plan)
				if !slices.Equal(got, want) {
					t.Errorf("picked %q (%q), want %q", got, reasons, want)
				}
				if start := "executed libs/desk/desk.go Read, which uses Jobs"; len(want) > 0 && !strings.HasPrefix(reasons["TestDesk"], start) {
					t.Errorf("reason %q, want one that starts with %q", reasons["TestDesk"], start)
				}
				if left := slices.Contains(plan.Unreached, "libs/queue/fast.go"); left != (len(want) == 0) {
					t.Errorf("the change reaches no test by %q: want libs/queue/fast.go among them: %v", plan.Unreached, len(want) == 0)
				}
			})
		}
	}
}

// A package-level name that went, and that an import of a file now has: a
// function that did not change names another thing by it, so what executed
// the function is reached, though the name reads as an import's now.
func TestANameAnImportTookIsFollowedToWhatNamesIt(t *testing.T) {
	t.Parallel()
	const read = "func Read() int { return jobs.Count() }\n"
	own := map[string]string{"libs/desk/own.go": "package desk\n\ntype kit struct{}\n\nfunc (kit) Count() int { return 1 }\n\nvar jobs = kit{}\n"}
	cases := []struct {
		name, before, after string
		own                 string // libs/desk/own.go in the tree under test
		want                bool
	}{
		{
			"an import takes the name of a variable that went",
			"package desk\n\n" + read, "package desk\n\nimport \"example.com/repo/libs/jobs\"\n\n" + read,
			"package desk\n\ntype kit struct{}\n\nfunc (kit) Count() int { return 1 }\n", true,
		},
		{
			"an import the file names takes it",
			"package desk\n\n" + read, "package desk\n\nimport jobs \"example.com/repo/libs/work\"\n\n" + read,
			"package desk\n\ntype kit struct{}\n\nfunc (kit) Count() int { return 1 }\n", true,
		},
		{
			"a variable that changed has the name of the path of an import whose package has another",
			"package desk\n\nimport \"example.com/repo/libs/crew/jobs\"\n\nvar _ = crew.Start\n\n" + read, "package desk\n\nimport \"example.com/repo/libs/crew/jobs\"\n\nvar _ = crew.Start\n\n" + read,
			"package desk\n\ntype kit struct{}\n\nfunc (kit) Count() int { return 1 }\n\nvar jobs = &kit{}\n", true,
		},
		{
			"a variable of another name went",
			"package desk\n\nimport \"example.com/repo/libs/jobs\"\n\n" + read, "package desk\n\nimport \"example.com/repo/libs/jobs\"\n\n" + read,
			"", false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
				{Test: testimpact.Test{Package: "e2e/x", Name: "TestDesk", Passed: true}, Funcs: []string{"libs/desk/desk.go#Read"}},
			}, map[string]testimpact.Package{"e2e/x": {Imports: []string{"libs/desk", "libs/jobs", "libs/work", "libs/crew/jobs"}}, "libs/desk": {}, "libs/jobs": {}, "libs/work": {}, "libs/crew/jobs": {}})
			more := map[string]string{
				"libs/work/work.go":      "package work\n\nfunc Count() int { return 2 }\n",
				"libs/crew/jobs/crew.go": "package crew\n\nfunc Start() {}\n",
				"libs/jobs/count.go":     "package jobs\n\nfunc Count() int { return 2 }\n",
			}
			old, updated := memberTree(c.before, fastWith, more), memberTree(c.after, fastWith, more)
			maps.Copy(old, own)
			updated["libs/desk/own.go"] = c.own
			if c.own == "" {
				old["libs/desk/own.go"], updated["libs/desk/own.go"] = "package desk\n\nvar other = 1\n", "package desk\n"
			}
			plan := selectPlan(t, testimpact.Input{
				Config: fixtureConfig(t), Map: m, Tests: map[string][]string{"e2e/x": {"TestDesk"}},
				Source:  source{old: old, updated: updated},
				Changes: []testimpact.Change{{Path: "libs/desk/desk.go", Status: 'M'}, {Path: "libs/desk/own.go", Status: 'M'}},
			})
			if got := len(plan.Picks) > 0; got != c.want {
				t.Errorf("picked %+v, want TestDesk: %v", plan.Picks, c.want)
			}
		})
	}
}
