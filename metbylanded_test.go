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

// Code beside the kit that TestDirect executes too: a text of a package that
// imports nothing, and a function of one that imports the kit through libs/help.
const (
	metSayFile     = "libs/say/say.go"
	metOverFile    = "libs/over/over.go"
	metMigrateFile = "libs/migrate/migrate.go"
	metSay         = "package say\n\nfunc Text() string { return \"one\" }\n"
	metOver        = "package over\n\nimport _ \"example.com/repo/libs/help\"\n\nfunc Over() int { return 1 }\n"
)

// metLanding is what landed since the map's commit and the change that comes to
// it: the files of each that differ from the version before, "" for one that went.
type metLanding struct {
	// was are files of the map's commit that are not metInput's.
	was, landed, change map[string]string
}

// input is metInput at three commits, where TestDirect executed say.Text and
// over.Over too.
func (l metLanding) input(t *testing.T) testimpact.Input {
	t.Helper()
	in := metInput(t, nil, nil)
	addFunc(in.Map, metSayFile+"#Text", "TestDirect")
	addFunc(in.Map, metOverFile+"#Over", "TestDirect")
	in.Map.Packages["libs/say"] = testimpact.Package{}
	in.Map.Packages["libs/over"] = testimpact.Package{Imports: []string{"libs/help"}}
	in.Map.Packages["e2e/mig"] = testimpact.Package{Imports: []string{"libs/help", "libs/migrate", "libs/over", "libs/say", "libs/testdb"}}
	old := treeWith(in.Source.(baseSource).old, map[string]string{metSayFile: metSay, metOverFile: metOver}, l.was)
	base := treeWith(old, l.landed)
	updated := treeWith(base, l.change)
	status := map[string]byte{}
	for _, c := range editsBetween(old, updated) {
		status[c.Path] = c.Status
	}
	// As the command says it: a file of the change has its status from the map's
	// commit, and one that is as it was there counts as changed.
	for _, c := range editsBetween(base, updated) {
		c.Status = 'M'
		if s, ok := status[c.Path]; ok {
			c.Status = s
		}
		in.Changes = append(in.Changes, c)
	}
	in.Since = editsBetween(old, base)
	in.Source = baseSource{source: source{old: old, updated: updated}, base: base}
	return in
}

// A record that a landing made older than the code its test runs is asked what the
// change is asked: a test stays only where what landed may lead it to the kit.
func TestALandingKeepsOnlyTheTestsThatItMayLeadToTheVariant(t *testing.T) {
	t.Parallel()
	const (
		up         = "func Up(address string) int { return len(address) }"
		importHelp = "import \"example.com/repo/libs/help\"\n\nvar _ = help.Named\n\n"
	)
	said := strings.Replace(metSay, "one", "two", 1)
	overs := strings.Replace(metOver, "return 1", "return 2", 1)
	apart := strings.Replace(overs, "import _ \"example.com/repo/libs/help\"\n\n", "", 1)
	migrates := func(body string) string { return strings.Replace(metMigrate, up, body, 1) }
	viaHelp := strings.Replace(metMigrated, "package migrate\n\n", "package migrate\n\n"+importHelp, 1)
	fullRun := func(pattern string) func(in *testimpact.Input) {
		return func(in *testimpact.Input) {
			in.Config.FullRun = append(in.Config.FullRun, testimpact.Rule{Pattern: pattern, Why: "every test runs it"})
		}
	}
	for _, c := range []struct {
		name string
		metLanding
		edit func(in *testimpact.Input)
		left bool
	}{
		{name: "a function that it executes, of a package that imports nothing of the kit", metLanding: metLanding{landed: map[string]string{metSayFile: said}}, left: true},
		{name: "the same, in a file that runs every test", metLanding: metLanding{landed: map[string]string{metSayFile: said}}, edit: fullRun("libs/say/"), left: true},
		{name: "the kit", metLanding: metLanding{landed: map[string]string{"libs/testdb/testdb.go": strings.Replace(metKit, "string { return server }", "string { return server + \"\" }", 1)}}},
		{name: "a function that it executes, of a package that imports the kit through another", metLanding: metLanding{landed: map[string]string{metOverFile: overs}}},
		{name: "the same, in a file that runs every test", metLanding: metLanding{landed: map[string]string{metOverFile: overs}}, edit: fullRun("libs/over/")},
		{name: "a function that it executes, and the import that led to the kit went", metLanding: metLanding{landed: map[string]string{metOverFile: apart}}},
		{name: "a function that it executes, of a package that never led to the kit", metLanding: metLanding{was: map[string]string{metOverFile: strings.Replace(apart, "2", "1", 1)}, landed: map[string]string{metOverFile: apart}}, left: true},
		{name: "a text, and another that leads to the kit", metLanding: metLanding{landed: map[string]string{metSayFile: said, metOverFile: overs}}},
		{name: "a test file of its package", metLanding: metLanding{landed: map[string]string{"e2e/mig/helper_test.go": strings.Replace(metHelpers, "return 1", "return 2", 1)}}},
		{
			name:       "the function that the change changes",
			metLanding: metLanding{landed: map[string]string{metMigrateFile: metMigrated}, change: map[string]string{metMigrateFile: migrates("func Up(address string) int { return len(address) + 2 }")}}, left: true,
		},
		{
			name:       "the function that the change changes, in a version that imported the kit",
			metLanding: metLanding{landed: map[string]string{metMigrateFile: viaHelp}, change: map[string]string{metMigrateFile: migrates("func Up(address string) int { return len(address) + 2 }")}},
		},
		{
			// What the change did is not told from the landing's (landedOf).
			name: "it took the file that the change brings back",
			metLanding: metLanding{
				landed: map[string]string{metMigrateFile: ""},
				change: map[string]string{metMigrateFile: metMigrated},
			}, left: true,
		},
		{
			name: "a file that the change takes away, and that imported the kit",
			metLanding: metLanding{
				landed: map[string]string{"libs/migrate/more.go": "package migrate\n\n" + importHelp + "func More() int { return 1 }\n", metSayFile: said},
				change: map[string]string{"libs/migrate/more.go": "", metMigrateFile: metMigrated},
			},
		},
		{
			// The older record runs for the change by what the change takes back.
			name: "a text, and another that the change takes back",
			metLanding: metLanding{
				was:    map[string]string{"libs/other/other.go": "package other\n\nfunc Other() int { return 1 }\n"},
				landed: map[string]string{metSayFile: said, "libs/other/other.go": "package other\n\nfunc Other() int { return 2 }\n"},
				change: map[string]string{"libs/other/other.go": "package other\n\nfunc Other() int { return 1 }\n"},
			}, left: true,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if c.change == nil {
				c.change = map[string]string{metMigrateFile: metMigrated}
			}
			in := c.input(t)
			if c.edit != nil {
				c.edit(&in)
			}
			// Without the key it runs: that it is left out is the key's doing.
			without := in
			without.MetBy = false
			if plan := selectPlan(t, without); !slices.Contains(ids(plan), "e2e/mig TestDirect") {
				t.Fatalf("without the key the plan picks %q, want TestDirect among them", ids(plan))
			}
			if plan := selectPlan(t, in); plan.MetBy == nil || plan.MetBy.Holds("e2e/mig TestDirect") != c.left || plan.MetBy.Holds("e2e/mig TestPool") {
				t.Errorf("metBy leaves out %+v (picks %q), want TestDirect %v and never TestPool", plan.MetBy, ids(plan), c.left)
			}
		})
	}
}

// What a test's database is made of leads to no function of the kit, whether it
// landed or the change brings it, and whether the test used what it touches or
// Seed's stand-in answers for it. The stand-in runs: it stands for others.
func TestAMigrationThatLandedKeepsNoTest(t *testing.T) {
	t.Parallel()
	const (
		direct, seeds = "e2e/mig TestDirect", "e2e/seed TestSeeds"
		landedSQL     = "db/migrations/team/2.sql"
		changedSQL    = "db/migrations/team/3.sql"
		fixtureFile   = "db/fixtures/host/1.sql"
		insertsHolds  = "INSERT INTO holds (actor_id, state) VALUES (1, 'open');\n"
		seedsTest     = "package seed\n\nimport \"testing\"\n\nfunc TestSeeds(t *testing.T) {}\n"
		other         = "package other\n\nfunc Other() int { return 1 }\n"
		otherLanded   = "package other\n\nfunc Other() int { return 2 }\n"
	)
	lonely := &testimpact.DBUse{Scanned: []string{"public.lonely"}}
	fromRows := func() *testimpact.DBUse { return &testimpact.DBUse{Seeded: true, SeededFromRows: true} }
	for _, c := range []struct {
		name string
		metLanding
		use *testimpact.DBUse
		// kit says that the kit embeds the migrations.
		kit bool
		// left are the tests that the key leaves out, of TestDirect and TestSeeds,
		// and kept those that the plan runs.
		left, kept []string
	}{
		{"it landed", metLanding{landed: map[string]string{landedSQL: touchesLonely}, change: map[string]string{metMigrateFile: metMigrated}}, lonely, false, []string{direct}, nil},
		{"it is of the change, and a text landed", metLanding{landed: map[string]string{metSayFile: strings.Replace(metSay, "one", "two", 1)}, change: map[string]string{changedSQL: touchesLonely}}, lonely, false, []string{direct}, nil},
		{"it landed, and a stand-in answers for the test", metLanding{landed: map[string]string{landedSQL: renameHolds}, change: map[string]string{metMigrateFile: metMigrated}}, fromRows(), false, []string{direct}, nil},
		{"it landed in the kit, and a stand-in answers for the test", metLanding{landed: map[string]string{landedSQL: renameHolds}, change: map[string]string{metMigrateFile: metMigrated}}, fromRows(), true, nil, []string{direct}},
		{"it landed, and the test used what Seed writes", metLanding{landed: map[string]string{landedSQL: renameHolds}, change: map[string]string{metMigrateFile: metMigrated}}, &testimpact.DBUse{Seeded: true, SeededFromRows: true, Scanned: []string{"public.holds"}}, false, []string{direct}, nil},
		{"the stand-in of what landed runs for what the change takes back", metLanding{landed: map[string]string{landedSQL: renameHolds, "libs/other/other.go": otherLanded}, change: map[string]string{"libs/other/other.go": other}}, fromRows(), false, nil, []string{seeds}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.was = map[string]string{
				fixtureFile: insertsHolds, "e2e/seed/seed_test.go": seedsTest, "libs/other/other.go": other,
				"e2e/mig/mig_test.go": strings.Replace(metTests, "setup();", "setup(); _ = \"SELECT 1 FROM lonely\";", 1),
			}
			in := c.input(t)
			cfg := withArguments(exampleConfig(t), map[string]string{"enable_row_policy": policyDigest()})
			cfg.Variants = in.Config.Variants
			in.Config, _ = cfg.ForVariant("proxy")
			db, _ := dbFixture()
			in.Map.Catalog = db.Catalog
			// The kit that writes the files a database is made of, which no test read itself.
			for _, key := range []string{"db/embed.go#files.Open", "db/embed.go#Roles", "libs/pkg/db/migrate.go#Migrate"} {
				addFunc(in.Map, key)
			}
			recordOf(&in, func(t *testimpact.Test) { t.DB = c.use })
			in.Tests = maps.Clone(in.Tests)
			addTest(in.Map, in.Tests, testimpact.Test{Package: "e2e/seed", Name: "TestSeeds", Passed: true, Millis: 1, DB: fromRows()})
			if c.kit {
				in.Map.Packages["libs/testdb"] = testimpact.Package{Embeds: []string{"db/migrations/team/1.sql"}}
			}
			in.Source = listedAtBase{in.Source.(baseSource)}
			plan := selectPlan(t, in)
			for _, id := range []string{direct, seeds} {
				if left := plan.MetBy.Holds(id); left != slices.Contains(c.left, id) {
					t.Errorf("metBy leaves out %s: %v (picks %q)", id, left, ids(plan))
				}
			}
			for _, id := range c.kept {
				if !slices.Contains(ids(plan), id) {
					t.Errorf("the plan picks %q, want %s among them", ids(plan), id)
				}
			}
		})
	}
}

const touchesLonely = "ALTER TABLE lonely ADD COLUMN note text;\n"

// listedAtBase is a baseSource that lists the fixtures of the tree under test.
type listedAtBase struct{ baseSource }

func (s listedAtBase) Fixtures() ([]string, bool) { return listed{s.source}.Fixtures() }

// A function that no test came to, for the map lists it for none or no test binary
// links its package, is met by none: the plan leaves out the tests that came to
// none of the others.
func TestAFunctionThatNoTestCameToLeavesTheKeyInUse(t *testing.T) {
	t.Parallel()
	const elsewhere = "libs/proxy/proxy.go"
	for _, key := range []string{"libs/testdb/testdb.go#Kit.Address", elsewhere + "#Open"} {
		in := metLanding{was: map[string]string{elsewhere: "package proxy\n\nfunc Open() string { return \"\" }\n"}, change: map[string]string{metMigrateFile: metMigrated}}.input(t)
		alone := selectPlan(t, in)
		in.Config.Variants[0].MetBy = []string{metPool, key}
		plan := selectPlan(t, in)
		if plan.MetBy == nil || !slices.Contains(plan.MetBy.Tests, "e2e/mig TestDirect") || !slices.Equal(plan.MetBy.Tests, alone.MetBy.Tests) || !slices.Equal(plan.MetBy.Functions, []string{metPool, key}) {
			t.Errorf("with %s metBy leaves out %+v, want the tests that %s alone does: %+v", key, plan.MetBy, metPool, alone.MetBy)
		}
		if slices.ContainsFunc(plan.Notes, func(n string) bool { return strings.Contains(n, "is not used in this plan") }) {
			t.Errorf("with %s the plan notes %q, want nothing of the key", key, plan.Notes)
		}
	}

	// A change that has the migrations import the package may lead a test there.
	in := metLanding{
		was:    map[string]string{elsewhere: "package proxy\n\nfunc Open() string { return \"\" }\n"},
		change: map[string]string{metMigrateFile: strings.Replace(metMigrated, "package migrate\n", "package migrate\n\nimport _ \"example.com/repo/libs/proxy\"\n", 1)},
	}.input(t)
	in.Config.Variants[0].MetBy = []string{metPool, elsewhere + "#Open"}
	if plan := selectPlan(t, in); plan.MetBy == nil || plan.MetBy.LeftOut != 0 {
		t.Errorf("metBy leaves out %+v, want none: what each test executes imports the package by now", plan.MetBy)
	}
}
