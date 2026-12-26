// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"bytes"
	"fmt"
	"go/build"
	"maps"
	"math/rand/v2"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The cases of this file are what a larger workspace puts in the way of the order
// that a binary's packages start in (schedule.go): generated code, landings since
// the map's commit, a package that the binary links for the first time, more than
// one import in a change, and a Go of another release than the recording's.

// anotherGo is a toolchain that lacks packages which the map names.
type anotherGo struct {
	landedToolchain
	lacks []string
}

func (s anotherGo) Outside(importPaths ...string) ([]string, bool) {
	if slices.ContainsFunc(importPaths, func(p string) bool { return slices.Contains(s.lacks, p) }) {
		return nil, false
	}
	return s.landedToolchain.Outside(importPaths...)
}

func (s anotherGo) GoFiles(dir string) []string {
	if strings.HasPrefix(dir, "/") && slices.Contains(s.lacks, dir[1:]) {
		return nil
	}
	return s.landedToolchain.GoFiles(dir)
}

// withoutMade is a tree as a plan has it: without the packages of generated
// code (Generated.Dirs).
func withoutMade(cfg *testimpact.Config, tree map[string]string) map[string]string {
	held := maps.Clone(tree)
	maps.DeleteFunc(held, func(file, _ string) bool { return cfg.GeneratedDir(dirOf(file)) })
	return held
}

// recordBuilds has the packages of a map say what the generated ones of a tree
// import in each build, as a recording reads it.
func recordBuilds(cfg *testimpact.Config, m *testimpact.Map, tree map[string]string) {
	files := map[string]map[string][]byte{}
	for file, text := range tree {
		if dir := dirOf(file); cfg.GeneratedDir(dir) {
			if files[dir] == nil {
				files[dir] = map[string][]byte{}
			}
			files[dir][path.Base(file)] = []byte(text)
		}
	}
	for dir, of := range files {
		p := m.Packages[dir]
		p.Builds = testimpact.ImportsOfBuilds(cfg, dir, of)
		m.Packages[dir] = p
	}
}

// orderChange is a case of an import in a larger workspace: the tree at the
// map's commit, what landed since, and what the change does.
type orderChange struct {
	name                string
	old, lands, updated map[string]string
	// untold has the map hold nothing of what generated code imports, and lacks
	// are packages that the map lists and the source does not have.
	untold bool
	lacks  []string
	// was and is are what the program notes before the change and after it, is
	// "" where that is was.
	was, is string
	// why is the reason of the pick, "" for none.
	why string
}

// input is what a plan is made of for the case: the trees of the plan hold no
// generated code.
func (c orderChange) input(t *testing.T) (in testimpact.Input, base, updated map[string]string) {
	t.Helper()
	old := notingTree(c.old)
	base = treeWith(old, c.lands)
	updated = treeWith(base, c.updated)
	cfg := fixtureConfig(t)
	cfg.Generated.Dirs = []string{"gen"}
	cfg.Generated.Proto.Root = "proto"
	in = notingInput(t, old, updated)
	if !c.untold {
		recordBuilds(cfg, in.Map, old)
	}
	links := map[string][]string{}
	for _, dir := range []string{"e2e/a", "e2e/b"} {
		links[dir] = append(linkedBy(in.Source.(toolchain), old, dir), c.lacks...)
	}
	in.Map.SetLinked(links)
	var held [3]map[string]string
	for i, tree := range []map[string]string{old, base, updated} {
		held[i] = withoutMade(cfg, tree)
	}
	in.Config = cfg
	in.Source = anotherGo{landedToolchain{toolchain{source: source{old: held[0], updated: held[2]}}, held[1]}, c.lacks}
	in.Changes, in.Since = differing(held[1], held[2], held[0]), differing(held[0], held[1], held[0])
	return in, base, updated
}

// Every case goes to the toolchain as well: a program built with the generated
// files, which links what the test binary does, notes what acts in the order in
// which it starts, before the change and after it.
func TestAnImportInALargerWorkspaceIsJudgedByWhatStartsInAnotherOrder(t *testing.T) {
	t.Parallel()
	type files = map[string]string
	const (
		order  = ": the packages may start in another order: "
		linked = "its binary links the package libs/fees, which imports " + mp + "libs/money, a package that the binary links already, for the first time in libs/fees/fees.go" + order
		first  = "its binary links the package libs/fees, which imports " + mp + "libs/money for the first time in libs/fees/fees.go: "
		// today is what is said where the order cannot be told.
		today = linked + "the test files of e2e/a start later, and e2e/a/a_test.go has an init function"
		proto = "syntax = \"proto3\";\n\npackage stamp;\n\noption go_package = \"example.com/repo/libs/gen/stamp\";\n\nmessage Stamp {\n  string id = 1;\n}\n"
		plain = "package late\n\nvar Names = map[string]int{\"zero\": 0}\n"
	)
	// shop has the test file import the packages of libs.
	shop := func(links []string, sets ...files) files {
		return mergeFiles(append([]files{{"libs/money/money.go": moneyFile, "libs/fees/fees.go": feesFile, "e2e/a/a_test.go": linksLibs(links...)}}, sets...))
	}
	both := []string{"money", "fees"}
	made := []string{"money", "fees", "gen/stamp"}
	stamp := files{"libs/gen/stamp/stamp.pb.go": notesStart("stamp", "stamp", "errors"), "proto/stamp.proto": proto}
	says := files{"libs/fees/fees.go": amountFile}
	feesActs, moneyActs := files{"libs/fees/note.go": notesStart("fees", "fees")}, files{"libs/money/note.go": notesStart("money", "money")}
	// other is a package that a landing had import libs/late, which the binary
	// did not link.
	other := []string{"money", "fees", "other"}
	late := func(text string) files { return files{"libs/other/o.go": "package other\n", "libs/late/l.go": text} }
	brings := files{"libs/other/o.go": blankImports("other", mp+"libs/late")}
	rounds := files{"libs/money/round.go": blankImports("money", mp+"libs/rounding"), "libs/rounding/r.go": "package rounding\n\nconst Half = 2\n"}
	for _, c := range []orderChange{
		// Generated code.
		{name: "the binary links generated code whose imports the map holds", old: shop(made, stamp), updated: says, was: "stamp tests"},
		{name: "a map that holds no imports of the generated code", old: shop(made, stamp), untold: true, updated: says, was: "stamp tests", why: today},
		{name: "the change adds an import to the proto file of the generated code", old: shop(made, stamp), updated: mergeFiles([]files{says, {"proto/stamp.proto": strings.Replace(proto, "option", "import \"google/protobuf/any.proto\";\n\noption", 1)}}), was: "stamp tests", why: today},
		{name: "a landing added one", old: shop(made, stamp), lands: files{"proto/stamp.proto": strings.Replace(proto, "option", "import \"google/protobuf/any.proto\";\n\noption", 1)}, updated: says, was: "stamp tests", why: today},
		{name: "a landing added a field to a message of the proto file", old: shop(made, stamp), lands: files{"proto/stamp.proto": strings.Replace(proto, "}", "  string by = 2;\n}", 1)}, updated: says, was: "stamp tests"},
		{
			name: "the importer acts, and changes places with the generated code", old: shop(made, stamp, feesActs), updated: says, was: "fees stamp tests", is: "stamp fees tests",
			why: linked + "libs/fees starts later than libs/gen/stamp now, and libs/fees/note.go has an init function, and libs/gen/stamp is generated code, which the tree under test does not hold",
		},
		{name: "a build of the generated code imports what the binary does not link", old: shop(made, stamp, files{"libs/gen/stamp/race.pb.go": "//go:build race\n\n" + blankImports("stamp", mp+"libs/late"), "libs/late/l.go": plain}), updated: says, was: "stamp tests"},
		{name: "the binary links generated code for the first time", old: shop(both, stamp), updated: files{"libs/fees/stamp.go": blankImports("fees", mp+"libs/gen/stamp")}, was: "tests", is: "stamp tests", why: "its binary links the package libs/fees, which imports " + mp + "libs/gen/stamp for the first time in libs/fees/stamp.go: libs/gen/stamp is generated code, which the tree under test does not hold"},

		// Landings.
		{name: "a landing brought a package", old: shop(other, late(plain)), lands: brings, updated: says, was: "tests"},
		{name: "a landing brought a package, which acts", old: shop(other, late(notesStart("late", "late", "errors"))), lands: brings, updated: says, was: "late tests"},
		{
			name: "the package that a landing brought and the importer both act, and change places", old: shop(other, feesActs, late(notesStart("late", "late", "errors"))), lands: brings, updated: says, was: "fees late tests", is: "late fees tests",
			why: linked + "libs/fees starts later than libs/late now, and libs/fees/note.go has an init function, and libs/late/l.go has an init function",
		},
		{
			name: "so do two of which one was brought by the other", old: shop(other, feesActs, late(blankImports("late", mp+"libs/later")), files{"libs/later/l.go": notesStart("later", "later", "errors")}), lands: brings, updated: says, was: "fees later tests", is: "later fees tests",
			why: linked + "libs/fees starts later than libs/later now, and libs/fees/note.go has an init function, and libs/later/l.go has an init function",
		},
		{
			name: "the package that a landing brought gains an import, and passes another", old: shop([]string{"money", "other", "log2"}, late(notesStart("late", "late", "errors")), files{"libs/log2/l.go": notesStart("log2", "log2", "errors")}), lands: brings, updated: files{"libs/late/more.go": blankImports("late", mp+"libs/money")}, was: "late log2 tests", is: "log2 late tests",
			why: "its binary links the package libs/late, which imports " + mp + "libs/money, a package that the binary links already, for the first time in libs/late/more.go" + order + "libs/late starts later than libs/log2 now, and libs/late/l.go has an init function, and libs/log2/l.go has an init function",
		},
		{name: "the change imports the package that a landing brought", old: shop(other, late(notesStart("late", "late", "errors"))), lands: brings, updated: files{"libs/fees/late.go": blankImports("fees", mp+"libs/late")}, was: "late tests"},
		{
			name: "the change brings back a package that a landing took", old: shop(both, moneyActs, files{"libs/fees/bell.go": blankImports("fees", mp+"libs/bell"), "libs/bell/b.go": notesStart("bell", "bell")}), lands: files{"libs/fees/bell.go": "package fees\n"}, updated: files{"libs/money/bell.go": blankImports("money", mp+"libs/bell")}, was: "money tests", is: "bell money tests",
			why: "its binary links the package libs/money, which imports " + mp + "libs/bell for the first time in libs/money/bell.go: libs/bell/b.go has an init function",
		},
		{
			name: "the change brings it back to the file it was taken from", old: shop(both, files{"libs/fees/bell.go": blankImports("fees", mp+"libs/bell"), "libs/bell/b.go": notesStart("bell", "bell")}), lands: files{"libs/fees/bell.go": "package fees\n", "libs/log2/l.go": "package log2\n"}, updated: files{"libs/fees/bell.go": blankImports("fees", mp+"libs/bell")}, was: "tests", is: "bell tests",
			why: "its binary links the package libs/fees, which imports " + mp + "libs/bell for the first time in libs/fees/bell.go: libs/bell/b.go has an init function",
		},
		{name: "a landing took a package, and what is left changes no places", old: shop(both, moneyActs, files{"libs/fees/bell.go": blankImports("fees", mp+"libs/bell"), "libs/bell/b.go": notesStart("bell", "bell")}), lands: files{"libs/fees/bell.go": "package fees\n"}, updated: says, was: "money tests"},
		{
			name: "a landing changed the versions of modules", old: shop(both, files{"e2e/go.mod": "module example.com/repo/e2e\n"}), lands: files{"e2e/go.mod": "module example.com/repo/e2e\n\ngo 1.27\n"}, updated: says, was: "tests",
			why: linked + "the map does not say what the test binary of e2e/a links since a landing after the map's commit changed e2e/go.mod",
		},
		{name: "a file of one build imports what the binary does not link", old: shop(other, late(plain), files{"libs/other/race.go": "//go:build race\n\n" + blankImports("other", mp+"libs/late")}), updated: says, was: "tests"},

		// A package that the binary links for the first time.
		{name: "neither of the two acts, and no package keeps the order", old: shop([]string{"fees"}), updated: says, was: "tests"},
		{name: "the new package acts", old: shop([]string{"fees"}, moneyActs), updated: says, was: "tests", is: "money tests", why: first + "libs/money/note.go has an init function"},
		{name: "the importer acts, and passes one that does", old: shop([]string{"fees", "house"}, feesActs, files{"libs/house/h.go": notesStart("house", "house", "errors")}), updated: says, was: "fees house tests", is: "house fees tests", why: first + "the packages may start in another order: libs/fees starts later than libs/house now, and libs/fees/note.go has an init function, and libs/house/h.go has an init function"},
		{name: "the new package is the first to import another", old: shop([]string{"fees"}, rounds), updated: says, was: "tests"},
		{name: "that one acts", old: shop([]string{"fees"}, rounds, files{"libs/rounding/note.go": notesStart("rounding", "rounding")}), updated: says, was: "tests", is: "rounding tests", why: first + "libs/rounding/note.go has an init function"},

		// Another Go, and another module.
		{name: "the Go at hand lacks a package of the standard library that the map names", old: shop(both), lacks: []string{"internal/gone"}, updated: says, was: "tests"},
		{name: "it lacks one, and two that act change places", old: shop([]string{"money", "fees", "house"}, feesActs, files{"libs/house/h.go": notesStart("house", "house", "errors")}), lacks: []string{"internal/gone"}, updated: says, was: "fees house tests", is: "house fees tests", why: linked + "libs/fees starts later than libs/house now, and libs/fees/note.go has an init function, and libs/house/h.go has an init function"},
		{name: "a package of another module is not at hand", old: shop(both), lacks: []string{"example.org/gone"}, updated: says, was: "tests", why: today},

		// More than one import.
		{name: "two imports between linked packages", old: shop([]string{"money", "fees", "zeal"}, files{"libs/zeal/z.go": "package zeal\n\nvar Names = map[string]int{\"zero\": 0}\n"}), updated: mergeFiles([]files{says, {"libs/fees/zeal.go": blankImports("fees", mp+"libs/zeal")}}), was: "tests"},
		{name: "one of a linked package and one of a new one", old: shop([]string{"fees", "zeal"}, files{"libs/zeal/z.go": "package zeal\n\nvar Names = map[string]int{\"zero\": 0}\n"}), updated: mergeFiles([]files{says, {"libs/fees/zeal.go": blankImports("fees", mp+"libs/zeal")}}), was: "tests"},
		{
			name: "two between linked packages, and a file loses the last import of one that acts", old: shop([]string{"money", "fees", "zeal"}, files{"libs/zeal/z.go": "package zeal\n", "libs/bell/b.go": notesStart("bell", "bell"), "libs/fees/bell.go": blankImports("fees", mp+"libs/bell")}),
			updated: mergeFiles([]files{says, {"libs/fees/bell.go": blankImports("fees", mp+"libs/zeal")}}), was: "bell tests", is: "tests",
			why: "its binary links the package libs/fees, whose file libs/fees/bell.go no longer imports " + mp + "libs/bell: " + mp + "libs/bell may be gone from the binary, with what it did at start: libs/bell/b.go has an init function",
		},
		{
			name: "one of a new package, and the file loses the last import of one that acts", old: shop([]string{"fees"}, files{"libs/bell/b.go": notesStart("bell", "bell"), "libs/fees/bell.go": blankImports("fees", mp+"libs/bell")}),
			updated: mergeFiles([]files{says, {"libs/fees/bell.go": "package fees\n"}}), was: "bell tests", is: "tests",
			why: first + "libs/fees/bell.go no longer imports " + mp + "libs/bell, which libs/fees may then no longer wait for: it may start at another point, or a binary may no longer link " + mp + "libs/bell",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in, base, updated := c.input(t)
			if was := startedAs(t, base); was != c.was {
				t.Errorf("the packages started as %q before, want %q", was, c.was)
			}
			is := c.is
			if is == "" {
				is = c.was
			}
			if got := startedAs(t, updated); got != is {
				t.Errorf("the packages start as %q, want %q", got, is)
			}
			plan := besideNew(t, in)
			reasons := allOf(plan, "e2e/a TestOrder")
			if c.why == "" && len(plan.Picks) != 0 || c.why != "" && (len(plan.Picks) != 1 || !slices.Contains(reasons, c.why)) {
				t.Errorf("picked %v (%q), want e2e/a TestOrder for %q", pickedIDs(plan), reasons, c.why)
			}
		})
	}
}

// What a generated package imports is taken from the map only where nothing says
// that it was generated anew with other imports: neither the change nor a
// landing changed what it is made from, or only in a way that keeps them.
func TestTheImportsOfGeneratedCodeHoldUntilASourceOfItChanges(t *testing.T) {
	t.Parallel()
	type files = map[string]string
	const (
		head  = "syntax = \"proto3\";\n\npackage stamp;\n\n"
		goes  = "option go_package = \"example.com/repo/libs/gen/stamp\";\n\n"
		stamp = "message Stamp {\n  string id = 1;\n}\n"
		more  = "message Stamp {\n  string id = 1;\n  string by = 2;\n}\n"
		asks  = "service Stamps {\n  rpc Get(Stamp) returns (Stamp);\n}\n"
		apart = "syntax = \"proto3\";\n\npackage apart;\n\noption go_package = \"example.com/repo/libs/gen/apart\";\n\n"
	)
	for _, c := range []struct {
		name, file, old, updated string
		// links is the generated package of the binary, libs/gen/stamp for "", and
		// beside are more files of every tree.
		links  string
		beside map[string]string
		// config sets more of the config.
		config func(*testimpact.Config)
		// ran are functions the map holds.
		ran []string
		// told says that the order is told all the same.
		told bool
	}{
		{name: "nothing of it", file: "docs/stamp.md", old: "a", updated: "b", told: true},
		{name: "a comment", file: "proto/stamp.proto", old: head + goes + stamp, updated: head + goes + "// A stamp.\n" + stamp, told: true},
		{name: "a field that came", file: "proto/stamp.proto", old: head + goes + stamp, updated: head + goes + more, told: true},
		{name: "a message that came", file: "proto/stamp.proto", old: head + goes + stamp, updated: head + goes + stamp + "message Ink {}\n", told: true},
		{name: "the first message", file: "proto/stamp.proto", old: head + goes + "enum Kind {\n  KIND_NONE = 0;\n}\n", updated: head + goes + "enum Kind {\n  KIND_NONE = 0;\n}\n" + stamp},
		{name: "a default that is no finite number", file: "proto/stamp.proto", old: head + goes + stamp, updated: head + goes + "message Stamp {\n  optional float id = 1 [default = inf];\n}\n"},
		{name: "a service that came", file: "proto/stamp.proto", old: head + goes + stamp, updated: head + goes + stamp + asks},
		{name: "an rpc that came", file: "proto/stamp.proto", old: head + goes + stamp + asks, updated: head + goes + stamp + strings.Replace(asks, "}", "  rpc Put(Stamp) returns (Stamp);\n}", 1), told: true},
		{name: "a service whose rpcs name messages of other files alone", file: "proto/stamp.proto", old: head + goes + stamp + asks, updated: head + goes + stamp + "service Stamps {\n  rpc Get(apart.Apart) returns (apart.Apart);\n}\n", links: "libs/gen/stamp/stampconnect"},
		{name: "a field, for the package of its services", file: "proto/stamp.proto", old: head + goes + stamp + asks, updated: head + goes + more + asks, links: "libs/gen/stamp/stampconnect", told: true},
		{name: "an import, for a package below it that has a proto file of its own", file: "proto/stamp.proto", old: head + goes + stamp + asks, updated: head + "import \"google/protobuf/any.proto\";\n\n" + goes + stamp + asks, links: "libs/gen/stamp/v1", beside: map[string]string{"proto/v1.proto": head + strings.Replace(goes, "gen/stamp", "gen/stamp/v1", 1) + stamp}, told: true},
		{name: "an import, for the package of its services", file: "proto/stamp.proto", old: head + goes + stamp + asks, updated: head + "import \"apart.proto\";\n\n" + goes + stamp + asks, links: "libs/gen/stamp/stampconnect"},
		{name: "another package for its code", file: "proto/stamp.proto", old: head + goes + stamp, updated: head + strings.Replace(goes, "gen/stamp", "gen/ink", 1) + stamp},
		{name: "a file that came", file: "proto/ink.proto", updated: head + goes + "message Ink {}\n"},
		{name: "a file that went", file: "proto/ink.proto", old: head + goes + "message Ink {}\n"},
		{name: "a file that cannot be read", file: "proto/apart.proto", old: apart + "message Apart {}\n", updated: apart + "message Apart {\n"},
		{name: "a field, where another generator wrote code for the file", file: "proto/stamp.proto", old: head + goes + stamp, updated: head + goes + more, ran: []string{"libs/gen/stamp/stamp.pb.validate.go#Stamp.Validate"}},
		{name: "a field, where the generators that are known did", file: "proto/stamp.proto", old: head + goes + stamp, updated: head + goes + more, ran: []string{"libs/gen/stamp/stamp.pb.go#Stamp.GetId", "libs/gen/stamp/stamp_grpc.pb.go#NewStampsClient"}, told: true},
		{name: "an import of a file of another package", file: "proto/apart.proto", old: apart + "message Apart {}\n", updated: apart + "import \"google/protobuf/any.proto\";\nmessage Apart {}\n", told: true},
		{name: "an import that is handed on", file: "proto/apart.proto", old: apart + "message Apart {}\n", updated: apart + "import public \"google/protobuf/any.proto\";\nmessage Apart {}\n"},
		{name: "an import, for a package made of every proto file", file: "proto/apart.proto", old: apart + "message Apart {}\n", updated: apart + "import \"google/protobuf/any.proto\";\nmessage Apart {}\n", config: everyStamp, told: true},
		{name: "a file that came, for a package made of every proto file", file: "proto/apart.proto", updated: apart + "message Apart {}\n", config: everyStamp},
		{name: "a .sql file that no rule places, for a package that is none of the typed queries", file: "db/schema/1.sql", old: "SELECT 1;", updated: "SELECT 2;", config: func(cfg *testimpact.Config) {
			cfg.Generated.From = []string{"db/schema/"}
			queriesConfig(cfg)
		}, told: true},
		{name: "such a file, for a package of the typed queries", file: "db/schema/1.sql", old: "SELECT 1;", updated: "SELECT 2;", links: "libs/stamps/gen", beside: files{"libs/stamps/queries/q.sql": "SELECT 1;"}, config: func(cfg *testimpact.Config) {
			cfg.Generated.From = []string{"db/schema/"}
			queriesConfig(cfg)
		}},
		{name: "such a file, for a package that lies like one of these and has no query file", file: "db/schema/1.sql", old: "SELECT 1;", updated: "SELECT 2;", links: "libs/stamps/gen", beside: files{"libs/apart/queries/q.sql": "SELECT 1;"}, config: func(cfg *testimpact.Config) {
			cfg.Generated.From = []string{"db/schema/"}
			queriesConfig(cfg)
		}, told: true},
		{name: "a proto file that no code is generated from", file: "libs/stamp/testdata/stamp.proto", old: head + goes + stamp, updated: head + "import \"apart.proto\";\n\n" + goes + stamp, told: true},
		{name: "a file of generated.from", file: "tools/template.yaml", old: "a", updated: "b", config: func(cfg *testimpact.Config) { cfg.Generated.From = []string{"tools/template.yaml"} }},
		{name: "a file of generated.fromContaining", file: "tools/stamps.tmpl", old: "a", updated: "b", config: func(cfg *testimpact.Config) { cfg.Generated.FromContaining = []string{"stamps"} }},
		{name: "a file of the typed queries of the package", file: "libs/stamps/queries/q.sql", old: "SELECT 1;", updated: "SELECT 2;", links: "libs/stamps/gen", config: queriesConfig},
		{name: "a file of those of another", file: "libs/apart/queries/q.sql", old: "SELECT 1;", updated: "SELECT 2;", links: "libs/stamps/gen", config: queriesConfig, told: true},
		{name: "a file whose package a part of its path says", file: "libs/stamps/sql/q.sql", old: "SELECT 1;", updated: "SELECT 2;", links: "libs/stamps/gen", config: func(cfg *testimpact.Config) {
			cfg.Generated.Sqlc = &testimpact.Sqlc{QueriesPackage: testimpact.Replace{From: "/sql/", To: "/gen"}}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := "libs/gen/stamp"
			if c.links != "" {
				dir = c.links
			}
			links := []string{"money", "fees", strings.TrimPrefix(dir, "libs/")}
			at := orderChange{
				old:     mergeFiles([]files{c.beside, {"libs/money/money.go": moneyFile, "libs/fees/fees.go": feesFile, "e2e/a/a_test.go": linksLibs(links...), dir + "/made.go": notesStart(path.Base(dir), "made", "errors"), c.file: c.old}}),
				lands:   files{c.file: c.updated},
				updated: files{"libs/fees/fees.go": amountFile},
			}
			in, _, _ := at.input(t)
			if c.config != nil {
				c.config(in.Config)
			}
			in.Map.Funcs = c.ran
			in = withStubs(in)
			picked := len(besideNew(t, in).Picks) > 0
			if picked == c.told {
				t.Errorf("a landing changed %s: the order is told: %v, want %v", c.file, !picked, c.told)
			}
			// The map of that landing, of which nothing was recorded, holds the
			// imports no more where the plan did not take them.
			m := *in.Map
			m.ForgetBuilds(in.Config, in.Since, in.Source)
			if held := len(m.Packages[dir].Builds) > 0; held != c.told {
				t.Errorf("the map of the landing holds the imports: %v, want %v", held, c.told)
			}
			if len(in.Map.Packages[dir].Builds) == 0 {
				t.Errorf("the map before lost the imports too")
			}
			m.ForgetBuilds(nil, nil, in.Source)
			if len(m.Packages[dir].Builds) > 0 {
				t.Errorf("a map of which nothing says the packages of the workspace holds the imports")
			}
		})
	}
}

// withStubs has the input read a few packages of the standard library that hold no
// more than the case needs, and its test binaries link those.
func withStubs(in testimpact.Input) testimpact.Input {
	src, links := in.Source.(anotherGo), map[string][]string{}
	std := []string{"errors", "strconv", "testing"}
	for _, tree := range []map[string]string{src.old, src.updated, src.base} {
		for _, name := range std {
			tree["/"+name+"/s.go"] = "package " + name + "\n\nfunc init() { println() }\n"
		}
	}
	for dir, places := range in.Map.Linked {
		links[dir] = std
		for _, at := range places {
			if linked := in.Map.Paths[at]; strings.HasPrefix(linked, mp) {
				links[dir] = append(slices.Clip(links[dir]), linked)
			}
		}
	}
	in.Map.SetLinked(links)
	in.Source = landedBeyond{beyond{src.source}, src.base}
	return in
}

// everyStamp has libs/gen/stamp import the package of every proto file.
func everyStamp(cfg *testimpact.Config) {
	cfg.Generated.Proto.ImportsEvery = []string{"libs/gen/stamp"}
}

// queriesConfig has the queries of <dir>/queries generated into <dir>/gen.
func queriesConfig(cfg *testimpact.Config) {
	cfg.Generated.Sqlc = &testimpact.Sqlc{Queries: "queries", Gen: "gen"}
}

// A recording reads what a generated package imports in each build of the tests:
// one word for all where every build has its files alike.
func TestTheImportsOfGeneratedCodeAreReadForEachBuildOfTheTests(t *testing.T) {
	t.Parallel()
	system := build.Default.GOOS + "/" + build.Default.GOARCH
	const plain = "package made\n\nimport (\n\t\"fmt\"\n\t_ \"unsafe\"\n\n\t\"example.com/repo/libs/money\"\n)\n"
	for _, c := range []struct {
		name  string
		files map[string]string
		want  []testimpact.BuildImports
	}{
		{"files of every build", map[string]string{"made.pb.go": plain, "made_grpc.pb.go": "package made\n\nimport \"errors\"\n\nfunc init() { register() }\n", "made_test.go": "package made\n\nimport \"os\"\n", "_old.go": "package made\n\nimport \"os\"\n"}, []testimpact.BuildImports{{Imports: []string{"errors", "example.com/repo/libs/money", "fmt"}, Starts: true}}},
		{"an init function that comes to nothing", map[string]string{"made.go": plain + "\nfunc init() {}\n"}, []testimpact.BuildImports{{Imports: []string{"example.com/repo/libs/money", "fmt"}}}},
		{"a file of one build", map[string]string{"made.go": plain, "race.go": "//go:build race\n\npackage made\n\nimport \"os\"\n"}, []testimpact.BuildImports{
			{Builds: []string{system, system + " slow"}, Imports: []string{"example.com/repo/libs/money", "fmt"}},
			{Builds: []string{system + " race", system + " race,slow"}, Imports: []string{"example.com/repo/libs/money", "fmt", "os"}},
		}},
		{"a file of a variant alone", map[string]string{"made.go": "//go:build slow\n\npackage made\n"}, []testimpact.BuildImports{{Builds: []string{system + " slow", system + " race,slow"}, Imports: []string{}}}},
		{"a file that does not parse", map[string]string{"made.go": "package made\n\nfunc {"}, nil},
		{"test files alone", map[string]string{"made_test.go": "package made\n"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cfg := fixtureConfig(t)
			cfg.Variants = []testimpact.Variant{{Name: "slow", Tags: []string{"slow"}}}
			files := map[string][]byte{}
			for name, text := range c.files {
				files[name] = []byte(text)
			}
			got := testimpact.ImportsOfBuilds(cfg, "libs/gen/made", files)
			if !slices.EqualFunc(got, c.want, sameBuilds) {
				t.Errorf("the builds import %+v, want %+v", got, c.want)
			}
		})
	}
}

func sameBuilds(a, b testimpact.BuildImports) bool {
	return a.Starts == b.Starts && slices.Equal(a.Builds, b.Builds) && slices.Equal(a.Imports, b.Imports)
}

// The map keeps what a recording says of generated code: one shard that says it
// is enough, two that do not agree say nothing, and a landing that records
// nothing carries it.
func TestTheMapKeepsTheImportsOfGeneratedCode(t *testing.T) {
	t.Parallel()
	const dir = "libs/gen/made"
	shard := func(test string, builds ...testimpact.BuildImports) *testimpact.Map {
		m := testimpact.Build("c1", "e2e", nil, []testimpact.Recorded{passedTest("e2e/a", test, 10, nil)}, map[string]testimpact.Package{dir: {Builds: builds}, "e2e/a": {Imports: []string{dir}}})
		m.SetLinked(map[string][]string{"e2e/a": {mp + "e2e/a", mp + dir, "testing"}})
		return m
	}
	says, other := testimpact.BuildImports{Imports: []string{"errors"}, Starts: true}, testimpact.BuildImports{Imports: []string{"fmt"}, Starts: true}
	for _, c := range []struct {
		name        string
		first, then *testimpact.Map
		want        []testimpact.BuildImports
	}{
		{"both shards say the same", shard("TestA", says), shard("TestB", says), []testimpact.BuildImports{says}},
		{"one says nothing", shard("TestA"), shard("TestB", says), []testimpact.BuildImports{says}},
		{"they do not agree", shard("TestA", says), shard("TestB", other), nil},
	} {
		merged, err := testimpact.Merge([]*testimpact.Map{c.first, c.then})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := throughFile(t, merged).Packages[dir].Builds; !slices.EqualFunc(got, c.want, sameBuilds) {
			t.Errorf("%s: the map says %+v, want %+v", c.name, got, c.want)
		}
	}
	before, idle := shard("TestA", says), testimpact.Build("c2", "e2e", nil, nil, nil)
	carried, err := testimpact.Carry(fixtureConfig(t), before, idle, false, testsOf(before), func(string) bool { return false }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := carried.Packages[dir].Builds; !slices.EqualFunc(got, []testimpact.BuildImports{says}, sameBuilds) {
		t.Errorf("the carried map says %+v, want %+v", got, says)
	}
}

// throughFile writes a map and reads it again.
func throughFile(t *testing.T, m *testimpact.Map) *testimpact.Map {
	t.Helper()
	var file bytes.Buffer
	if err := m.Write(&file); err != nil {
		t.Fatal(err)
	}
	read, err := testimpact.ReadBytes(file.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return read
}

// counting is a source that counts what a plan asks it for, by what was asked.
type counting struct {
	landedBeyond
	asked map[string]int
}

func (s counting) Outside(importPaths ...string) ([]string, bool) {
	for _, importPath := range importPaths {
		s.asked["look up "+importPath]++
	}
	return s.landedBeyond.Outside(importPaths...)
}

func (s counting) GoFiles(dir string) []string {
	s.asked["list "+dir]++
	return s.landedBeyond.GoFiles(dir)
}

func (s counting) New(file string) []byte {
	s.asked["read "+file]++
	return s.landedBeyond.New(file)
}

func (s counting) Old(file string) []byte {
	s.asked["read as it was "+file]++
	return s.landedBeyond.Old(file)
}

// A workspace has many test binaries that link nearly the same packages. Each of
// these is looked up and read once for a tree, however many of the binaries have
// the order asked: fifty ask the source for no more of them than two do.
func TestAPackageIsReadOnceHoweverManyBinariesLinkIt(t *testing.T) {
	t.Parallel()
	const shared, foreign = 900, 100
	rnd := rand.New(rand.NewPCG(1, 1000))
	tree := map[string]string{"/testing/t.go": "package testing\n\nimport _ \"errors\"\n", "/errors/e.go": "package errors\n\nfunc init() { println() }\n", "libs/late/l.go": "package late\n\nvar Names = map[string]int{\"late\": 1}\n"}
	var all []string
	add := func(importPath, file string, starts bool) {
		text := "package p\n"
		for range min(len(all), 6) {
			if below := all[rnd.IntN(len(all))]; !strings.Contains(text, below) && (strings.HasPrefix(importPath, mp) || !strings.HasPrefix(below, mp)) {
				text += "\nimport _ \"" + below + "\"\n"
			}
		}
		if starts {
			text += "\nfunc init() { println() }\n"
		}
		tree[file], all = text, append(all, importPath)
	}
	for i := range foreign {
		add(fmt.Sprintf("example.org/f%03d", i), fmt.Sprintf("/example.org/f%03d/f.go", i), i%3 == 0)
	}
	for i := range shared {
		add(fmt.Sprintf("%slibs/p%03d", mp, i), fmt.Sprintf("libs/p%03d/p.go", i), i%3 == 0)
	}
	// The importer waits for all that the last package does, which nothing else
	// imports and which does nothing: no two packages that act change places.
	tree["libs/p998/p.go"], tree["libs/p999/p.go"] = "package p\n", "package p\n\nvar Names = map[string]int{\"p\": 1}\n"
	all = append(all, mp+"libs/p998", mp+"libs/p999")
	ask := func(binaries int) map[string]int {
		old := maps.Clone(tree)
		var tests []testimpact.Recorded
		links := map[string][]string{}
		for i := range binaries {
			dir := fmt.Sprintf("e2e/b%02d", i)
			text := "package b\n\nimport (\n\t\"testing\"\n"
			for _, importPath := range all {
				text += "\t_ \"" + importPath + "\"\n"
			}
			old[dir+"/b_test.go"] = text + ")\n\nfunc init() { println() }\n\nfunc TestB(t *testing.T) {}\n"
			tests = append(tests, passedTest(dir, "TestB", 10, nil))
			links[dir] = append([]string{mp + dir, "testing", "errors"}, all...)
		}
		// A landing brought every binary a package, by one that they all link.
		base := treeWith(old, map[string]string{"libs/p998/late.go": blankImports("p", mp+"libs/late")})
		updated := treeWith(base, map[string]string{"libs/p998/p.go": blankImports("p", mp+"libs/p999")})
		m := testimpact.Build("c0", "e2e", nil, tests, importersIn(old))
		m.SetLinked(links)
		src := counting{landedBeyond{beyond{source{old: old, updated: updated}}, base}, map[string]int{}}
		plan := besideNew(t, testimpact.Input{
			Config: fixtureConfig(t), Map: m, Tests: testsOf(m), Source: src,
			Changes: differing(base, updated, old), Since: differing(old, base, old),
			// One selection, and not one for each level (selectPlan).
			Levels: widestByName,
		})
		if len(plan.Picks) > 0 {
			t.Errorf("picked %d tests (%q), want none", len(plan.Picks), reasonsOf(plan)[0])
		}
		maps.DeleteFunc(src.asked, func(what string, _ int) bool { return strings.Contains(what, "e2e/") })
		return src.asked
	}
	two, fifty := ask(2), ask(50)
	if len(two) < shared+foreign {
		t.Fatalf("the plan asked for %d things, want one for each of the packages at least", len(two))
	}
	for _, what := range slices.Sorted(maps.Keys(fifty)) {
		if fifty[what] != two[what] {
			t.Errorf("fifty binaries have the source %s %d times, and two %d times", what, fifty[what], two[what])
		}
		// Once with all that a binary links, and once by itself.
		if strings.HasPrefix(what, "look up ") && fifty[what] > 2 {
			t.Errorf("the source is asked to %s %d times, want no more than twice", what, fifty[what])
		}
	}
}
