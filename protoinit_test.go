// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The cases of this file are changed lookups in the descriptor of a proto
// file whose generated code the tree does not hold: the proto file answers
// for that code. A lookup reaches the tests that read it, the cheapest test
// of each binary that links its package, and the tests that can see what the
// proto file gained; where the proto file does not show that no other test
// can break, it reaches every test of those binaries.

// protoTests are the tests of the fixture, by what each did when it was
// recorded. The binaries of e2e/a and e2e/b link libs/v, which holds the
// lookups; that of e2e/c does not.
//
//	e2e/a TestReads  executed libs/v/v.go Place, which reads the lookup
//	e2e/a TestLists  executed libs/list/list.go See, which each case writes
//	e2e/a TestNear   executed libs/list/near.go Near, beside it
//	e2e/a TestUses   executed code generated from orders.proto
//	e2e/a TestBills  executed code generated from billing.proto, which imports it
//	e2e/a TestMocks  executed code another generator made
//	e2e/a TestOther  executed code generated from typed queries
//	e2e/a TestFast   and e2e/b TestQuick are the cheapest of their binaries
//	e2e/b TestSlow   executed only what every process executes
//	e2e/c TestApart  executed libs/list/list.go See
//
// more are functions that e2e/a TestOther executed too.
func protoMap(more ...string) *testimpact.Map {
	const gen = "gen/orders/v1"
	linked := []string{"libs/v", "libs/list", "libs/z", gen, "gen/billing/v1", "gen/mocks"}
	return testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		passedTest("e2e/a", "TestReads", 30, []string{"libs/v/v.go#Place"}),
		passedTest("e2e/a", "TestLists", 40, []string{"libs/list/list.go#See"}),
		passedTest("e2e/a", "TestNear", 41, []string{"libs/list/near.go#Near"}),
		passedTest("e2e/a", "TestUses", 50, []string{gen + "/orders.pb.go#PlaceRequest.ProtoReflect"}),
		passedTest("e2e/a", "TestBills", 60, []string{"gen/billing/v1/billing.pb.go#Invoice.ProtoReflect"}),
		passedTest("e2e/a", "TestMocks", 61, []string{"gen/mocks/orders.go#Orders.All"}),
		passedTest("e2e/a", "TestFast", 5, []string{"libs/z/z.go#Z"}),
		passedTest("e2e/a", "TestOther", 20, append([]string{"libs/z/z.go#Z", "gen/queries/orders.sql.go#Queries.GetOrder", "gen/queries/db.go#New"}, more...)),
		passedTest("e2e/b", "TestQuick", 10, []string{"libs/z/z.go#Z"}),
		passedTest("e2e/b", "TestSlow", 70, []string{"libs/z/z.go#Z", gen + "/orders.pb.go#init"}),
		passedTest("e2e/c", "TestApart", 1, []string{"libs/list/list.go#See"}),
	}, map[string]testimpact.Package{
		"e2e/a":                  {Imports: append([]string{gen + "/ordersv1connect"}, linked...)},
		"e2e/b":                  {Imports: linked},
		"e2e/c":                  {Imports: []string{"libs/list", gen}},
		"libs/v":                 {Imports: []string{gen, "libs/z"}},
		"libs/list":              {Imports: []string{gen, gen + "/ordersv1connect"}},
		"libs/z":                 {},
		gen:                      {},
		gen + "/ordersv1connect": {Imports: []string{gen}},
		"gen/billing/v1":         {Imports: []string{gen}},
		"gen/mocks":              {},
	})
}

// everyLinker are the tests whose binary links libs/v.
var everyLinker = []string{
	"e2e/a TestBills", "e2e/a TestFast", "e2e/a TestLists", "e2e/a TestMocks", "e2e/a TestNear", "e2e/a TestOther", "e2e/a TestReads", "e2e/a TestUses",
	"e2e/b TestQuick", "e2e/b TestSlow",
}

// protoRoot is the directory of the fixture's proto files, and ordersFile
// the one the cases change.
const (
	protoRoot  = "proto"
	ordersFile = protoRoot + "/orders/v1/orders.proto"
	vFile      = "libs/v/v.go"
	listFile   = "libs/list/list.go"
)

// ordersProto is that file at the map's commit.
const ordersProto = `syntax = "proto3";

package orders.v1;

import "google/protobuf/timestamp.proto";

option go_package = "example.com/repo/gen/orders/v1;ordersv1";

// OrderService takes orders.
service OrderService {
  // Place places one.
  rpc Place(PlaceRequest) returns (PlaceResponse);
}

message PlaceRequest {
  string sku = 1;
  google.protobuf.Timestamp placed_at = 2;
}

message PlaceResponse {}

message parcel {
  string id = 1;
}

enum Way {
  WAY_UNSPECIFIED = 0;
}
`

// The versions of the file after a change.
var (
	// withRPC gained an rpc and its messages.
	withRPC = edited(ordersProto, "returns (PlaceResponse);\n", "returns (PlaceResponse);\n  rpc Track(TrackRequest) returns (TrackResponse);\n") +
		"\nmessage TrackRequest {\n  string id = 1;\n}\n\nmessage TrackResponse {}\n"
	// withField gained a field of a message.
	withField = edited(ordersProto, "placed_at = 2;\n", "placed_at = 2;\n  string gift_note = 3;\n")
	// withKinds gained a message, an enum and a service.
	withKinds = ordersProto + "\nmessage Parcel {}\n\nenum Speed {\n  SPEED_UNSPECIFIED = 0;\n}\n\nservice ReturnService {}\n"
	// withValue is one whose enum gained a value: no addition.
	withValue = edited(ordersProto, "WAY_UNSPECIFIED = 0;\n", "WAY_UNSPECIFIED = 0;\n  WAY_AIR = 1;\n")
)

// edited is text with the one place that holds old changed.
func edited(text, old, updated string) string {
	if strings.Count(text, old) != 1 {
		panic("the text does not hold " + old + " once")
	}
	return strings.Replace(text, old, updated, 1)
}

// lookups is libs/v/v.go: the lookup of Place, which Place reads, and more.
func lookups(more string) string {
	return "package v\n\nimport ordersv1 \"example.com/repo/gen/orders/v1\"\n\n" +
		"var place = ordersv1.File_orders_v1_orders_proto.Services().ByName(\"OrderService\").Methods().ByName(\"Place\")\n\n" +
		"func Place() any { return place }\n" + more
}

// newLookup is libs/v/v.go with a lookup of Track more, which nothing the
// map's commit had reads.
var newLookup = lookups("\nvar track = ordersv1.File_orders_v1_orders_proto.Services().ByName(\"OrderService\").Methods().ByName(\"Track\")\n\nfunc Track() any { return track }\n")

// protoTree is the fixture's tree at the map's commit: no generated code.
func protoTree() map[string]string {
	return map[string]string{
		ordersFile:                        ordersProto,
		"proto/billing/v1/billing.proto":  "syntax = \"proto3\";\npackage billing.v1;\nimport \"orders/v1/orders.proto\";\noption go_package = \"example.com/repo/gen/billing/v1;billingv1\";\nmessage Invoice { orders.v1.PlaceRequest order = 1; Rate rate = 2; }\nmessage Rate {}\n",
		"proto/shipping/v1/shipped.proto": "syntax = \"proto3\";\npackage shipping.v1;\noption go_package = \"example.com/repo/gen/shipping/v1;shippingv1\";\nmessage Shipped {}\n",
		vFile:                             lookups(""),
		listFile:                          "package list\n\nfunc See() {}\n",
		"libs/list/near.go":               "package list\n\nfunc Near() {}\n",
		"libs/z/z.go":                     "package z\n\nfunc Z() {}\n",
		"e2e/a/a_test.go":                 "package a\n\nfunc TestReads(t *testing.T) {}\n\nfunc TestOther(t *testing.T) {}\n",
		"e2e/b/b_test.go":                 "package b\n",
		"e2e/c/c_test.go":                 "package c\n",
	}
}

// fileEdit is a file's version at the map's commit and that of the tree
// under test, "" where a tree has none.
type fileEdit [2]string

// protoCase is a change of the fixture: more are files of both trees that
// stand in for the fixture's or beside them, changed the files of the
// change, and landed those changed between the map's commit and its base.
type protoCase struct {
	more            map[string]string
	changed, landed map[string]fileEdit
	levels          testimpact.Levels
	// executed is a function e2e/a TestOther executed too, opened what it
	// opened when it was recorded, lost the package of a function it executed
	// that the tree no longer has, and embedded what the package libs/z
	// embeds.
	executed, opened, lost, embedded string
	// built are files a build left in the working tree, where git ignores
	// them, shares the state one test process builds for the others, and made
	// the directories the config says generated code stands in.
	built  map[string]string
	shares []testimpact.Share
	made   []string
	// unlisted takes away the listing of the tree's files; unsteady is set
	// where a test executes libs/list/list.go See in one run and not in
	// another.
	unlisted, unsteady bool
}

// builtSource is a source over a working tree that holds more Go files than
// the tree under test, which it lists.
type builtSource struct {
	source
	built map[string]string
}

func (s builtSource) New(file string) []byte {
	if body, ok := s.built[file]; ok {
		return []byte(body)
	}
	return s.source.New(file)
}

func (s builtSource) GoFiles(dir string) []string {
	return append(s.source.GoFiles(dir), source{updated: s.built}.GoFiles(dir)...)
}

// unlistedSource is a source that cannot list the files of the tree.
type unlistedSource struct{ source }

func (unlistedSource) List() ([]string, bool) { return nil, false }

// plan plans the case; the plan picks tests. One that runs only to show whether a
// type written by hand still serves a service of the changed proto file is left
// out: protohand_test.go asks for it.
func (c protoCase) plan(t *testing.T) (picked []string, reasons map[string]string, notes []string) {
	t.Helper()
	plan := c.whole(t)
	plan.Picks = slices.DeleteFunc(plan.Picks, func(pick testimpact.Pick) bool { return strings.Contains(pick.Reason, handWritten) })
	picked, reasons = picksOf(t, plan)
	return picked, reasons, plan.Notes
}

// handWritten is what the reason of such a pick says.
const handWritten = "a type written by hand that serves a service of "

// whole plans the case, with every test it picks.
func (c protoCase) whole(t *testing.T) testimpact.Plan {
	t.Helper()
	cfg := fixtureConfig(t)
	cfg.Generated.Proto.Root = protoRoot
	cfg.Shared, cfg.Generated.Dirs = c.shares, c.made
	old, updated := protoTree(), protoTree()
	maps.Copy(old, c.more)
	maps.Copy(updated, c.more)
	diff := func(files map[string]fileEdit) []testimpact.Change {
		var changes []testimpact.Change
		for _, file := range slices.Sorted(maps.Keys(files)) {
			change := testimpact.Change{Path: file, Status: 'M'}
			delete(old, file)
			delete(updated, file)
			if was := files[file][0]; was != "" {
				old[file] = was
			} else {
				change.Status = 'A'
			}
			if is := files[file][1]; is != "" {
				updated[file] = is
			} else {
				change.Status = 'D'
			}
			changes = append(changes, change)
		}
		return changes
	}
	recorded := protoMap()
	if c.executed != "" {
		recorded = protoMap(c.executed)
	}
	in := testimpact.Input{
		Config: cfg, Map: recorded, Levels: c.levels, BuildList: &testimpact.BuildList{},
		Tests: map[string][]string{
			"e2e/a": {"TestReads", "TestLists", "TestNear", "TestUses", "TestBills", "TestMocks", "TestFast", "TestOther"}, "e2e/b": {"TestQuick", "TestSlow"}, "e2e/c": {"TestApart"},
		},
		Changes: diff(c.changed), Since: diff(c.landed),
	}
	if c.unsteady {
		in.Map.Sometimes = []int{slices.Index(in.Map.Funcs, listFile+"#See")}
	}
	other := slices.IndexFunc(in.Map.Tests, func(test testimpact.Test) bool { return test.Name == "TestOther" })
	if c.opened != "" {
		in.Map.Tests[other].Read = []string{c.opened}
	}
	if c.lost != "" {
		in.Map.Tests[other].Lost = []string{c.lost}
	}
	if c.embedded != "" {
		in.Map.Packages["libs/z"] = testimpact.Package{Embeds: []string{c.embedded}}
	}
	in.Source = builtSource{source{old: old, updated: updated}, c.built}
	if c.unlisted {
		in.Source = unlistedSource{source{old: old, updated: updated}}
	}
	return selectPlan(t, in)
}

func TestALookupInAProtoFileWhoseCodeIsNotInTheTreeIsQuiet(t *testing.T) {
	t.Parallel()
	probes := []string{"e2e/a TestFast", "e2e/b TestQuick"}
	mocks := []string{"e2e/a TestMocks"}
	cases := []struct {
		name string
		protoCase
		// want are the picks beside probes, the cheapest test of each binary.
		want []string
	}{
		{
			name:      "the proto file is as it was",
			protoCase: protoCase{changed: map[string]fileEdit{vFile: {lookups(""), newLookup}}},
		},
		{
			name: "a comment of the proto file changed",
			protoCase: protoCase{changed: map[string]fileEdit{
				vFile:      {lookups(""), newLookup},
				ordersFile: {ordersProto, edited(ordersProto, "// Place places one.", "// Place places an order.")},
			}},
		},
		{
			name:      "the proto file gained the rpc and its messages",
			protoCase: protoCase{changed: map[string]fileEdit{vFile: {lookups(""), newLookup}, ordersFile: {ordersProto, withRPC}}},
			want:      append([]string{"e2e/a TestUses"}, mocks...),
		},
		{
			name:      "the proto file gained a message, an enum and a service",
			protoCase: protoCase{changed: map[string]fileEdit{vFile: {lookups(""), newLookup}, ordersFile: {ordersProto, withKinds}}},
			want:      mocks,
		},
		{
			name:      "a message gained a field: a test that ran code of a file that imports it can see it",
			protoCase: protoCase{changed: map[string]fileEdit{vFile: {lookups(""), newLookup}, ordersFile: {ordersProto, withField}}},
			want:      append([]string{"e2e/a TestBills", "e2e/a TestUses"}, mocks...),
		},
		{
			name: "the lookup that was there changed: its reader runs",
			protoCase: protoCase{changed: map[string]fileEdit{
				vFile:      {lookups(""), edited(lookups(""), "ByName(\"Place\")", "ByName(\"Track\")")},
				ordersFile: {ordersProto, withRPC},
			}},
			want: append([]string{"e2e/a TestReads", "e2e/a TestUses"}, mocks...),
		},
		{
			name: "the rpc landed before the change",
			protoCase: protoCase{
				changed: map[string]fileEdit{vFile: {lookups(""), newLookup}},
				landed:  map[string]fileEdit{ordersFile: {ordersProto, withRPC}},
			},
			want: mocks,
		},
		{
			name: "a Go file landed that cannot see the rpc",
			protoCase: protoCase{
				changed: map[string]fileEdit{vFile: {lookups(""), newLookup}, ordersFile: {ordersProto, withRPC}},
				landed:  map[string]fileEdit{listFile: {"package list\n\nfunc See() {}\n", "package list\n\nfunc See() { println() }\n"}},
			},
			want: append([]string{"e2e/a TestUses"}, mocks...),
		},
		{
			name: "a Go file landed beside what sees the rpc in it, which was there",
			protoCase: protoCase{
				changed: map[string]fileEdit{vFile: {lookups(""), newLookup}, ordersFile: {ordersProto, withRPC}},
				landed:  map[string]fileEdit{listFile: {"package list\n\nfunc See(s service) { s.Methods() }\n", "package list\n\nfunc See(s service) { s.Methods() }\n\nfunc More() {}\n"}},
			},
			want: append([]string{"e2e/a TestLists", "e2e/a TestUses"}, mocks...),
		},
		{
			name: "a Go file of fixtures landed that lists methods, and one a test executed went",
			protoCase: protoCase{
				changed: map[string]fileEdit{vFile: {lookups(""), newLookup}, ordersFile: {ordersProto, withRPC}},
				landed: map[string]fileEdit{
					"libs/z/testdata/a.go": {"", "package a\n\nfunc A(s service) { s.Methods() }\n"},
					"libs/z/old.go":        {"package z\n\nfunc Old() {}\n", ""},
				},
				executed: "libs/z/old.go#Old",
			},
			want: append([]string{"e2e/a TestUses"}, mocks...),
		},
		{
			name: "a test file of the generated package changed, and a fixture beside the proto files",
			protoCase: protoCase{changed: map[string]fileEdit{
				vFile:                          {lookups(""), newLookup},
				ordersFile:                     {ordersProto, withRPC},
				"gen/orders/v1/orders_test.go": {"package ordersv1\n", "package ordersv1\n\nconst a = 1\n"},
				"proto/testdata/options.txt":   {"a\n", "b\n"},
			}},
			want: append([]string{"e2e/a TestUses"}, mocks...),
		},
		{
			name: "the change names the rpc outside the functions of another package: that is judged as any change is",
			protoCase: protoCase{changed: map[string]fileEdit{
				vFile:      {lookups(""), newLookup},
				ordersFile: {ordersProto, withRPC},
				listFile:   {"package list\n\nfunc See() {}\n", "package list\n\nconst call = \"Track\"\n\nfunc See() {}\n"},
			}},
			want: append([]string{"e2e/a TestUses"}, mocks...),
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, reasons, _ := c.plan(t)
			want := slices.Sorted(slices.Values(append(slices.Clone(probes), c.want...)))
			if !slices.Equal(got, want) {
				t.Errorf("picked %q, want %q (reasons %q)", got, want, reasons)
			}
			for _, test := range probes {
				if !strings.HasSuffix(reasons[test], "it only reads the descriptor of a proto file, whose code is generated anew: the cheapest test of its binary") {
					t.Errorf("%s's reason %q, want the cheapest test's", test, reasons[test])
				}
			}
		})
	}
}

// Wherever the proto files do not show that the lookup is quiet, every test
// of the binaries that link its package runs, as it did before the proto
// files were asked, and the plan says what they do not show.
func TestALookupTheProtoFilesDoNotAnswerForReachesEveryTest(t *testing.T) {
	t.Parallel()
	change := func(more map[string]fileEdit) map[string]fileEdit {
		files := map[string]fileEdit{vFile: {lookups(""), newLookup}, ordersFile: {ordersProto, withRPC}}
		maps.Copy(files, more)
		return files
	}
	const billing = "proto/billing/v1/billing.proto"
	billed := protoTree()[billing]
	const quiet = "package list\n\nfunc See() {}\n"
	const imports = "package list\n\nimport ordersv1 \"example.com/repo/gen/orders/v1\"\n\n"
	cases := []struct {
		name string
		protoCase
		// why is part of the note; "" where no proto file is asked.
		why string
	}{
		{
			name:      "the proto file changed in more than what it gained",
			protoCase: protoCase{changed: change(map[string]fileEdit{ordersFile: {ordersProto, withValue}})},
			why:       ordersFile + ` changed in more than what it gained: "enum Way" went, moved or changed`,
		},
		{
			name:      "another proto file did",
			protoCase: protoCase{changed: change(map[string]fileEdit{billing: {billed, edited(billed, "message Rate {}\n", "")}})},
			why:       billing + ` changed in more than what it gained: "message Rate" went, moved or changed`,
		},
		{
			name: "a proto file did that landed before the change",
			protoCase: protoCase{
				changed: map[string]fileEdit{vFile: {lookups(""), newLookup}},
				landed:  map[string]fileEdit{ordersFile: {ordersProto, withValue}},
			},
			why: ordersFile + " changed in more than what it gained",
		},
		{
			name:      "the proto file is new",
			protoCase: protoCase{changed: change(map[string]fileEdit{ordersFile: {"", withRPC}})},
			why:       ordersFile + " is new",
		},
		{
			name:      "a proto file went",
			protoCase: protoCase{changed: change(map[string]fileEdit{billing: {billed, ""}})},
			why:       billing + " is gone",
		},
		{
			name:      "the proto file cannot be read",
			protoCase: protoCase{changed: change(map[string]fileEdit{ordersFile: {ordersProto, withRPC + "message {\n"}})},
			why:       ordersFile + " cannot be read",
		},
		{
			name:      "its version of the map's commit cannot be read",
			protoCase: protoCase{changed: change(map[string]fileEdit{ordersFile: {ordersProto + "}\n", withRPC}})},
			why:       ordersFile + " cannot be read at the map's commit",
		},
		{
			name:      "another proto file cannot be read",
			protoCase: protoCase{more: map[string]string{billing: billed + "?\n"}, changed: change(nil)},
			why:       billing + " cannot be read",
		},
		{
			name:      "a config of the generator changed",
			protoCase: protoCase{changed: change(map[string]fileEdit{"buf.gen.yaml": {"version: v1\n", "version: v2\n"}})},
			why:       "buf.gen.yaml changed, which may say how the code is generated",
		},
		{
			name:      "a file beside the proto files changed",
			protoCase: protoCase{changed: change(map[string]fileEdit{"proto/options.txt": {"a\n", "b\n"}})},
			why:       "proto/options.txt changed, which may say how the code is generated",
		},
		{
			name:      "a version changed, which may be the generator's",
			protoCase: protoCase{changed: change(map[string]fileEdit{"tools/go.mod": {"module tools\n", "module tools\n\ngo 1.25\n"}})},
			why:       "tools/go.mod changed, which may say how the code is generated",
		},
		{
			name:      "a Go file of the generated package changed",
			protoCase: protoCase{changed: change(map[string]fileEdit{"gen/orders/v1/more.go": {"package ordersv1\n\nconst A = 1\n", "package ordersv1\n\nconst A = 2\n"}})},
			why:       "gen/orders/v1/more.go changed, a Go file of the generated package",
		},
		{
			name:      "two proto files may make the variable",
			protoCase: protoCase{more: map[string]string{"proto/old/orders/v1/orders.proto": ordersProto}, changed: map[string]fileEdit{vFile: {lookups(""), newLookup}}},
		},
		{
			name: "no proto file makes the variable",
			protoCase: protoCase{changed: change(map[string]fileEdit{
				vFile: {lookups(""), lookups("\nvar track = ordersv1.File_orders_v1_track_proto.Services()\n")},
			})},
		},
		{
			name: "the package the lookup names is no proto file's",
			protoCase: protoCase{changed: change(map[string]fileEdit{
				vFile: {lookups(""), edited(newLookup, "gen/orders/v1\"", "gen/orders/v2\"")},
			})},
		},
		{
			name: "a Go file of the generated package does not parse, so it may declare the variable",
			protoCase: protoCase{
				more:    map[string]string{"gen/orders/v1/more.go": "package ordersv1\n\nfunc {\n"},
				changed: change(nil),
			},
		},
		{
			name: "Go files of the generated package declare the variable, each in its own way",
			protoCase: protoCase{
				more: map[string]string{
					"gen/orders/v1/some_linux.go": "package ordersv1\n\nvar File_orders_v1_orders_proto = some(1)\n",
					"gen/orders/v1/some_other.go": "//go:build !linux\n\npackage ordersv1\n\nvar File_orders_v1_orders_proto = some(2)\n",
				},
				changed: change(nil),
			},
		},
		{
			name: "what came has the name of a type the file used",
			protoCase: protoCase{changed: change(map[string]fileEdit{
				ordersFile: {ordersProto, withRPC + "message Timestamp {}\n"},
			})},
			why: ordersFile + " gained the message Timestamp, a word " + ordersFile + " held already",
		},
		{
			name: "what came has the name of a type a file that imports it used",
			protoCase: protoCase{changed: change(map[string]fileEdit{
				ordersFile: {ordersProto, withRPC + "enum Rate { RATE_UNSPECIFIED = 0; }\n"},
			})},
			why: ordersFile + " gained the enum Rate, a word " + billing + " held already",
		},
		{
			name: "a file that imports it cannot be read at the map's commit",
			protoCase: protoCase{changed: change(map[string]fileEdit{
				billing: {billed + "}\n", billed},
			})},
			why: billing + " cannot be read at the map's commit",
		},
		{
			name: "a message gained a field whose generated type has another name",
			protoCase: protoCase{changed: change(map[string]fileEdit{
				ordersFile: {ordersProto, edited(ordersProto, "message parcel {\n", "message parcel {\n  string to = 2;\n")},
			})},
			why: ordersFile + " gained the field to of parcel, which the generated code names otherwise",
		},
		{
			name: "a message gained a field that takes the Go name of one it had",
			protoCase: protoCase{changed: change(map[string]fileEdit{
				ordersFile: {ordersProto, edited(ordersProto, "string sku = 1;\n", "string get_sku = 3;\n  string sku = 1;\n")},
			})},
			why: ordersFile + " changed in more than what it gained: the field get_sku came beside sku, which the generated code may name otherwise by now",
		},
		{
			name: "a message gained a field, and a file that imports it says not where its code goes",
			protoCase: protoCase{
				more:    map[string]string{billing: edited(billed, "example.com/repo/", "example.com/other/")},
				changed: change(map[string]fileEdit{ordersFile: {ordersProto, withField}}),
			},
			why: billing + ", which imports " + ordersFile + ", names no go_package of the workspace",
		},
		{
			name: "code that lists the methods landed since the map's commit",
			protoCase: protoCase{
				changed: change(nil),
				landed:  map[string]fileEdit{listFile: {quiet, imports + "func See() { ordersv1.File_orders_v1_orders_proto.Services().ByName(\"OrderService\").Methods() }\n"}},
			},
			why: "a declaration of " + listFile + " landed since the map's commit and lists what a descriptor or a type holds (Methods)",
		},
		{
			name: "code that names the message that gained a field landed since",
			protoCase: protoCase{
				changed: change(map[string]fileEdit{ordersFile: {ordersProto, withField}}),
				landed:  map[string]fileEdit{listFile: {quiet, imports + "func See() any { return &ordersv1.PlaceRequest{} }\n"}},
			},
			why: "a declaration of " + listFile + " landed since the map's commit and names PlaceRequest, whose generated type grew",
		},
		{
			name: "a test file that lists the methods landed since",
			protoCase: protoCase{
				changed: change(nil),
				landed:  map[string]fileEdit{"e2e/b/b_test.go": {"package b\n", "package b\n\nfunc count(s service) int { return s.Methods().Len() }\n"}},
			},
			why: "a declaration of e2e/b/b_test.go landed since the map's commit",
		},
		{
			name: "a file landed since that does not parse and may list them",
			protoCase: protoCase{
				changed: change(nil),
				landed:  map[string]fileEdit{listFile: {quiet, "package list\n\nfunc See() { x.Methods()\n"}},
			},
			why: listFile + ", which landed since the map's commit, does not parse",
		},
		{
			name:      "the files of the tree cannot be listed",
			protoCase: protoCase{changed: change(nil), unlisted: true},
			why:       "the files of the tree cannot be listed",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, reasons, notes := c.plan(t)
			for _, test := range everyLinker {
				if !slices.Contains(got, test) {
					t.Errorf("%s is not picked (picked %q)", test, got)
				}
			}
			if reason := reasons["e2e/b TestSlow"]; !strings.Contains(reason, "its binary links the package libs/v, and the initialiser of ") {
				t.Errorf("reason %q, want the lookup's", reason)
			}
			noted := slices.IndexFunc(notes, func(note string) bool {
				return strings.Contains(note, "the proto files do not show that it reaches no other test: ")
			})
			switch {
			case c.why == "" && noted >= 0:
				t.Errorf("note %q, want none", notes[noted])
			case c.why != "" && (noted < 0 || !strings.Contains(notes[noted], ": "+c.why)):
				t.Errorf("notes %q, want one that says %q", notes, c.why)
			}
		})
	}
}

// What the proto file gained can be met by code that does not name it. The
// function See is such code in some of the cases, and the test that executed
// it runs; in the others it only looks like it.
func TestCodeThatCanSeeWhatAProtoFileGainedKeepsItsTests(t *testing.T) {
	t.Parallel()
	const imports = "package list\n\nimport (\n\tordersv1 \"example.com/repo/gen/orders/v1\"\n\t\"example.com/repo/gen/orders/v1/ordersv1connect\"\n\t\"google.golang.org/protobuf/reflect/protoreflect\"\n)\n\n"
	see := func(body string) string {
		return imports + "func See(d protoreflect.FileDescriptor, x any) {\n\t" + body + "\n}\n"
	}
	const service = `d.Services().ByName("OrderService")`
	// handing is a function that hands a descriptor on: d is one, all are
	// some, and to is a value of a type its text does not show.
	handing := func(body string) string {
		return "package list\n\nimport (\n\t\"example.com/other/docs\"\n\tordersv1 \"example.com/repo/gen/orders/v1\"\n\tpr \"google.golang.org/protobuf/reflect/protoreflect\"\n\t\"google.golang.org/protobuf/reflect/protoregistry\"\n)\n\n" +
			"func See(d pr.FileDescriptor, all []pr.FileDescriptor, x any, to writer) {\n\t" + body + "\n}\n"
	}
	const docs, method = "hands a descriptor to example.com/other/docs", "hands a descriptor to the method "
	const paged = "package list\n\nimport (\n\t\"example.com/other/docs\"\n\tpr \"google.golang.org/protobuf/reflect/protoreflect\"\n)\n\n"
	type seeing struct {
		name string
		// gained is the proto file after the change, withRPC where it is "".
		gained string
		list   string
		// beside is the package's other file, near.go, and z the file of
		// another package.
		beside, z string
		// how is how the test sees what came; "" where it cannot. all is set
		// where every test whose binary links the package can, near where
		// those that executed the package may.
		how       string
		all, near bool
	}
	cases := []seeing{
		{name: "it lists the methods of a service", list: see(service + ".Methods()"), how: "lists what a descriptor or a type holds (Methods)"},
		{name: "it keeps the list, and more than looks in it", list: see("m := " + service + ".Methods()\n\tm.ByName(\"Place\")\n\t_ = m.Len()"), how: "(Methods)"},
		{name: "it hands the list on", list: see("use(" + service + ".Methods())"), how: "(Methods)"},
		{name: "it hands the method that lists on", list: see("use(" + service + ".Methods)"), how: "hands on what lists a descriptor or a type (Methods)"},
		{
			name: "it hands on the method of a descriptor it has by its variable alone",
			list: "package list\n\nimport ordersv1 \"example.com/repo/gen/orders/v1\"\n\nfunc See() { use(ordersv1.File_orders_v1_orders_proto.Messages) }\n",
			how:  "hands on what lists a descriptor or a type (Messages)",
		},
		{name: "it hands on the method of a value beside messages", list: "package list\n\nimport \"google.golang.org/protobuf/proto\"\n\nfunc See(m proto.Message, d service) { use(m, d.Methods) }\n", how: "hands on what lists a descriptor or a type (Methods)"},
		{name: "it counts the methods of a Go type", list: "package list\n\nimport \"reflect\"\n\nfunc See(x any) int { return reflect.TypeOf(x).NumMethod() }\n", how: "(NumMethod)"},
		{name: "it asks a server what it serves", list: "package list\n\nfunc See(s server) { s.GetServiceInfo() }\n", how: "(GetServiceInfo)"},
		{name: "it reads the methods of a service as gRPC has them, a field", list: "package list\n\nimport ordersv1 \"example.com/repo/gen/orders/v1\"\n\nfunc See() (names []string) {\n\tfor _, m := range ordersv1.OrderService_ServiceDesc.Methods {\n\t\tnames = append(names, m.MethodName)\n\t}\n\treturn names\n}\n", how: "reads or hands on what lists a descriptor or a type (Methods)"},
		{name: "it counts its streams", list: "package list\n\nfunc See(s service) int { return len(s.Streams) }\n", how: "reads or hands on what lists a descriptor or a type (Streams)"},
		{name: "it lists the messages of a file", list: see("d.Messages()"), how: "(Messages)"},
		{name: "it lists the messages of the registry", list: "package list\n\nfunc See(r registry) { r.RangeMessages(nil) }\n", how: "(RangeMessages)"},
		{name: "it counts them", list: "package list\n\nfunc See(r registry) { r.NumMessages() }\n", how: "(NumMessages)"},
		{name: "it lists the files of the registry", list: "package list\n\nfunc See(r registry) { r.RangeFiles(nil) }\n", how: "(RangeFiles)"},
		{name: "it lists those of a package", list: "package list\n\nfunc See(r registry) { r.RangeFilesByPackage(\"orders.v1\", nil) }\n", how: "(RangeFilesByPackage)"},
		{name: "it asks a declaration's place", list: see(service + ".Index()"), how: "(Index)"},
		{name: "it turns the descriptor into a message", list: "package list\n\nimport \"google.golang.org/protobuf/reflect/protodesc\"\n\nfunc See(d any) { protodesc.ToFileDescriptorProto(d) }\n", how: "hands descriptors to google.golang.org/protobuf/reflect/protodesc"},
		{name: "it hands it to a library of reflection under another name", list: "package list\n\nimport about \"connectrpc.com/grpcreflect\"\n\nfunc See(d any) { about.NewReflector(d) }\n", how: "hands descriptors to connectrpc.com/grpcreflect"},
		{name: "it hands a server to another package of that library", list: "package list\n\nimport \"connectrpc.com/vanguard/vanguardgrpc\"\n\nfunc See(s any) { vanguardgrpc.NewTranscoder(s) }\n", how: "hands descriptors to connectrpc.com/vanguard/vanguardgrpc"},
		{name: "it hands on a list whose dot ends the line above", list: see(service + ".\n\t\tMethods"), how: "reads or hands on what lists a descriptor or a type (Methods)"},
		{name: "it hands a message to a library whose expressions name types", list: "package list\n\nimport \"cel.dev/cel-go/cel\"\n\nfunc See(m any) { cel.Types(m) }\n"},
		{name: "it hands the descriptor to a library that may list it", list: "package list\n\nimport (\n\t\"example.com/other/docs\"\n\tordersv1 \"example.com/repo/gen/orders/v1\"\n)\n\nfunc See() { docs.Write(nil, ordersv1.File_orders_v1_orders_proto) }\n", how: "hands a descriptor to example.com/other/docs"},
		{name: "it hands on one it was given, to a library of another version", list: "package list\n\nimport (\n\t\"example.com/other/go-docs/v2\"\n\tpr \"google.golang.org/protobuf/reflect/protoreflect\"\n)\n\nfunc See(d pr.ServiceDescriptor) { docs.Write(d) }\n", how: "hands a descriptor to example.com/other/go-docs/v2"},
		{name: "it hands on one of some it was given", list: "package list\n\nimport (\n\t\"gopkg.in/docs.v3\"\n\tpr \"google.golang.org/protobuf/reflect/protoreflect\"\n)\n\nfunc See(all ...pr.FileDescriptor) {\n\tfor _, d := range all {\n\t\tdocs.Write(d)\n\t}\n}\n", how: "hands a descriptor to gopkg.in/docs.v3"},
		{name: "it hands on the one of a message", list: "package list\n\nimport \"example.com/other/docs\"\n\nfunc See(m message) { docs.Write([]any{m.ProtoReflect().Descriptor()}) }\n", how: "hands a descriptor to example.com/other/docs"},
		{name: "it hands on a list it was given", list: "package list\n\nimport (\n\t\"example.com/other/docs\"\n\tpr \"google.golang.org/protobuf/reflect/protoreflect\"\n)\n\nfunc See(all pr.MethodDescriptors) { docs.Write(all) }\n", how: "hands a descriptor to example.com/other/docs"},
		{name: "a declaration outside the functions hands on one it keeps", list: "package list\n\nimport (\n\t\"example.com/other/docs\"\n\tpr \"google.golang.org/protobuf/reflect/protoreflect\"\n)\n\nvar (\n\tall []pr.FileDescriptor\n\ttext = docs.Text(all)\n)\n\nfunc See() {}\n", how: "hands a descriptor to example.com/other/docs", all: true},
		{name: "it writes one to a text", list: "package list\n\nimport \"fmt\"\n\nfunc See(m message) string { return fmt.Sprint(m.ProtoReflect().Descriptor()) }\n", how: "hands a descriptor to fmt"},
		{name: "it hands one to a method of a value of a library", list: handing("out := docs.New()\n\tout.Write(ordersv1.File_orders_v1_orders_proto)"), how: docs},
		{name: "it hands one to a method of a value of a library it makes there", list: handing("(&docs.Writer{}).Write(d)"), how: docs},
		{name: "it hands one to a function of a library under its own name", list: handing("write := docs.Write\n\twrite(d)"), how: docs},
		{name: "it hands one to a function a library returns", list: handing("docs.Writer(x)(d)"), how: docs},
		{name: "it sets a field of a value of a library to one", list: handing("out := docs.New()\n\tout.File = d\n\tout.Render()"), how: docs},
		{name: "it sets a variable of a library to one", list: handing("docs.File = d"), how: docs},
		{name: "it hands one to a method of a variable of a library's type", list: handing("var out docs.Writer = first()\n\tout.Write(d)"), how: docs},
		{name: "it hands one to a method of a variable a library sets", list: handing("var out = docs.New()\n\tout.Write(d)"), how: docs},
		{name: "it hands one to a method of a value of a library it was given", list: "package list\n\nimport (\n\t\"example.com/other/docs\"\n\tpr \"google.golang.org/protobuf/reflect/protoreflect\"\n)\n\nfunc See(to *docs.Writer, d pr.FileDescriptor) { to.With(nil).Write(d) }\n", how: docs},
		{name: "it hands one to a method of a value whose type does not show", list: handing("to.Write(d)"), beside: "package list\n\nfunc Write(d pr.FileDescriptor) {}\n\nfunc Near() {}\n", how: method + "Write"},
		{name: "it hands one to a method a type of the workspace has from elsewhere", list: "package list\n\nimport (\n\t\"example.com/repo/libs/z\"\n\tpr \"google.golang.org/protobuf/reflect/protoreflect\"\n)\n\nfunc See(to *z.Writer, d pr.FileDescriptor) { to.Write(d) }\n", how: method + "Write"},
		{name: "it hands one to a method of a value whose type shows twice", list: "package list\n\nimport (\n\t\"connectrpc.com/connect\"\n\t\"example.com/other/docs\"\n\tpr \"google.golang.org/protobuf/reflect/protoreflect\"\n)\n\nfunc See(d pr.FileDescriptor) {\n\tfirst(func(to *docs.Writer) { to.Write(d) })\n\tthen(func(to *connect.Server) {})\n}\n", how: method + "Write"},
		{name: "it hands one to a method of a value named as a package that lists nothing", list: "package list\n\nimport (\n\t\"connectrpc.com/connect\"\n\tpr \"google.golang.org/protobuf/reflect/protoreflect\"\n)\n\nfunc See(connect writer, d pr.FileDescriptor) { connect.Write(d) }\n", how: method + "Write"},
		{name: "it renders a template with one", list: handing("to.Execute(x, d)"), how: method + "Execute"},
		{name: "it renders a template with what may hold one", list: "package list\n\nfunc See(x any) { page.Execute(os.Stdout, x) }\n", how: "renders a template (Execute)"},
		{name: "it renders one of some templates", list: "package list\n\nfunc See(x any) { pages.ExecuteTemplate(os.Stdout, \"orders\", x) }\n", how: "renders a template (ExecuteTemplate)"},
		{name: "it hands the registry of files to a library", list: handing("docs.Validate(protoregistry.GlobalFiles)"), how: docs},
		{name: "it hands the registry of types to a library", list: handing("docs.Validate(protoregistry.GlobalTypes)"), how: docs},
		{name: "it hands on a registry it was given", list: "package list\n\nimport (\n\t\"example.com/other/docs\"\n\t\"google.golang.org/protobuf/reflect/protoregistry\"\n)\n\nfunc See(files *protoregistry.Files) { docs.Validate(files) }\n", how: docs},
		{name: "it hands on a registry of types it was given", list: "package list\n\nimport (\n\t\"example.com/other/docs\"\n\t\"google.golang.org/protobuf/reflect/protoregistry\"\n)\n\nfunc See(types *protoregistry.Types) { docs.Validate(types) }\n", how: docs},
		{name: "it hands gRPC's descriptor of the service to a server", list: "package list\n\nimport ordersv1 \"example.com/repo/gen/orders/v1\"\n\nfunc See(s server, x any) { s.RegisterService(&ordersv1.OrderService_ServiceDesc, x) }\n", how: method + "RegisterService"},
		{name: "it hands on gRPC's descriptor of a service it was given", list: "package list\n\nimport \"google.golang.org/grpc\"\n\nfunc See(s server, d *grpc.ServiceDesc, x any) { s.RegisterService(d, x) }\n", how: method + "RegisterService"},
		{name: "it hands one on in a field", list: handing("docs.Write(docs.Options{File: d})"), how: docs},
		{name: "it makes a value of a library that has one", list: handing("use(&docs.Page{File: d})"), how: docs},
		{name: "it hands on a value a field of which it sets to one", list: handing("var o options\n\to.File = d\n\tdocs.Write(o)"), how: docs},
		{name: "it hands on the field it sets to one", list: handing("var o options\n\to.File = d\n\tdocs.Write(o.File)"), how: docs},
		{name: "it hands one on under a name it gives another value too", list: handing("docs.Write(d)\n\tfor _, d := range names() {\n\t\tuse(d)\n\t}"), how: docs},
		{name: "it hands on a map it puts one in", list: handing("files := map[string]any{}\n\tfiles[\"orders\"] = d\n\tdocs.Write(files)"), how: docs},
		{name: "it hands one on as any value", list: handing("docs.Write(any(d))"), how: docs},
		{name: "it hands one on in a list with one more", list: handing("docs.Write(append([]any{}, d)...)"), how: docs},
		{name: "it hands on the first of some", list: handing("docs.Write(all[0])"), how: docs},
		{name: "it hands on what it takes for one", list: handing("docs.Write(x.(pr.FileDescriptor))"), how: docs},
		{name: "it hands one on as what else it is", list: handing("docs.Write(d.(documented))"), how: docs},
		{name: "it hands on a list of some it does not know", list: handing("docs.Write([]pr.FileDescriptor{first()})"), how: docs},
		{name: "it hands on what a pointer to one points to", list: handing("p := &d\n\tdocs.Write(*p)"), how: docs},
		{name: "it hands on what a sequence of them yields", list: "package list\n\nimport (\n\t\"example.com/other/docs\"\n\tpr \"google.golang.org/protobuf/reflect/protoreflect\"\n)\n\nfunc See(all iter.Seq[pr.FileDescriptor]) {\n\tfor d := range all {\n\t\tdocs.Write(d)\n\t}\n}\n", how: docs},
		{name: "it hands one to a function it gives a type", list: handing("docs.Write[any](d)"), how: docs},
		{name: "it hands one to a function it gives types", list: handing("docs.Write[any, string](d)"), how: docs},
		{name: "it hands on what declares a method", list: "package list\n\nimport (\n\t\"example.com/other/docs\"\n\t\"example.com/repo/libs/z\"\n)\n\nfunc See() { docs.Write(z.Method.Parent()) }\n", how: docs},
		{
			name:   "it hands on one another file of its package keeps",
			list:   "package list\n\nimport \"example.com/other/docs\"\n\nfunc See() { docs.Write(orders) }\n",
			beside: "package list\n\nimport ordersv1 \"example.com/repo/gen/orders/v1\"\n\nvar orders = service\n\nvar service = ordersv1.File_orders_v1_orders_proto.Services().ByName(\"OrderService\")\n\nfunc Near() {}\n", how: docs,
		},
		{
			name:   "it hands on one a function of its package returns",
			list:   "package list\n\nimport \"example.com/other/docs\"\n\nfunc See() { docs.Write(orders()) }\n",
			beside: "package list\n\nimport pr \"google.golang.org/protobuf/reflect/protoreflect\"\n\nfunc orders() pr.FileDescriptor { return nil }\n\nfunc Near() {}\n", how: docs,
		},
		{
			name:   "it hands on one its package looks up over two lines",
			list:   "package list\n\nimport \"example.com/other/docs\"\n\nfunc See() { docs.Write(place) }\n",
			beside: "package list\n\nvar place = methods.\n\tByName(\"Place\")\n\nfunc Near() {}\n", how: docs,
		},
		{
			name: "it hands on one another package keeps",
			list: "package list\n\nimport (\n\t\"example.com/other/docs\"\n\t\"example.com/repo/libs/z\"\n)\n\nfunc See() { docs.Write(z.Service) }\n",
			z:    "package z\n\nimport ordersv1 \"example.com/repo/gen/orders/v1\"\n\nvar Service = ordersv1.File_orders_v1_orders_proto.Services().ByName(\"OrderService\")\n\nfunc Z() {}\n", how: docs,
		},
		{
			name:   "it hands on one of another package under its own name",
			list:   "package list\n\nimport \"example.com/other/docs\"\n\nfunc See() { docs.Write(service) }\n",
			beside: "package list\n\nimport \"example.com/repo/libs/z\"\n\nvar service = []any{z.Service, z.Service.ParentFile()}\n\nfunc Near() {}\n",
			z:      "package z\n\nimport ordersv1 \"example.com/repo/gen/orders/v1\"\n\nvar Service = ordersv1.File_orders_v1_orders_proto.Services().ByName(\"OrderService\")\n\nfunc Z() {}\n", how: docs,
		},
		{name: "it hands on a field of a type of its own", list: paged + "func See() {\n\ttype page struct{ file pr.FileDescriptor }\n\tdocs.Write(first(page{}).file)\n}\n", how: docs},
		{name: "it hands on a field of a type of its file", list: paged + "type page struct{ file pr.FileDescriptor }\n\nfunc See(p page) { docs.Write(p.file) }\n", how: docs},
		{name: "it hands on a field of a type of its package", list: paged + "func See(p page) { docs.Write(p.file) }\n", beside: "package list\n\ntype page struct{ file pr.FileDescriptor }\n\nfunc Near() {}\n", how: docs},
		{name: "it hands on such a field beside a value of its name", list: paged + "func See(p page, file string) { docs.Write(p.file) }\n", beside: "package list\n\ntype page struct{ file pr.FileDescriptor }\n\nfunc Near() {}\n", how: docs},
		{name: "it hands on what a method of its package returns", list: paged + "func See(p page) { docs.Write(p.of()) }\n", beside: "package list\n\nfunc (p page) of() pr.FileDescriptor { return nil }\n\nfunc Near() {}\n", how: docs},
		{name: "it hands on what a method of an interface returns", list: paged + "func See(p page) { docs.Write(p.of()) }\n", beside: "package list\n\ntype page interface{ of() pr.FileDescriptor }\n\nfunc Near() {}\n", how: docs},
		{name: "it hands on a field of a type of another package", list: "package list\n\nimport (\n\t\"example.com/other/docs\"\n\t\"example.com/repo/libs/z\"\n)\n\nfunc See(p z.Page) { docs.Write(p.Orders) }\n", z: "package z\n\ntype Page struct{ Orders pr.FileDescriptor }\n\nfunc Z() {}\n", how: docs},
		{name: "it hands on what a method of another package returns", list: "package list\n\nimport (\n\t\"example.com/other/docs\"\n\t\"example.com/repo/libs/z\"\n)\n\nfunc See() { docs.Write(z.Track.Orders()) }\n", z: "package z\n\nfunc (v Verb) Orders() pr.FileDescriptor { return nil }\n\nfunc Z() {}\n", how: docs},
		{name: "it hands one on to a method of its own name", list: "package list\n\nimport pr \"google.golang.org/protobuf/reflect/protoreflect\"\n\nfunc (r relay) See(d pr.FileDescriptor) {}\n\nfunc See(r relay, d pr.FileDescriptor) { r.next.See(d) }\n", how: method + "See"},
		{name: "it has the rpc's path in a text", list: "package list\n\nfunc See() string { return \"/orders.v1.OrderService/Track\" }\n", how: "holds the name Track in a text"},
		{name: "it has the message's name in a raw text", list: "package list\n\nfunc See() string { return `a TrackRequest` }\n", how: "holds the name TrackRequest in a text"},
		{name: "it has the rpc's name behind a tab in a text", list: "package list\n\nfunc See() string { return \"calls:\\n\\tTrack\\n\" }\n", how: "holds the name Track in a text"},
		{name: "it has the rpc's name in a pattern", list: "package list\n\nfunc See() any { return match(`\\bTrack\\b`) }\n", how: "holds the name Track in a text"},
		{name: "it hands the service's name to a library that serves all of it", list: "package list\n\nimport \"connectrpc.com/vanguard\"\n\nfunc See(h any) { vanguard.NewService(\"orders.v1.OrderService\", h) }\n", how: "hands descriptors to connectrpc.com/vanguard"},
		{name: "it names a file of generated messages", list: "package list\n\nfunc See() string { return read(\"orders.pb.go\") }\n", how: "holds the name .pb in a text"},
		{name: "it names a file of a generated service", list: "package list\n\nfunc See() string { return read(`orders.connect.go`) }\n", how: "holds the name .connect.go in a text"},
		{name: "it names a set of descriptors", list: "package list\n\nfunc See() string { return read(\"build/api.binpb\") }\n", how: "holds the name .binpb in a text"},
		{name: "it names one as protoc's own tools do", list: "package list\n\nfunc See() string { return read(\"build/api.protoset\") }\n", how: "holds the name .protoset in a text"},
		{name: "it names a file in a directory of generated code", list: "package list\n\nfunc See() string { return read(\"../../gen/api.json\") }\n", how: "holds the name ../../gen/api.json in a text"},
		{name: "a command it runs names one", list: "package list\n\nfunc See() { run(\"sort <gen/api.json --output=gen\") }\n", how: "holds the name gen/api.json in a text"},
		{name: "it names the package of the generated code", list: "package list\n\nfunc See() string { return load(\"example.com/repo/gen/orders/v1\") }\n", how: "holds the name orders/v1 in a text"},
		{name: "it keeps such a call in a list", list: "package list\n\nfunc See() []string { return []string{\"go\", \"build\", \"./cmd/shop\"} }\n", how: "runs the go command, which reads generated code"},
		{name: "it runs the go command with arguments of its caller", list: "package list\n\nimport \"os/exec\"\n\nfunc See(args ...string) { exec.Command(\"go\", args...) }\n", how: "runs the go command, which reads generated code"},
		{name: "it runs it under a context", list: "package list\n\nimport \"os/exec\"\n\nfunc See(args ...string) { exec.CommandContext(ctx, \"go\", args...) }\n", how: "runs the go command, which reads generated code"},
		{name: "it looks the go command up", list: "package list\n\nimport \"os/exec\"\n\nfunc See() { exec.LookPath(\"go\") }\n", how: "runs the go command, which reads generated code"},
		{name: "it loads Go packages", list: "package list\n\nimport \"golang.org/x/tools/go/packages\"\n\nfunc See(c any) { packages.Load(c, paths()...) }\n", how: "reads Go packages by golang.org/x/tools/go/packages"},
		{name: "it follows the imports of Go packages", list: "package list\n\nimport \"go/build\"\n\nfunc See(p string) { build.Import(p, \".\", 0) }\n", how: "reads Go packages by go/build"},
		{name: "it reads the types of Go packages", list: "package list\n\nimport \"go/importer\"\n\nfunc See() { importer.Default() }\n", how: "reads Go packages by go/importer"},
		{name: "it asks whether a value serves the service that grew", list: see("_, _ = x.(ordersv1connect.OrderServiceHandler)"), how: "uses OrderServiceClient, OrderServiceHandler, OrderServiceServer"},
		{name: "it asks so of the interface another generator makes", list: see("_, _ = x.(ordersv1.OrderServiceServer)"), how: "uses OrderServiceClient, OrderServiceHandler, OrderServiceServer"},
		{name: "it asks so of the client", list: see("_, _ = x.(ordersv1connect.OrderServiceClient)"), how: "uses OrderServiceClient, OrderServiceHandler, OrderServiceServer"},
		{name: "it asks for the Go method of an rpc whose name starts small", gained: strings.Replace(withRPC, "rpc Track(", "rpc track(", 1), list: "package list\n\nfunc See(x value) any { return x.MethodByName(\"Track\") }\n", how: "holds the name Track in a text"},
		{name: "it has the path of such an rpc", gained: strings.Replace(withRPC, "rpc Track(", "rpc track(", 1), list: "package list\n\nfunc See() string { return \"/orders.v1.OrderService/track\" }\n", how: "holds the name track in a text"},
		{name: "a declaration outside the functions lists the methods", list: imports + "var all = ordersv1.File_orders_v1_orders_proto.Services().ByName(\"OrderService\").Methods()\n\nfunc See() {}\n", how: "a declaration of " + listFile + " outside its functions lists", all: true},
		{name: "a declaration outside the functions has the rpc's name", list: "package list\n\nconst call = \"Track\"\n\nfunc See() {}\n", how: "a declaration of " + listFile + " outside its functions holds the name Track in a text", all: true},
		{name: "the file does not parse and may list them", list: "package list\n\nfunc See(s service) { s.Methods()\n", how: "whose file " + listFile + " does not parse at the map's commit", all: true},

		{name: "the file gained an enum, and it lists the enums", gained: withKinds, list: see("d.Enums()"), how: "(Enums)"},
		{name: "the file gained an enum, and it lists those of the registry", gained: withKinds, list: "package list\n\nfunc See(r registry) { r.RangeEnums(nil) }\n", how: "(RangeEnums)"},
		{name: "the file gained an enum, and it counts them", gained: withKinds, list: "package list\n\nfunc See(r registry) { r.NumEnums() }\n", how: "(NumEnums)"},
		{name: "the file gained a service, and it lists the services", gained: withKinds, list: see("d.Services()"), how: "(Services)"},

		{name: "a message gained a field, and it lists the fields", gained: withField, list: see("d.Messages().ByName(\"PlaceRequest\").Fields()"), how: "(Fields)"},
		{name: "a message gained a field, and it lists the oneofs", gained: withField, list: see("d.Messages().ByName(\"PlaceRequest\").Oneofs()"), how: "(Oneofs)"},
		{name: "a message gained a field, and it asks for a field by its number", gained: withField, list: see("d.Messages().ByName(\"PlaceRequest\").Fields().ByNumber(3)"), how: "(Fields)"},
		{name: "a message gained a field, and it counts those of a Go type", gained: withField, list: "package list\n\nimport \"reflect\"\n\nfunc See(x any) int { return reflect.TypeOf(x).NumField() }\n", how: "(NumField)"},
		{name: "a message gained a field, and it lists those of a Go type", gained: withField, list: "package list\n\nimport \"reflect\"\n\nfunc See(x any) { reflect.VisibleFields(reflect.TypeOf(x)) }\n", how: "(VisibleFields)"},
		{name: "a message gained a field, and it writes those that are not set", gained: withField, list: "package list\n\nimport \"google.golang.org/protobuf/encoding/protojson\"\n\nfunc See() any { return protojson.MarshalOptions{EmitUnpopulated: true} }\n", how: "writes the fields of a message that are not set (EmitUnpopulated)"},
		{name: "a message gained a field, and it writes those that hold their default", gained: withField, list: "package list\n\nimport \"google.golang.org/protobuf/encoding/protojson\"\n\nfunc See() any { return protojson.MarshalOptions{EmitDefaultValues: true} }\n", how: "writes the fields of a message that are not set (EmitDefaultValues)"},
		{name: "a message gained a field, and it looks for the field of the Go type", gained: withField, list: "package list\n\nfunc See(x value) any { return x.FieldByName(\"GiftNote\") }\n", how: "holds the name GiftNote in a text"},
		{name: "a message gained a field, and it looks for one of its name", gained: withField, list: see("d.Messages().ByName(\"PlaceRequest\").Fields().ByName(\"gift_note\")"), how: "holds the name gift_note in a text"},
		{name: "a message gained a field, and it looks for its name in JSON", gained: withField, list: "package list\n\nfunc See(m map[string]any) any { return m[\"giftNote\"] }\n", how: "holds the name giftNote in a text"},
		{name: "a message gained a field, and it looks for its getter", gained: withField, list: "package list\n\nfunc See(x value) any { return x.MethodByName(`GetGiftNote`) }\n", how: "holds the name GetGiftNote in a text"},
		{name: "a message gained a field, and it counts the Go methods of a type", gained: withField, list: "package list\n\nimport \"reflect\"\n\nfunc See(x any) int { return reflect.TypeOf(x).NumMethod() }\n", how: "(NumMethod)"},
		{name: "a message gained a field, and it has its name in JSON", gained: withField, list: "package list\n\nfunc See() string { return `{\"sku\": \"a\", \"giftNote\": \"b\"}` }\n", how: "holds the name giftNote in a text"},
		{name: "a message gained a field, and it has its name in a text of messages", gained: withField, list: "package list\n\nfunc See() string { return \"sku: 'a' gift_note: 'b'\" }\n", how: "holds the name gift_note in a text"},
		{name: "a message gained a field, and it has its name in a text of messages with room behind it", gained: withField, list: "package list\n\nfunc See() string { return \"sku : 'a' gift_note : 'b'\" }\n", how: "holds the name gift_note in a text"},
		{name: "a message gained a field, and it has its name in a path", gained: withField, list: "package list\n\nfunc See() any { return mask(\"order.gift_note\") }\n", how: "holds the name gift_note in a text"},
		{name: "a message gained a field, and it names the message", gained: withField, list: see("use(&ordersv1.PlaceRequest{})"), how: "uses PlaceRequest"},

		{name: "a test executes it in one run and not in another", list: see(service + ".Methods()"), how: "lists what a descriptor or a type holds (Methods)", near: true},

		{name: "it looks one method up", list: see(service + ".Methods().ByName(\"Place\")")},
		{name: "it looks one up in a list it keeps", list: see("m := " + service + ".Methods()\n\t_ = m.ByName(\"Place\")")},
		{name: "it lists what gained nothing", list: see("d.Enums()\n\td.Extensions()")},
		{name: "it calls functions of the same names with arguments", list: "package list\n\nfunc See(s string) { strings.Index(s, \"a\"); x.Methods(1) }\n"},
		{name: "it has a word in a text that only holds the name", list: "package list\n\nfunc See() string { return \"Tracks\" }\n"},
		{name: "it hands a descriptor to the workspace's own code, and its name to a library", list: "package list\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/repo/libs/reflecting\"\n)\n\nfunc See(m message) string {\n\td := m.ProtoReflect().Descriptor()\n\treflecting.Look(d)\n\treturn fmt.Sprint(d.FullName())\n}\n"},
		{name: "it sets a field of its own and hands it to its own code", list: handing("var o options\n\to.File, o.Out = d, docs.New()\n\tuse(o)")},
		{name: "it asks a value of a library for one", list: handing("m := docs.Find()\n\tfound := m.Descriptor()\n\t_, docs.File = first()\n\tuse(found)")},
		{name: "it hands on that there is none", list: "package list\n\nimport \"errors\"\n\nfunc See(files registry, name string) bool {\n\t_, err := files.FindFileByPath(name)\n\treturn errors.Is(err, missing)\n}\n"},
		{name: "it hands something else to a library", list: "package list\n\nimport \"example.com/other/docs\"\n\nfunc See(m message) { docs.Write(m.ProtoReflect().Descriptor().Name(), m) }\n"},
		{name: "it hands one to a method no other package has", list: handing("to.write(d)")},
		{name: "it hands on a field another package keeps to itself", list: "package list\n\nimport (\n\t\"example.com/other/docs\"\n\t\"example.com/repo/libs/z\"\n)\n\nfunc See(x z.Row, d pr.FileDescriptor) { docs.Write(x.orders, z.orders) }\n", z: "package z\n\ntype Page struct{ orders pr.FileDescriptor }\n\nfunc Z() {}\n"},
		{name: "it hands on a field of the name one has in a package it does not import", list: "package list\n\nimport \"example.com/other/docs\"\n\nfunc See(x row) { docs.Write(x.Orders) }\n", z: "package z\n\ntype Page struct{ Orders pr.FileDescriptor }\n\nfunc Z() {}\n"},
		{name: "it hands on what stands beside a descriptor", list: "package list\n\nimport \"example.com/other/docs\"\n\nfunc See(p page) {\n\ttype row struct{ name string }\n\tdocs.Write(title, p.title, first(row{}).name, page.Files, page.Types, service.Name())\n}\n", beside: "package list\n\nvar service = method.Parent()\n\nvar title = \"orders\"\n\ntype page struct {\n\tfile  pr.FileDescriptor\n\ttitle string\n}\n\nfunc Near() {}\n"},
		{name: "it hands on a value of the name a field of its package has", list: "package list\n\nimport \"example.com/other/docs\"\n\nfunc See(file *os.File) { docs.Write(file) }\n", beside: "package list\n\ntype page struct{ file pr.FileDescriptor }\n\nfunc Near() {}\n"},
		{name: "it hands on what has the type of a field's name", list: "package list\n\nimport \"example.com/other/docs\"\n\nfunc See(m connect.Method) { docs.Write(m) }\n", beside: "package list\n\ntype page struct{ Method pr.MethodDescriptor }\n\nfunc Near() {}\n"},
		{name: "it hands on values it puts something else in", list: handing("var o options\n\to.Name = \"orders\"\n\tnames := map[string]any{}\n\tnames[\"orders\"] = o.Name\n\tout := docs.New(o, o.Name, names)\n\tout.Title = o.Name")},
		{name: "it hands one to a method the workspace declares", list: handing("to.Take(d)"), beside: "package list\n\nimport pr \"google.golang.org/protobuf/reflect/protoreflect\"\n\nfunc (w writer) Take(d pr.FileDescriptor) {}\n\nfunc Near() {}\n"},
		{name: "it writes one to the log of a test", list: "package list\n\nimport (\n\t\"testing\"\n\n\tpr \"google.golang.org/protobuf/reflect/protoreflect\"\n)\n\nfunc See(t *testing.T, d pr.FileDescriptor) { t.Helper(); t.Errorf(\"%v\", d) }\n"},
		{name: "it hands one to a server of connect it was given", list: "package list\n\nimport (\n\t\"connectrpc.com/connect/v2\"\n\tpr \"google.golang.org/protobuf/reflect/protoreflect\"\n)\n\nfunc See(s *connect.Server, d pr.MethodDescriptor) { s.Register(connect.Method{Schema: d}) }\n"},
		{name: "it asks for a file the registry may not have", list: "package list\n\nimport (\n\t\"errors\"\n\n\t\"google.golang.org/protobuf/reflect/protoregistry\"\n)\n\nfunc See(err error) bool { return errors.Is(err, protoregistry.NotFound) }\n"},
		{name: "it runs what only has the name a template's method has", list: handing("run.Execute(ctx, x)\n\trun.Execute(r.Context(), x)\n\trun.Execute(x)")},
		{name: "it reads a list of the name of another", list: "package list\n\nfunc See(p page) int { return len(p.Messages) }\n"},
		{name: "it names files and a directory that only start or end so", list: "package list\n\nfunc See() any { return []string{\"tools/gen.go\", \"gen-old/a\", \"agen/a\", \"a.pbtxt\", \"a/pb\", \"the gen of a file\"} }\n"},
		{name: "it has the word go for something else", list: "package list\n\nfunc See() any { return speak(\"go\", \"well\") }\n"},
		{name: "it makes a descriptor of its own", list: "package list\n\nimport \"google.golang.org/protobuf/reflect/protodesc\"\n\nfunc See(d any) { protodesc.NewFile(d, nil) }\n"},
		{name: "a message gained a field whose name stands in a sentence", gained: withField, list: "package list\n\nfunc See() string { return \"no gift_note here\" }\n"},
		{name: "a message gained a field whose Go name stands in a list of a text", gained: withField, list: "package list\n\nfunc See() string { return \"a GiftNote: none\" }\n"},
	}
	for _, keeper := range []string{"Clear", "Get", "Has", "Mutable", "NewField", "RegisterFile", "Set", "WhichOneof"} {
		cases = append(cases, seeing{name: "it hands one to a message's " + keeper, list: handing("to." + keeper + "(d, x)")})
	}
	for _, get := range []string{"ByName", "Descriptor", "FindDescriptorByName", "FindFileByPath", "Parent", "ParentFile"} {
		cases = append(cases, seeing{name: "it hands on what it got by " + get, list: "package list\n\nimport \"example.com/other/docs-go\"\n\nfunc See(from source, name string) {\n\td, err := from." + get + "(name)\n\tdocs.Write(d, err)\n}\n", how: "hands a descriptor to example.com/other/docs-go"})
	}
	for _, library := range []string{"connectrpc.com/connect", "context", "google.golang.org/protobuf/types/dynamicpb", "maps", "slices", "testing", "bytes", "path", "path/filepath", "strconv", "strings", "time"} {
		cases = append(cases, seeing{name: "it hands a descriptor to " + library + ", which lists nothing", list: "package list\n\nimport lib \"" + library + "\"\n\nfunc See(m message) { lib.Do(m.ProtoReflect().Descriptor()) }\n"})
	}
	for _, command := range []string{"build", "doc", "fix", "generate", "get", "install", "list", "mod", "run", "test", "tool", "vet", "work"} {
		cases = append(cases, seeing{name: "it runs go " + command, list: "package list\n\nfunc See() { start(ctx, \"go\", \"" + command + "\", \"./cmd/shop\") }\n", how: "runs the go command, which reads generated code"})
	}
	for _, orders := range []string{
		"var orders pr.FileDescriptor", "var orders = ordersv1.File_orders_v1_orders_proto", "var orders = &ordersv1.OrderService_ServiceDesc", "var orders = registry.GlobalFiles", "var orders = registry.GlobalTypes", "var orders protoregistry.Files",
		"var orders = services.ByName(\"OrderService\")", "var orders, err = registry.FindDescriptorByName(\"orders.v1.OrderService\")", "var orders, err = registry.FindFileByPath(\"orders.proto\")", "var orders = method.Parent()", "var orders = service.ParentFile()",
	} {
		cases = append(cases, seeing{name: "it hands on what another file keeps, " + orders, list: "package list\n\nimport \"example.com/other/docs\"\n\nfunc See() { docs.Write(orders) }\n", beside: "package list\n\n" + orders + "\n\nfunc Near() {}\n", how: docs})
	}
	for _, text := range []string{"\"gen\"", "`gen`", "\"../gen\"", "\"gen/\""} {
		cases = append(cases, seeing{name: "it names a directory of generated code, " + text, list: "package list\n\nfunc See(root string) string { return read(join(root, " + text + ", name)) }\n", how: "holds the name " + strings.Trim(text, "\"`") + " in a text"})
	}
	for _, mark := range strings.Split("\"'`=,:;<>() \n", "") {
		cases = append(cases, seeing{name: "it names a file in such a directory between two " + strconv.Quote(mark), list: "package list\n\nfunc See() string { return " + strconv.Quote("read"+mark+"gen/api.json"+mark+"b") + " }\n", how: "holds the name gen/api.json in a text"})
	}
	for _, mark := range strings.Split("\"'`:{\\", "") {
		cases = append(cases, seeing{name: "a message gained a field, and it has its name before a " + mark, gained: withField, list: "package list\n\nfunc See() string { return " + strconv.Quote("a gift_note"+mark+" b") + " }\n", how: "holds the name gift_note in a text"})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			gained := withRPC
			if c.gained != "" {
				gained = c.gained
			}
			change := protoCase{more: map[string]string{listFile: c.list}, changed: map[string]fileEdit{vFile: {lookups(""), newLookup}, ordersFile: {ordersProto, gained}}, unsteady: c.near}
			if c.beside != "" {
				change.more["libs/list/near.go"] = c.beside
			}
			if c.z != "" {
				change.more["libs/z/z.go"] = c.z
			}
			got, reasons, notes := change.plan(t)
			want := []string{"e2e/a TestFast", "e2e/a TestMocks", "e2e/b TestQuick"}
			if gained != withKinds {
				// The change reaches the code it executed (protochange_test.go).
				want = append(want, "e2e/a TestUses")
			}
			if gained == withField {
				want = append(want, "e2e/a TestBills")
			}
			switch {
			case c.all:
				want = everyLinker
			case c.near:
				want = append(want, "e2e/a TestLists", "e2e/a TestNear")
			case c.how != "":
				want = append(want, "e2e/a TestLists")
			}
			if c.how != "" && !c.all && waysToOrders.MatchString(c.list+c.beside) {
				want = append(want, "e2e/c TestApart")
			}
			if want = slices.Sorted(slices.Values(want)); !slices.Equal(got, want) {
				t.Errorf("picked %q, want %q (reasons %q, notes %q)", got, want, reasons, notes)
			}
			if reason := reasons["e2e/a TestLists"]; !strings.Contains(reason, c.how) {
				t.Errorf("reason %q, want one that says %q", reason, c.how)
			}
		})
	}
}

// waysToOrders says that code finds what the file of the orders declares without
// a descriptor given to it. A test that executed such code, and nothing
// generated from the file, is asked too (protohand_test.go).
var waysToOrders = regexp.MustCompile(`(Range|Num)(Files|FilesByPackage|Messages|Enums)\(|File_orders_v1_orders_proto|OrderService_ServiceDesc|orders\.v1\.OrderService\b|"orders\.proto"`)

// A test file can meet what the proto file gained too, and no recording says
// which test executed what of it.
func TestATestFileThatCanSeeWhatAProtoFileGainedKeepsItsTests(t *testing.T) {
	t.Parallel()
	const (
		lists = "func count(d service) int { return d.Methods().Len() }\n\n"
		tests = "func TestOther(t *testing.T) { %s }\n\nfunc TestReads(t *testing.T) { Match() }\n"
	)
	file := func(more, body string) string {
		return "package a\n\n" + more + strings.Replace(tests, "%s", body, 1)
	}
	own := []string{"e2e/a TestOther"}
	every := []string{"e2e/a TestLists", "e2e/a TestNear", "e2e/a TestOther", "e2e/a TestReads"}
	cases := []struct {
		name string
		// more is another Go file of the package, ext one of its external
		// test package.
		test, more, ext string
		want            []string
		how             string
	}{
		{name: "the test lists", test: file("", "d.Methods()"), want: own, how: "TestOther of e2e/a/a_test.go lists what a descriptor or a type holds (Methods)"},
		{
			name: "the test hands on what its file keeps",
			test: file("import \"example.com/other/docs\"\n\nvar orders = method.Parent()\n\n", "docs.Write(orders)"), want: own, how: "TestOther of e2e/a/a_test.go hands a descriptor to example.com/other/docs",
		},
		{name: "the test calls what lists", test: file(lists, "count(d)"), want: own, how: "it references count of e2e/a/a_test.go lists"},
		{name: "the test calls what calls it", test: file(lists+"func twice(d service) int { return 2 * count(d) }\n\n", "twice(d)"), want: own, how: "it references count of e2e/a/a_test.go lists"},
		{
			name: "the test names a variable that hands it on",
			test: file(lists+"var counts = []func(service) int{count}\n\n", "use(counts)"), want: own, how: "it references count of e2e/a/a_test.go lists",
		},
		{
			name: "the test makes a value whose method lists",
			test: file("type rig struct{ d service }\n\nfunc (r rig) Match() int { return r.d.Methods().Len() }\n\nfunc newRig() rig { return rig{} }\n\n", "newRig().Match()"),
			want: own, how: "it references rig.Match of e2e/a/a_test.go lists",
		},
		{
			name: "a variable of the test file holds the rpc's name",
			test: file("var calls = []string{\"/orders.v1.OrderService/Track\"}\n\n", "use(calls)"), want: own, how: "it references calls of e2e/a/a_test.go holds the name Track in a text",
		},
		{
			name: "the method that lists is one of a type of the package's other code",
			test: file("func (r rig) Match() int { return r.d.Methods().Len() }\n\n", ""), more: "package a\n\ntype rig struct{ d service }\n",
			want: every, how: "rig.Match is a method of a type of its other code",
		},
		{
			name: "the method that lists is one of a generated type, whose name the external test package gives one too",
			test: file("func (r rig) Match() int { return r.d.Methods().Len() }\n\n", ""), ext: "package a_test\n\ntype rig struct{}\n",
			want: every, how: "rig.Match is a method of a type of its other code",
		},
		{
			name: "what runs as the process starts lists",
			test: file("func init() { d.Methods() }\n\n", ""), want: every, how: "what runs as the process of its package starts can see it: init of e2e/a/a_test.go lists",
		},
		{
			name: "an initialiser calls what lists",
			test: file(lists+"var many = count(d)\n\n", ""), want: every, how: "what runs as the process of its package starts can see it: it references count",
		},
		{
			name: "a file of the package binds names in secret",
			test: file(lists, "count(d)"), more: "package a\n\nimport _ \"unsafe\"\n\n//go:linkname far example.com/far.away\nfunc far()\n",
			want: every, how: "e2e/a/more.go of the package has a //go:linkname directive",
		},
		{
			name: "the test file does not parse and may list",
			test: "package a\n\nfunc TestOther(t *testing.T) { d.Methods()\n", want: every, how: "the test file e2e/a/a_test.go of its package does not parse at the map's commit",
		},
		{name: "the test looks one method up", test: file("", "d.Methods().ByName(\"Place\")")},
		{name: "a helper no test names lists", test: file(lists, "")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			change := protoCase{more: map[string]string{"e2e/a/a_test.go": c.test}, changed: map[string]fileEdit{vFile: {lookups(""), newLookup}, ordersFile: {ordersProto, withRPC}}}
			if c.more != "" {
				change.more["e2e/a/more.go"] = c.more
			}
			if c.ext != "" {
				change.more["e2e/a/ext_test.go"] = c.ext
			}
			got, reasons, _ := change.plan(t)
			want := slices.Sorted(slices.Values(append([]string{"e2e/a TestFast", "e2e/a TestMocks", "e2e/a TestUses", "e2e/b TestQuick"}, c.want...)))
			if len(c.want) == len(every) {
				want = append(want, "e2e/a TestBills")
				slices.Sort(want)
			}
			if !slices.Equal(got, want) {
				t.Errorf("picked %q, want %q (reasons %q)", got, want, reasons)
			}
			if reason := reasons["e2e/a TestOther"]; !strings.Contains(reason, c.how) {
				t.Errorf("reason %q, want one that says %q", reason, c.how)
			}
		})
	}
}

// What was generated can be read as files too, beside the code a test links:
// the record shows a directory a test opened, and the map what a package
// embeds. And of generated code the tree does not hold no text can be asked:
// only that of the messages and the services of a proto file is answered for
// by the file.
func TestATestThatReadsGeneratedFilesKeepsRunning(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		protoCase
		want []string
		how  string
	}{
		{
			name:      "it opened a directory that generated files may stand in",
			protoCase: protoCase{opened: "gen/"},
			want:      []string{"e2e/a TestOther"}, how: "opened the directory gen/, which the tree does not hold: generated files may stand in it",
		},
		{
			name:      "it opened the directory of the generated code, which the tree holds for another file",
			protoCase: protoCase{opened: "gen/orders/v1/", more: map[string]string{"gen/orders/v1/more.go": "package ordersv1\n"}},
			want:      []string{"e2e/a TestOther"}, how: "opened the directory gen/orders/v1/, where code generated from " + ordersFile + " stands",
		},
		{
			name:      "it opened a file of the tree in that directory",
			protoCase: protoCase{opened: "gen/orders/v1/README.md", more: map[string]string{"gen/orders/v1/README.md": "Generated.\n"}},
			want:      []string{"e2e/a TestOther"}, how: "opened gen/orders/v1/README.md, where code generated from " + ordersFile + " stands",
		},
		{
			name:      "it opened a go.mod, as a go command does that no text shows",
			protoCase: protoCase{opened: "libs/z/go.mod"},
			want:      []string{"e2e/a TestOther"}, how: "opened libs/z/go.mod, as the go command does, which reads generated code",
		},
		{
			name:      "it executed a package that embeds a file the tree does not hold",
			protoCase: protoCase{embedded: "libs/z/api.json"},
			want:      []string{"e2e/a TestOther", "e2e/b TestSlow"}, how: "executed the package libs/z, which embeds libs/z/api.json, a file the tree does not hold and that may be generated",
		},
		{
			name:      "it executed code that another generator made from the proto file",
			protoCase: protoCase{executed: "gen/orders/v1/orders_grpc.pb.go#orderServiceClient.Place"},
			want:      []string{"e2e/a TestOther"}, how: "executed gen/orders/v1/orders_grpc.pb.go orderServiceClient.Place, generated code the tree does not hold, which may list what a descriptor holds",
		},
		{name: "it executed code generated from a proto file that did not change", protoCase: protoCase{executed: "gen/shipping/v1/shipped.pb.go#Shipped.Reset"}},
		{name: "it executed code generated from the services of one that did not", protoCase: protoCase{executed: "gen/shipping/v1/shippingv1connect/shipped.connect.go#NewShippedClient"}},
		{name: "it executed code generated from a proto file whose name starts as another's", protoCase: protoCase{executed: "gen/orders/v1/orders_late.pb.go#Late.Reset", more: map[string]string{"proto/orders/v1/orders_late.proto": strings.Replace(protoTree()["proto/shipping/v1/shipped.proto"], "Shipped", "Late", 1)}}},
		{name: "it executed code of a proto file that went before the map's commit", protoCase: protoCase{executed: "gen/old/v1/old.pb.go#Old.Reset"}},
		{name: "it opened a file of the tree", protoCase: protoCase{opened: "libs/list/list.go"}},
		{name: "it opened a file the tree has no more", protoCase: protoCase{opened: "libs/list/old.txt"}},
		{name: "it opened the go.mod of a fixture", protoCase: protoCase{opened: "e2e/a/testdata/shop/go.mod"}},
		{name: "it opened a directory of the tree", protoCase: protoCase{opened: "libs/list/"}},
		{name: "it opened a directory of fixtures the tree has no more", protoCase: protoCase{opened: "e2e/a/testdata/old/"}},
		{name: "it executed a package that embeds a file of the tree", protoCase: protoCase{embedded: "libs/z/z.go"}},
	} {
		c.changed = map[string]fileEdit{vFile: {lookups(""), newLookup}, ordersFile: {ordersProto, withRPC}}
		got, reasons, _ := c.plan(t)
		want := slices.Sorted(slices.Values(append([]string{"e2e/a TestFast", "e2e/a TestMocks", "e2e/a TestUses", "e2e/b TestQuick"}, c.want...)))
		if !slices.Equal(got, want) {
			t.Errorf("%s: picked %q, want %q (reasons %q)", c.name, got, want, reasons)
		}
		if reason := reasons["e2e/a TestOther"]; !strings.Contains(reason, c.how) {
			t.Errorf("%s: reason %q, want one that says %q", c.name, reason, c.how)
		}
	}
}

// A file in a directory of generated code may be generated too. Which those
// are the config says, and the directories over the package that grew do: the
// outermost that holds no Go file of the tree, and the outermost it lacks.
func TestATestThatNamesAFileBesideGeneratedCodeKeepsRunning(t *testing.T) {
	t.Parallel()
	const readme, deeper, code = "gen/README.md", "gen/orders/README.md", "gen/gen.go"
	for _, c := range []struct {
		file, beside string
		made         []string
		sees         bool
	}{
		{file: "gen/api.json", sees: true},
		{file: "orders/api.json"},
		{file: "gen/api.json", beside: readme, sees: true},
		{file: "orders/api.json", beside: readme, sees: true},
		{file: "v1/api.json", beside: readme},
		{file: "gen/api.json", beside: deeper, sees: true},
		{file: "orders/api.json", beside: deeper},
		{file: "v1/api.json", beside: deeper, sees: true},
		{file: "gen/api.json", beside: code},
		{file: "orders/api.json", beside: code, sees: true},
		{file: "gen/api.json", beside: code, made: []string{"docs", "gen"}, sees: true},
		{file: "docs/api.json"},
		{file: "docs/api.json", made: []string{"docs", "gen"}, sees: true},
	} {
		more := map[string]string{listFile: "package list\n\nfunc See() string { return read(\"" + c.file + "\") }\n"}
		if c.beside != "" {
			more[c.beside] = "package gen\n"
		}
		got, reasons, _ := protoCase{more: more, changed: withLookup(withRPC), made: c.made}.plan(t)
		if slices.Contains(got, "e2e/a TestLists") != c.sees {
			t.Errorf("a test that names %s, where the tree holds %q and the config has %q: picked %q, want TestLists among them: %v (reasons %q)", c.file, c.beside, c.made, got, c.sees, reasons)
		}
	}
}

// A file whose lookup names a constant that changed is judged as one that
// changed itself.
func TestALookupByAChangedNameIsJudgedByItsProtoFile(t *testing.T) {
	t.Parallel()
	const imports = "package v\n\nimport (\n\tordersv1 \"example.com/repo/gen/orders/v1\"\n\t\"example.com/repo/libs/z\"\n)\n\n"
	const names = "package z\n\nconst Method = \"Place\"\n\nfunc Z() {}\n"
	change := protoCase{
		more: map[string]string{vFile: imports + "var place = ordersv1.File_orders_v1_orders_proto.Services().ByName(\"OrderService\").Methods().ByName(z.Method)\n\nfunc Place() any { return place }\n"},
		changed: map[string]fileEdit{
			"libs/z/z.go": {names, edited(names, "Place", "Track")},
			ordersFile:    {ordersProto, withRPC},
		},
	}
	got, reasons, _ := change.plan(t)
	if want := []string{"e2e/a TestFast", "e2e/a TestMocks", "e2e/a TestReads", "e2e/a TestUses", "e2e/b TestQuick"}; !slices.Equal(got, want) {
		t.Errorf("picked %q, want %q (reasons %q)", got, want, reasons)
	}
	change.changed[ordersFile] = fileEdit{ordersProto, withValue}
	if got, reasons, _ := change.plan(t); !slices.Equal(got, everyLinker) {
		t.Errorf("with a proto file that changed otherwise: picked %q, want %q (reasons %q)", got, everyLinker, reasons)
	}
}

// At the narrower levels of the rules, the tests that can see what came are
// those the level leaves in: at startup=probe the cheapest test of each
// binary alone, as for any initialiser, and at sometimes=function only the
// tests that executed what a test executes in one run and not in another.
func TestWhatSeesANewcomerFollowsTheLevels(t *testing.T) {
	t.Parallel()
	change := protoCase{
		more:     map[string]string{listFile: "package list\n\nfunc See(d service) { d.Methods() }\n"},
		changed:  map[string]fileEdit{vFile: {lookups(""), newLookup}, ordersFile: {ordersProto, withRPC}},
		unsteady: true,
	}
	for level, want := range map[testimpact.Levels][]string{
		{}:                      {"e2e/a TestFast", "e2e/a TestLists", "e2e/a TestMocks", "e2e/a TestNear", "e2e/a TestUses", "e2e/b TestQuick"},
		{Sometimes: "function"}: {"e2e/a TestFast", "e2e/a TestLists", "e2e/a TestMocks", "e2e/a TestUses", "e2e/b TestQuick"},
		{Startup: "probe"}:      {"e2e/a TestFast", "e2e/a TestUses", "e2e/b TestQuick"},
	} {
		change.levels = level
		if got, reasons, _ := change.plan(t); !slices.Equal(got, want) {
			t.Errorf("at %+v: picked %q, want %q (reasons %q)", level, got, want, reasons)
		}
	}
}

// withLookup is a change of the proto file with a new lookup in it.
func withLookup(gained string) map[string]fileEdit {
	return map[string]fileEdit{vFile: {lookups(""), newLookup}, ordersFile: {ordersProto, gained}}
}

// lister is libs/list/list.go where its function See lists the methods.
const lister = "package list\n\nfunc See(d service) { d.Methods() }\n"

// What one test process builds for the others, and sees what came as it does,
// the tests that stand on it see too: here what See of libs/list/list.go
// lists, for the tests that executed Near.
func TestWhatABuilderOfSharedStateSeesTheTestsOnItDo(t *testing.T) {
	t.Parallel()
	share := testimpact.Share{Paths: []string{"libs/list/"}, Package: "libs/list", Entry: "libs/list/near.go#Near", Why: "one process fills the database"}
	seen := []string{"e2e/a TestFast", "e2e/a TestLists", "e2e/a TestMocks", "e2e/a TestUses", "e2e/b TestQuick"}
	for name, c := range map[string]struct {
		builder string
		held    bool
		near    bool
	}{
		"a builder that sees it":                    {builder: listFile + "#See", near: true},
		"a builder that reaches nothing that does":  {builder: "libs/list/near.go#Near"},
		"the builder of a fixture held for a while": {held: true, near: true},
	} {
		share.Builders, share.Held = nil, c.held
		if c.builder != "" {
			share.Builders = []string{c.builder}
		}
		got, reasons, _ := protoCase{more: map[string]string{listFile: lister}, changed: withLookup(withRPC), shares: []testimpact.Share{share}}.plan(t)
		want := seen
		if c.near {
			want = slices.Sorted(slices.Values(append([]string{"e2e/a TestNear"}, seen...)))
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: picked %q, want %q", name, got, want)
		}
		if reason, how := reasons["e2e/a TestNear"], "executed the package libs/list, and libs/list/list.go See lists what a descriptor or a type holds (Methods): one process fills the database"; c.near && !strings.Contains(reason, how) {
			t.Errorf("%s: reason %q, want one that says %q", name, reason, how)
		}
	}
}

// A test that executed a function the tree no longer has under that name may
// have executed any function of its package.
func TestATestThatLostAFunctionBesideOneThatSeesANewcomerKeepsRunning(t *testing.T) {
	t.Parallel()
	for lost, want := range map[string][]string{
		"libs/list": {"e2e/a TestFast", "e2e/a TestLists", "e2e/a TestMocks", "e2e/a TestOther", "e2e/a TestUses", "e2e/b TestQuick"},
		"libs/z":    {"e2e/a TestFast", "e2e/a TestLists", "e2e/a TestMocks", "e2e/a TestUses", "e2e/b TestQuick"},
	} {
		got, reasons, _ := protoCase{more: map[string]string{listFile: lister}, changed: withLookup(withRPC), lost: lost}.plan(t)
		if !slices.Equal(got, want) {
			t.Errorf("a function of %s: picked %q, want %q (reasons %q)", lost, got, want, reasons)
		}
	}
}

// A comment of a proto file is copied into the generated code, and changes no
// descriptor: a test that reads the generated files runs, and one that lists
// a descriptor does not.
func TestACommentOfAProtoFileReachesTheTestsThatReadGeneratedFiles(t *testing.T) {
	t.Parallel()
	quiet := []string{"e2e/a TestFast", "e2e/b TestQuick"}
	for list, want := range map[string][]string{
		"package list\n\nfunc See() string { return read(\"gen/orders/v1/orders.pb.go\") }\n":                                                                                               append([]string{"e2e/a TestLists"}, quiet...),
		"package list\n\nfunc See() { run(ctx, \"go\", \"vet\", \"./...\") }\n":                                                                                                             append([]string{"e2e/a TestLists"}, quiet...),
		"package list\n\nfunc See(d service, r registry) { d.Methods(); r.RangeFiles(nil) }\n":                                                                                              quiet,
		"package list\n\nimport \"example.com/other/docs\"\n\nfunc See(d source) { docs.Write(d.ParentFile()); docs.Write(docs.Page{File: d.ParentFile()}); docs.File = d.ParentFile() }\n": quiet,
		"package list\n\nimport \"connectrpc.com/grpcreflect\"\n\nfunc See(d any) { grpcreflect.NewReflector(d); page.Execute(w, d) }\n":                                                    quiet,
	} {
		got, reasons, _ := protoCase{more: map[string]string{listFile: list}, changed: withLookup(edited(ordersProto, "// Place places one.", "// Place places an order."))}.plan(t)
		if want = slices.Sorted(slices.Values(want)); !slices.Equal(got, want) {
			t.Errorf("%s: picked %q, want %q (reasons %q)", list, got, want, reasons)
		}
	}
}

// A build leaves the generated code in the working tree, where git ignores
// it. The plan is the one made before the build.
func TestGeneratedCodeLeftByABuildChangesNoPlan(t *testing.T) {
	t.Parallel()
	const imports = "import (\n\t\"google.golang.org/protobuf/reflect/protoreflect\"\n\t\"google.golang.org/protobuf/types/known/timestamppb\"\n)\n\n"
	const ordersCode = "gen/orders/v1/orders.pb.go"
	built := map[string]string{
		ordersCode:            "package ordersv1\n\n" + imports + "type PlaceRequest struct{}\n\nvar File_orders_v1_orders_proto protoreflect.FileDescriptor\n\nvar file_orders_v1_orders_proto_goTypes = []any{(*PlaceRequest)(nil), (*timestamppb.Timestamp)(nil)}\n\nfunc init() { File_orders_v1_orders_proto = nil }\n",
		"gen/mocks/orders.go": "package mocks\n\nvar Service = method.Parent()\n\ntype Orders struct{}\n\nfunc (Orders) All() {}\n",
	}
	more := map[string]string{listFile: lister}
	hands := map[string]string{listFile: "package list\n\nimport (\n\t\"example.com/other/docs\"\n\t\"example.com/repo/gen/mocks\"\n)\n\nfunc See() { docs.Write(mocks.Service) }\n"}
	const cannot = "proto/billing/v1/billing.proto"
	for name, c := range map[string]struct {
		protoCase
		want []string
	}{
		"the proto file is as it was":           {protoCase{more: more, changed: map[string]fileEdit{vFile: {lookups(""), newLookup}}}, []string{"e2e/a TestFast", "e2e/b TestQuick"}},
		"it gained an rpc":                      {protoCase{more: more, changed: withLookup(withRPC)}, []string{"e2e/a TestFast", "e2e/a TestLists", "e2e/a TestMocks", "e2e/a TestUses", "e2e/b TestQuick"}},
		"it gained a field":                     {protoCase{more: more, changed: withLookup(withField)}, []string{"e2e/a TestBills", "e2e/a TestFast", "e2e/a TestMocks", "e2e/a TestUses", "e2e/b TestQuick"}},
		"code hands on what what was built has": {protoCase{more: hands, changed: withLookup(withRPC)}, []string{"e2e/a TestFast", "e2e/a TestMocks", "e2e/a TestUses", "e2e/b TestQuick"}},
		"the tree holds its generated code": {
			protoCase{more: map[string]string{ordersCode: built[ordersCode]}, built: map[string]string{"gen/orders/v1/more.go": "package ordersv1\n"}, changed: map[string]fileEdit{vFile: {lookups(""), newLookup}}},
			[]string{"e2e/a TestFast", "e2e/b TestQuick"},
		},
		"it changed in more than what it gained": {protoCase{more: more, changed: withLookup(withValue)}, everyLinker},
		"another cannot be read":                 {protoCase{more: map[string]string{cannot: "message {"}, changed: withLookup(withRPC)}, everyLinker},
	} {
		left := c.built
		if c.built = nil; left == nil {
			left = built
		}
		got, reasons, notes := c.plan(t)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: picked %q, want %q (reasons %q)", name, got, c.want, reasons)
		}
		c.built = left
		again, why, noted := c.plan(t)
		if !slices.Equal(again, got) || !maps.Equal(why, reasons) || !slices.Equal(noted, notes) {
			t.Errorf("%s: after a build picked %q (reasons %q, notes %q), want what was before it: %q (reasons %q, notes %q)", name, again, why, noted, got, reasons, notes)
		}
	}
}

// Generated code that the tree holds is asked as any code is.
func TestGeneratedCodeOfTheTreeThatNamesAGrownMessageKeepsItsTests(t *testing.T) {
	t.Parallel()
	const page = "libs/list/page.pb.go"
	got, reasons, _ := protoCase{more: map[string]string{page: "package list\n\nimport ordersv1 \"example.com/repo/gen/orders/v1\"\n\nfunc Show(r *ordersv1.PlaceRequest) {}\n"}, changed: withLookup(withField), executed: page + "#Show"}.plan(t)
	if how := "executed " + page + " Show, which uses PlaceRequest"; !strings.Contains(reasons["e2e/a TestOther"], how) {
		t.Errorf("picked %q, reason %q; want TestOther among them for it %q", got, reasons["e2e/a TestOther"], how)
	}
}

// Generated code that no proto file of the tree makes, which a build got from
// elsewhere, is read where it stands.
func TestGeneratedCodeOfNoProtoFileIsReadWhereABuildLeftIt(t *testing.T) {
	t.Parallel()
	const file = "package v\n\nimport foreignv1 \"example.com/repo/gen/foreign/v1\"\n\nfunc Place() any { return foreignv1.File_foreign_v1_foreign_proto }\n"
	foreign := protoCase{changed: map[string]fileEdit{vFile: {file, file + "\nvar service = foreignv1.File_foreign_v1_foreign_proto.Services().ByName(\"Foreign\")\n"}}}
	if got, reasons, _ := foreign.plan(t); !slices.Equal(got, everyLinker) {
		t.Errorf("picked %q, want %q (reasons %q)", got, everyLinker, reasons)
	}
	foreign.built = map[string]string{"gen/foreign/v1/foreign.pb.go": "package foreignv1\n\nimport \"google.golang.org/protobuf/reflect/protoreflect\"\n\nvar File_foreign_v1_foreign_proto protoreflect.FileDescriptor\n\nfunc init() { File_foreign_v1_foreign_proto = nil }\n"}
	if got, reasons, _ := foreign.plan(t); len(got) > 0 {
		t.Errorf("after a build picked %q, want none: the lookup is pure and cannot fail (reasons %q)", got, reasons)
	}
}

// A message that gained a field is handled within those of a file that
// imports its own, directly or through others: what lies between them has
// messages of the one in the other's.
func TestATestThatRanCodeOfAFileThatImportsAGrownMessageKeepsRunning(t *testing.T) {
	t.Parallel()
	const ledger = "proto/ledger/v1/ledger.proto"
	file := func(imported string) string {
		return "syntax = \"proto3\";\npackage ledger.v1;\nimport \"" + imported + "\";\noption go_package = \"example.com/repo/gen/ledger/v1;ledgerv1\";\nmessage Entry {}\n"
	}
	for imported, sees := range map[string]bool{"orders/v1/orders.proto": true, "billing/v1/billing.proto": true, "shipping/v1/shipped.proto": false, "stock/orders.proto": false} {
		got, reasons, _ := protoCase{more: map[string]string{ledger: file(imported)}, changed: withLookup(withField), executed: "gen/ledger/v1/ledger.pb.go#Entry.ProtoReflect"}.plan(t)
		if how := "executed gen/ledger/v1/ledger.pb.go Entry.ProtoReflect, generated from " + ledger + ", which imports " + ordersFile; slices.Contains(got, "e2e/a TestOther") != sees || sees && !strings.Contains(reasons["e2e/a TestOther"], how) {
			t.Errorf("a file that imports %s: picked %q, reason %q; want TestOther among them: %v, %q", imported, got, reasons["e2e/a TestOther"], sees, how)
		}
	}
}

// The generated code names a field's getter and a value's field by the name
// Go gives it, where a "_" that starts it is an X.
func TestAFieldWhoseNameStartsWithAnUnderscoreIsFoundByItsGoName(t *testing.T) {
	t.Parallel()
	gained := edited(ordersProto, "placed_at = 2;\n", "placed_at = 2;\n  string _gift_note = 3;\n")
	for name, sees := range map[string]bool{"_gift_note": true, "GiftNote": true, "XGiftNote": true, "GetXGiftNote": true, "gift_note": false, "GetGiftNote": false} {
		got, reasons, _ := protoCase{more: map[string]string{listFile: "package list\n\nfunc See(x value) any { return x.FieldByName(\"" + name + "\") }\n"}, changed: withLookup(gained)}.plan(t)
		if slices.Contains(got, "e2e/a TestLists") != sees {
			t.Errorf("a test that looks for %s: picked %q, want TestLists among them: %v (reasons %q)", name, got, sees, reasons)
		}
	}
}
