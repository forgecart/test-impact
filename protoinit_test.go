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
	// opened when it was recorded, and embedded what the package libs/z
	// embeds.
	executed, opened, embedded string
	// unlisted takes away the listing of the tree's files; unsteady is set
	// where a test executes libs/list/list.go See in one run and not in
	// another.
	unlisted, unsteady bool
}

// unlistedSource is a source that cannot list the files of the tree.
type unlistedSource struct{ source }

func (unlistedSource) List() ([]string, bool) { return nil, false }

// plan plans the case; the plan picks tests.
func (c protoCase) plan(t *testing.T) (picked []string, reasons map[string]string, notes []string) {
	t.Helper()
	cfg := fixtureConfig(t)
	cfg.Generated.Proto.Root = protoRoot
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
	if c.opened != "" {
		other := slices.IndexFunc(in.Map.Tests, func(test testimpact.Test) bool { return test.Name == "TestOther" })
		in.Map.Tests[other].Read = []string{c.opened}
	}
	if c.embedded != "" {
		in.Map.Packages["libs/z"] = testimpact.Package{Embeds: []string{c.embedded}}
	}
	in.Source = source{old: old, updated: updated}
	if c.unlisted {
		in.Source = unlistedSource{source{old: old, updated: updated}}
	}
	plan := selectPlan(t, in)
	picked, reasons = picksOf(t, plan)
	return picked, reasons, plan.Notes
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
			want: []string{"e2e/a TestUses"},
		},
		{
			name:      "the proto file gained the rpc and its messages",
			protoCase: protoCase{changed: map[string]fileEdit{vFile: {lookups(""), newLookup}, ordersFile: {ordersProto, withRPC}}},
			want:      append([]string{"e2e/a TestUses"}, mocks...),
		},
		{
			name:      "the proto file gained a message, an enum and a service",
			protoCase: protoCase{changed: map[string]fileEdit{vFile: {lookups(""), newLookup}, ordersFile: {ordersProto, withKinds}}},
			want:      append([]string{"e2e/a TestUses"}, mocks...),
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
	type seeing struct {
		name string
		// gained is the proto file after the change, withRPC where it is "".
		gained string
		list   string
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
		{name: "it lists the messages of a file", list: see("d.Messages()"), how: "(Messages)"},
		{name: "it lists the messages of the registry", list: "package list\n\nfunc See(r registry) { r.RangeMessages(nil) }\n", how: "(RangeMessages)"},
		{name: "it counts them", list: "package list\n\nfunc See(r registry) { r.NumMessages() }\n", how: "(NumMessages)"},
		{name: "it lists the files of the registry", list: "package list\n\nfunc See(r registry) { r.RangeFiles(nil) }\n", how: "(RangeFiles)"},
		{name: "it lists those of a package", list: "package list\n\nfunc See(r registry) { r.RangeFilesByPackage(\"orders.v1\", nil) }\n", how: "(RangeFilesByPackage)"},
		{name: "it asks a declaration's place", list: see(service + ".Index()"), how: "(Index)"},
		{name: "it turns the descriptor into a message", list: "package list\n\nimport \"google.golang.org/protobuf/reflect/protodesc\"\n\nfunc See(d any) { protodesc.ToFileDescriptorProto(d) }\n", how: "hands descriptors to google.golang.org/protobuf/reflect/protodesc"},
		{name: "it hands it to a library of reflection under another name", list: "package list\n\nimport about \"connectrpc.com/grpcreflect\"\n\nfunc See(d any) { about.NewReflector(d) }\n", how: "hands descriptors to connectrpc.com/grpcreflect"},
		{name: "it hands a server to another package of that library", list: "package list\n\nimport \"connectrpc.com/vanguard/vanguardgrpc\"\n\nfunc See(s any) { vanguardgrpc.NewTranscoder(s) }\n", how: "hands descriptors to connectrpc.com/vanguard/vanguardgrpc"},
		{name: "it hands the descriptor to a library that may list it", list: "package list\n\nimport (\n\t\"example.com/other/docs\"\n\tordersv1 \"example.com/repo/gen/orders/v1\"\n)\n\nfunc See() { docs.Write(nil, ordersv1.File_orders_v1_orders_proto) }\n", how: "hands a descriptor to example.com/other/docs"},
		{name: "it hands on one it was given, to a library of another version", list: "package list\n\nimport (\n\t\"example.com/other/go-docs/v2\"\n\tpr \"google.golang.org/protobuf/reflect/protoreflect\"\n)\n\nfunc See(d pr.ServiceDescriptor) { docs.Write(d) }\n", how: "hands a descriptor to example.com/other/go-docs/v2"},
		{name: "it hands on one of some it was given", list: "package list\n\nimport (\n\t\"gopkg.in/docs.v3\"\n\tpr \"google.golang.org/protobuf/reflect/protoreflect\"\n)\n\nfunc See(all ...pr.FileDescriptor) {\n\tfor _, d := range all {\n\t\tdocs.Write(d)\n\t}\n}\n", how: "hands a descriptor to gopkg.in/docs.v3"},
		{name: "it hands on the one of a message", list: "package list\n\nimport \"example.com/other/docs\"\n\nfunc See(m message) { docs.Write([]any{m.ProtoReflect().Descriptor()}) }\n", how: "hands a descriptor to example.com/other/docs"},
		{name: "it hands on a list it was given", list: "package list\n\nimport (\n\t\"example.com/other/docs\"\n\tpr \"google.golang.org/protobuf/reflect/protoreflect\"\n)\n\nfunc See(all pr.MethodDescriptors) { docs.Write(all) }\n", how: "hands a descriptor to example.com/other/docs"},
		{name: "a declaration outside the functions hands on one it keeps", list: "package list\n\nimport (\n\t\"example.com/other/docs\"\n\tpr \"google.golang.org/protobuf/reflect/protoreflect\"\n)\n\nvar (\n\tall []pr.FileDescriptor\n\ttext = docs.Text(all)\n)\n\nfunc See() {}\n", how: "hands a descriptor to example.com/other/docs", all: true},
		{name: "it writes one to a text", list: "package list\n\nimport \"fmt\"\n\nfunc See(m message) string { return fmt.Sprint(m.ProtoReflect().Descriptor()) }\n", how: "hands a descriptor to fmt"},
		{name: "it has the rpc's path in a text", list: "package list\n\nfunc See() string { return \"/orders.v1.OrderService/Track\" }\n", how: "holds the name Track in a text"},
		{name: "it has the message's name in a raw text", list: "package list\n\nfunc See() string { return `a TrackRequest` }\n", how: "holds the name TrackRequest in a text"},
		{name: "it hands the service's name to a library that serves all of it", list: "package list\n\nimport \"connectrpc.com/vanguard\"\n\nfunc See(h any) { vanguard.NewService(\"orders.v1.OrderService\", h) }\n", how: "hands descriptors to connectrpc.com/vanguard"},
		{name: "it names a file of generated messages", list: "package list\n\nfunc See() string { return read(\"gen/orders\", \"orders.pb.go\") }\n", how: "holds the name .pb. in a text"},
		{name: "it names a file of a generated service", list: "package list\n\nfunc See() string { return read(\"gen/orders\", `orders.connect.go`) }\n", how: "holds the name .connect.go in a text"},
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
		{name: "a message gained a field, and it names the message", gained: withField, list: see("use(&ordersv1.PlaceRequest{})"), how: "uses PlaceRequest"},

		{name: "a test executes it in one run and not in another", list: see(service + ".Methods()"), how: "lists what a descriptor or a type holds (Methods)", near: true},

		{name: "it looks one method up", list: see(service + ".Methods().ByName(\"Place\")")},
		{name: "it looks one up in a list it keeps", list: see("m := " + service + ".Methods()\n\t_ = m.ByName(\"Place\")")},
		{name: "it lists what gained nothing", list: see("d.Enums()\n\td.Extensions()")},
		{name: "it calls functions of the same names with arguments", list: "package list\n\nfunc See(s string) { strings.Index(s, \"a\"); x.Methods(1) }\n"},
		{name: "it has a word in a text that only holds the name", list: "package list\n\nfunc See() string { return \"Tracks\" }\n"},
		{name: "it hands a descriptor to the workspace's own code, and its name to a library", list: "package list\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/repo/libs/reflecting\"\n)\n\nfunc See(m message) string {\n\td := m.ProtoReflect().Descriptor()\n\treflecting.Look(d)\n\treturn fmt.Sprint(d.FullName())\n}\n"},
		{name: "it hands on that there is none", list: "package list\n\nimport \"errors\"\n\nfunc See(files registry, name string) bool {\n\t_, err := files.FindFileByPath(name)\n\treturn errors.Is(err, missing)\n}\n"},
		{name: "it hands something else to a library", list: "package list\n\nimport \"example.com/other/docs\"\n\nfunc See(m message) { docs.Write(m.ProtoReflect().Descriptor().Name(), m) }\n"},
		{name: "it has the word go for something else", list: "package list\n\nfunc See() any { return speak(\"go\", \"well\") }\n"},
		{name: "it makes a descriptor of its own", list: "package list\n\nimport \"google.golang.org/protobuf/reflect/protodesc\"\n\nfunc See(d any) { protodesc.NewFile(d, nil) }\n"},
		{name: "a message gained a field whose name stands in a sentence", gained: withField, list: "package list\n\nfunc See() string { return \"no gift_note here\" }\n"},
	}
	for _, get := range []string{"ByName", "Descriptor", "FindDescriptorByName", "FindFileByPath", "ParentFile"} {
		cases = append(cases, seeing{name: "it hands on what it got by " + get, list: "package list\n\nimport \"example.com/other/docs-go\"\n\nfunc See(from source, name string) {\n\td, err := from." + get + "(name)\n\tdocs.Write(d, err)\n}\n", how: "hands a descriptor to example.com/other/docs-go"})
	}
	for _, library := range []string{"connectrpc.com/connect", "google.golang.org/protobuf/types/dynamicpb", "maps", "slices"} {
		cases = append(cases, seeing{name: "it hands a descriptor to " + library + ", which lists nothing", list: "package list\n\nimport lib \"" + library + "\"\n\nfunc See(m message) { lib.Do(m.ProtoReflect().Descriptor()) }\n"})
	}
	for _, command := range []string{"build", "doc", "fix", "generate", "get", "install", "list", "mod", "run", "test", "tool", "vet", "work"} {
		cases = append(cases, seeing{name: "it runs go " + command, list: "package list\n\nfunc See() { start(ctx, \"go\", \"" + command + "\", \"./cmd/shop\") }\n", how: "runs the go command, which reads generated code"})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			gained := withRPC
			if c.gained != "" {
				gained = c.gained
			}
			change := protoCase{more: map[string]string{listFile: c.list}, changed: map[string]fileEdit{vFile: {lookups(""), newLookup}, ordersFile: {ordersProto, gained}}, unsteady: c.near}
			got, reasons, notes := change.plan(t)
			want := []string{"e2e/a TestFast", "e2e/a TestMocks", "e2e/a TestUses", "e2e/b TestQuick"}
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
			if want = slices.Sorted(slices.Values(want)); !slices.Equal(got, want) {
				t.Errorf("picked %q, want %q (reasons %q, notes %q)", got, want, reasons, notes)
			}
			if reason := reasons["e2e/a TestLists"]; !strings.Contains(reason, c.how) {
				t.Errorf("reason %q, want one that says %q", reason, c.how)
			}
		})
	}
}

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
		// more is another Go file of the package.
		test, more string
		want       []string
		how        string
	}{
		{name: "the test lists", test: file("", "d.Methods()"), want: own, how: "TestOther of e2e/a/a_test.go lists what a descriptor or a type holds (Methods)"},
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
