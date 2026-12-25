// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"maps"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The cases of this file change one proto file, deskFile, whose generated code
// the tree does not hold. Each test of the fixture executed one part of that
// code when it was recorded, so that the picks say which parts a change
// reaches.

const (
	deskFile    = "proto/desk/v1/desk.proto"
	billingFile = "proto/billing/v1/billing.proto"
	seeFile     = "libs/see/see.go"
	deskGen     = "gen/desk/v1"
)

// deskProto is that file at the map's commit.
const deskProto = `syntax = "proto3";

package desk.v1;

option go_package = "example.com/repo/gen/desk/v1;deskv1";

// OrderService takes orders.
service OrderService {
  // Place places one.
  rpc Place(PlaceRequest) returns (PlaceResponse);
  rpc Cancel(CancelRequest) returns (CancelResponse) {
    option deprecated = true;
  }
}

service ReturnService {
  rpc Return(CancelRequest) returns (CancelResponse);
}

message PlaceRequest {
  Order order = 1;
}

message PlaceResponse {
  string id = 1;
}

message CancelRequest {
  string id = 1;
}

message CancelResponse {}

message Order {
  string sku = 1;
  Way way = 2;
  oneof paid {
    Card card = 3;
    string voucher = 4;
  }
  map<string, Line> lines = 5;
}

message Card {
  string number = 1;
}

message Line {
  int64 count = 1;
  Note note = 2;

  message Note {
    string text = 1;
  }
}

message Shelf {
  string name = 1;
}

message Rest {}

enum Way {
  WAY_UNSPECIFIED = 0;
  WAY_SEA = 1;
}

enum Speed {
  SPEED_UNSPECIFIED = 0;
}
`

// billingProto is a file that imports it.
const billingProto = `syntax = "proto3";

package billing.v1;

import "desk/v1/desk.proto";

option go_package = "example.com/repo/gen/billing/v1;billingv1";

service BillingService {
  rpc Bill(Rate) returns (Invoice);
  rpc Ask(Rate) returns (Rate);
}

message Invoice {
  desk.v1.Order order = 1;
}

message Rate {
  string id = 1;
}
`

// deskTests are the tests of the package e2e/a by what each executed.
var deskTests = map[string][]string{
	"TestPlace":   {deskGen + "/desk.pb.go#PlaceRequest.ProtoReflect"},
	"TestPlaced":  {deskGen + "/desk.pb.go#PlaceResponse.GetId"},
	"TestCancel":  {deskGen + "/desk.pb.go#CancelRequest.GetId"},
	"TestOrder":   {deskGen + "/desk.pb.go#Order.GetSku"},
	"TestVoucher": {deskGen + "/desk.pb.go#Order_Voucher.isOrder_Paid"},
	"TestCard":    {deskGen + "/desk.pb.go#Card.String"},
	"TestLine":    {deskGen + "/desk.pb.go#Line.GetCount"},
	"TestNote":    {deskGen + "/desk.pb.go#Line_Note.GetText"},
	"TestShelf":   {deskGen + "/desk.pb.go#Shelf.GetName"},
	"TestWay":     {deskGen + "/desk.pb.go#Way.String"},
	"TestSpeed":   {deskGen + "/desk.pb.go#Speed.String"},
	// Methods protobuf keeps for old callers, which hand out the raw
	// descriptor of the whole file.
	"TestRaw":     {deskGen + "/desk.pb.go#Rest.Descriptor", deskGen + "/desk.pb.go#file_desk_v1_desk_proto_rawDescGZIP"},
	"TestService": {deskGen + "/deskv1connect/desk.connect.go#NewOrderServiceClient"},
	"TestCancels": {deskGen + "/deskv1connect/desk.connect.go#orderServiceClient.Cancel"},
	"TestReturns": {deskGen + "/deskv1connect/desk.connect.go#NewReturnServiceHandler"},
	"TestInvoice": {"gen/billing/v1/billing.pb.go#Invoice.GetOrder"},
	"TestRate":    {"gen/billing/v1/billing.pb.go#Rate.GetId"},
	"TestBills":   {"gen/billing/v1/billingv1connect/billing.connect.go#billingServiceClient.Bill"},
	"TestAsks":    {"gen/billing/v1/billingv1connect/billing.connect.go#billingServiceClient.Ask"},
	// A message no case changes: these two are asked what else they can meet.
	"TestIdle": {deskGen + "/desk.pb.go#Rest.ProtoReflect"},
	"TestSees": {deskGen + "/desk.pb.go#Rest.ProtoReflect", seeFile + "#See", seeFile + "#book.Publish"},
	// It executed none of the code generated from the file.
	"TestApart": {seeFile + "#See", deskGen + "/desk.pb.go#init", deskGen + "/desk.pb.go#file_desk_v1_desk_proto_init"},
}

// ranDeskCode are those that executed code generated from the file, which
// any change of it reached before it was told by message.
var ranDeskCode = []string{
	"TestCancel", "TestCancels", "TestCard", "TestIdle", "TestLine", "TestNote", "TestOrder", "TestPlace", "TestPlaced", "TestRaw", "TestReturns", "TestSees",
	"TestService", "TestShelf", "TestSpeed", "TestVoucher", "TestWay",
}

// deskCase is a change of the fixture. desk is the file after it, more are
// files of both trees beside the fixture's or in their place, changed the
// other files of the change, and landed those that changed between the map's
// commit and the change's base.
type deskCase struct {
	desk            string
	more            map[string]string
	changed, landed map[string]fileEdit
	levels          testimpact.Levels
	// change edits the input further.
	change func(in *testimpact.Input)
}

// deskBuilt are files that a build leaves in the working tree, where git
// ignores them: code of the generators, and of others that use it.
var deskBuilt = map[string]string{
	deskGen + "/desk.pb.go": `package deskv1

type Order struct{ Sku string }

func (x *Order) ProtoReflect() protoreflect.Message { return nil }

func (x *Order) GetSku() string { return x.Sku }

type Way int32

const (
	Way_WAY_UNSPECIFIED Way = 0
	Way_WAY_SEA Way = 1
)

var Way_name = map[int32]string{0: "WAY_UNSPECIFIED", 1: "WAY_SEA"}

var File_desk_v1_desk_proto protoreflect.FileDescriptor

func init() { file_desk_v1_desk_proto_init() }

func file_desk_v1_desk_proto_init() {}
`,
	deskGen + "/desk.pb.notes.go": `package deskv1

const ShelfNotes = "Shelf has a name."

func Describe(d protoreflect.Descriptor) string { return string(d.FullName()) }

type Sink struct{}

func (Sink) Handle(d protoreflect.Descriptor) {}
`,
	deskGen + "/deskv1connect/desk.connect.go": `package deskv1connect

import (
	"connectrpc.com/connect"
	deskv1 "example.com/repo/gen/desk/v1"
)

type OrderServiceClient interface {
	Place(context.Context, *connect.Request[deskv1.PlaceRequest]) (*connect.Response[deskv1.PlaceResponse], error)
	Cancel(context.Context, *connect.Request[deskv1.CancelRequest]) (*connect.Response[deskv1.CancelResponse], error)
}

func NewOrderServiceClient(to string) OrderServiceClient { return orderServiceClient{to} }

type orderServiceClient struct{ to string }

func (orderServiceClient) Place(context.Context, *connect.Request[deskv1.PlaceRequest]) (*connect.Response[deskv1.PlaceResponse], error) {
	return nil, nil
}

func (orderServiceClient) Cancel(context.Context, *connect.Request[deskv1.CancelRequest]) (*connect.Response[deskv1.CancelResponse], error) {
	return nil, nil
}

type OrderServiceHandler interface{ OrderServiceClient }

type Desk = OrderServiceHandler

type UnimplementedOrderServiceHandler struct{}

func NewReturnServiceHandler(of OrderServiceHandler) (string, any) { return "", of.(Desk) }
`,
	"gen/docs/docs.go": `package docs

import deskv1 "example.com/repo/gen/desk/v1"

var pages = []any{(*deskv1.Order)(nil), deskv1.Way_name, deskv1.ShelfNotes}

func Pages() string { return fmt.Sprint(pages, deskv1.File_desk_v1_desk_proto.Messages().Get(0)) }
`,
	"gen/notes-v1/notes.go": `package notes

func Write(d protoreflect.Descriptor) string { return string(d.FullName()) }
`,
	"gen/billing/v1/billing.pb.go": `package billingv1

import deskv1 "example.com/repo/gen/desk/v1"

type Rate struct{ Id string }

func (x *Rate) GetId() string { return deskv1.ShelfNotes }

type Invoice struct{ Order *deskv1.Order }

func (x *Invoice) GetOrder() *deskv1.Order { return x.Order }
`,
}

// plan plans the case, and returns the names of the tests of e2e/a it picks.
// Where a build left its files in the working tree, the plan is the same.
func (c deskCase) plan(t *testing.T) (picked []string, reasons map[string]string, plan testimpact.Plan) {
	t.Helper()
	cfg := fixtureConfig(t)
	cfg.Generated.Proto.Root = protoRoot
	old := map[string]string{
		deskFile: deskProto, billingFile: billingProto,
		"proto/stock/v1/stock.proto": "syntax = \"proto3\";\npackage stock.v1;\noption go_package = \"example.com/repo/gen/stock/v1;stockv1\";\nmessage Box {}\n",
		seeFile:                      "package see\n\nfunc See() {}\n",
		"e2e/a/a_test.go":            "package a\n",
	}
	maps.Copy(old, c.more)
	updated := maps.Clone(old)
	edits := maps.Clone(c.changed)
	if c.desk != "" {
		if edits == nil {
			edits = map[string]fileEdit{}
		}
		edits[deskFile] = fileEdit{old[deskFile], c.desk}
	}
	diff := func(files map[string]fileEdit) []testimpact.Change {
		var changes []testimpact.Change
		for _, file := range slices.Sorted(maps.Keys(files)) {
			change := testimpact.Change{Path: file, Status: 'M'}
			for i, tree := range []map[string]string{old, updated} {
				if delete(tree, file); files[file][i] != "" {
					tree[file] = files[file][i]
				} else {
					change.Status = "AD"[i]
				}
			}
			changes = append(changes, change)
		}
		return changes
	}
	var recorded []testimpact.Recorded
	names := slices.Sorted(maps.Keys(deskTests))
	for i, name := range names {
		recorded = append(recorded, passedTest("e2e/a", name, int64(10+i), deskTests[name]))
	}
	linked := []string{deskGen, deskGen + "/deskv1connect", "gen/billing/v1", "libs/names", "libs/see"}
	in := testimpact.Input{
		Config: cfg, Levels: c.levels, BuildList: &testimpact.BuildList{},
		Map: testimpact.Build("c0", "e2e", nil, recorded, map[string]testimpact.Package{
			"e2e/a": {Imports: linked}, "libs/see": {Imports: linked[:4]}, "libs/names": {}, deskGen: {}, deskGen + "/deskv1connect": {Imports: linked[:1]}, "gen/billing/v1": {Imports: linked[:1]},
		}),
		Tests:   map[string][]string{"e2e/a": names},
		Changes: diff(edits), Since: diff(c.landed),
	}
	in.Source = source{old: old, updated: updated}
	if c.change != nil {
		c.change(&in)
	}
	plan = selectPlan(t, in)
	picked, reasons = picksOf(t, plan)
	if trees, ok := in.Source.(source); ok {
		built := maps.Clone(deskBuilt)
		maps.DeleteFunc(built, func(file, _ string) bool { return trees.old[file]+trees.updated[file] != "" })
		in.Source = builtSource{trees, built}
		if _, left := picksOf(t, selectPlan(t, in)); !maps.Equal(left, reasons) {
			t.Errorf("behind a build the plan picks %q, want %q", left, reasons)
		}
	}
	for i, id := range picked {
		picked[i] = strings.TrimPrefix(id, "e2e/a ")
	}
	return picked, reasons, plan
}

// deskEdit is the file with some places changed, each held once.
func deskEdit(pairs ...string) string {
	text := deskProto
	for i := 0; i < len(pairs); i += 2 {
		text = edited(text, pairs[i], pairs[i+1])
	}
	return text
}

// A changed proto file reaches the tests that executed the code of what
// changed in it, and of what holds that, to the end.
func TestAProtoFileReachesTheTestsOfWhatChangedInIt(t *testing.T) {
	t.Parallel()
	// Of the raw descriptor every declaration of the file has a part.
	holders := []string{"TestBills", "TestInvoice", "TestOrder", "TestPlace", "TestRaw", "TestVoucher"}
	for _, c := range []struct {
		name, desk string
		want       []string
	}{
		{"a comment", deskEdit("// Place places one.", "// Place places an order."), nil},
		{"spacing", strings.ReplaceAll(deskProto, "  ", "\t"), nil},

		{"a field of a message that nothing holds", deskEdit("string name = 1;", "string name = 1;\n  string row = 2;"), []string{"TestRaw", "TestShelf"}},
		{"a field's number", deskEdit("string name = 1;", "string name = 2;"), []string{"TestRaw", "TestShelf"}},
		{"a field's type", deskEdit("string name = 1;", "bytes name = 1;"), []string{"TestRaw", "TestShelf"}},
		{"a field's name in JSON", deskEdit("string name = 1;", "string name = 1 [json_name = \"title\"];"), []string{"TestRaw", "TestShelf"}},
		{"a field's presence", deskEdit("string name = 1;", "optional string name = 1;"), []string{"TestRaw", "TestShelf"}},
		{"a reserved number", deskEdit("string name = 1;", "string name = 1;\n  reserved 9;"), []string{"TestRaw", "TestShelf"}},
		{"an option of a message", deskEdit("string name = 1;", "string name = 1;\n  option deprecated = true;"), []string{"TestRaw", "TestShelf"}},

		{"what a response holds: the rpc that returns it", deskEdit("message PlaceResponse {\n  string id = 1;", "message PlaceResponse {\n  string id = 1;\n  string note = 2;"), []string{"TestPlaced", "TestRaw"}},
		{"what a request holds: the rpcs that take it", deskEdit("message CancelRequest {\n  string id = 1;", "message CancelRequest {\n  string id = 1;\n  string note = 2;"), []string{"TestCancel", "TestCancels", "TestRaw"}},
		{"a message of a oneof", deskEdit("string number = 1;", "string number = 1;\n  string name = 2;"), append([]string{"TestCard"}, holders...)},
		{"a message of a map", deskEdit("int64 count = 1;", "int32 count = 1;"), append([]string{"TestLine"}, holders...)},
		{"a message within one", deskEdit("string text = 1;", "string text = 1;\n    string by = 2;"), append([]string{"TestLine", "TestNote"}, holders...)},
		{"a value of an enum: nothing calls code of an enum it reads", deskEdit("WAY_SEA = 1;", "WAY_SEA = 1;\n  WAY_AIR = 2;"), append([]string{"TestWay"}, holders...)},
		{"a value of an enum that nothing holds", deskEdit("SPEED_UNSPECIFIED = 0;", "SPEED_UNSPECIFIED = 0;\n  SPEED_FAST = 1;"), []string{"TestRaw", "TestSpeed"}},
		{"a value that is the default of a field", deskEdit("WAY_UNSPECIFIED = 0;", "WAY_NONE = 0;"), append([]string{"TestWay"}, holders...)},

		{"a message that came", deskProto + "\nmessage Parcel {\n  string id = 1;\n}\n", []string{"TestRaw"}},
		{"a message that came before the others", deskEdit("message PlaceRequest {", "message Parcel {}\n\nmessage PlaceRequest {"), []string{"TestRaw"}},
		{"a message that went", deskEdit("message Shelf {\n  string name = 1;\n}\n\n", ""), []string{"TestRaw", "TestShelf"}},
		{"a message that has another name", deskEdit("message Shelf {", "message Rack {"), []string{"TestRaw", "TestShelf"}},
		{"a message that is one's own now", deskEdit("\n  message Note {\n    string text = 1;\n  }\n", "", "message Shelf {", "message Note {\n  string text = 1;\n}\n\nmessage Shelf {"), append([]string{"TestLine", "TestNote"}, holders...)},

		{"an rpc that came", deskEdit("  // Place places one.\n", "  rpc Track(CancelRequest) returns (CancelResponse);\n"), []string{"TestCancels", "TestRaw", "TestService"}},
		{"an option of an rpc", deskEdit("option deprecated = true;", "option deprecated = false;"), []string{"TestCancels", "TestRaw", "TestService"}},
		{"an rpc of the other service", deskEdit("rpc Return(CancelRequest)", "rpc Return(PlaceResponse)"), []string{"TestRaw", "TestReturns"}},
		{"a service that went", deskEdit("service ReturnService {\n  rpc Return(CancelRequest) returns (CancelResponse);\n}\n\n", ""), []string{"TestRaw", "TestReturns"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, reasons, plan := deskCase{desk: c.desk}.plan(t)
			if want := slices.Sorted(slices.Values(c.want)); !slices.Equal(got, want) || len(plan.Notes) > 0 {
				t.Errorf("picked %q, want %q (reasons %q, notes %q)", got, want, reasons, plan.Notes)
			}
			if unreached := slices.Contains(plan.Unreached, deskFile); unreached != (len(got) == 0) {
				t.Errorf("it reaches no test = %v, and picked %q", unreached, got)
			}
			if reason := reasons["e2e/a TestInvoice"]; reason != "" && !strings.Contains(reason, ", generated from "+billingFile+", which holds what changed in "+deskFile+" (") {
				t.Errorf("TestInvoice, which executed no code of the file, is picked for %q", reason)
			}
		})
	}
}

// What the change says of the whole file, or what cannot be read, reaches
// every test that executed code generated from it, as any change once did, and
// the plan says why.
func TestAProtoFileThatChangedAsAWholeReachesEveryTestOfItsCode(t *testing.T) {
	t.Parallel()
	shelf := deskEdit("string name = 1;", "string name = 1;\n  string row = 2;")
	parcel := deskProto + "\nmessage Parcel {}\n"
	const extending = "syntax = \"proto2\";\npackage more.v1;\nimport \"desk/v1/desk.proto\";\noption go_package = \"example.com/repo/gen/more/v1;morev1\";\nextend desk.v1.Shelf {\n  optional string note = 100;\n}\n"
	for _, c := range []struct {
		name string
		deskCase
		why string
		// more are tests that other files of the change reach.
		more []string
	}{
		{name: "its syntax", deskCase: deskCase{desk: deskEdit(`syntax = "proto3";`, `edition = "2023";`)}, why: `"syntax = "proto3"" changed, or something came before it`},
		{name: "its package", deskCase: deskCase{desk: deskEdit("package desk.v1;", "package desk.v2;")}, why: `"package desk . v1" changed, or something came before it`},
		{
			name: "its package, and a test reads its descriptor alone",
			deskCase: deskCase{desk: deskEdit("package desk.v1;", "package desk.v2;"), more: map[string]string{
				"e2e/a/a_test.go": "package a\n\nimport deskv1 \"example.com/repo/gen/desk/v1\"\n\nfunc TestApart(t *testing.T) { _ = deskv1.File_desk_v1_desk_proto.Path() }\n",
			}},
			why: `"package desk . v1" changed, or something came before it`, more: []string{"TestApart"},
		},
		{name: "an import", deskCase: deskCase{desk: deskEdit("package desk.v1;\n", "package desk.v1;\n\nimport \"stock/v1/stock.proto\";\n")}, why: `"option go_package = "example.com/repo/gen/desk/v1;deskv1"" changed, or something came before it`},
		{name: "an option of the file", deskCase: deskCase{desk: deskProto + "option java_package = \"desk\";\n"}, why: `"option java_package = "desk"" came`},
		{name: "an extension", deskCase: deskCase{desk: deskProto + "extend google.protobuf.FieldOptions {\n  bool secret = 51101;\n}\n"}, why: `"extend google . protobuf" came`},
		{name: "the order of its messages", deskCase: deskCase{desk: deskEdit("message Rest {}\n\n", "", "message Card {", "message Rest {}\n\nmessage Card {")}, why: "its declarations stand in another order"},
		{name: "a file that cannot be read", deskCase: deskCase{desk: deskEdit("message Rest {}", "message Rest {")}, why: "it cannot be read"},
		{name: "a file that could not be read", deskCase: deskCase{more: map[string]string{deskFile: deskEdit("message Rest {}", "message Rest {")}, desk: deskProto}, why: "a version of it cannot be read"},
		{name: "a file that is new since the map's commit", deskCase: deskCase{changed: map[string]fileEdit{deskFile: {"", deskProto}}}, why: "it is new since the map's commit"},
		{name: "a file that went", deskCase: deskCase{changed: map[string]fileEdit{deskFile: {deskProto, ""}}}, why: "it is gone"},

		{
			name:     "a message that came with the name another file of the package has",
			deskCase: deskCase{desk: parcel, more: map[string]string{"proto/desk/v1/more.proto": "syntax = \"proto3\";\npackage desk.v1;\noption go_package = \"example.com/repo/gen/desk/v1;deskv1\";\nmessage Parcel {}\n"}},
			why:      "it came to declare desk.v1.Parcel, as proto/desk/v1/more.proto does",
		},
		{
			name:     "an enum's value with the name another enum's has",
			deskCase: deskCase{desk: deskEdit("WAY_SEA = 1;", "WAY_SEA = 1;\n  WAY_AIR = 2;"), more: map[string]string{"proto/desk/v1/more.proto": "syntax = \"proto3\";\npackage desk.v1;\noption go_package = \"example.com/repo/gen/desk/v1;deskv1\";\nenum Kind {\n  WAY_AIR = 0;\n}\n"}},
			why:      "it came to declare desk.v1.WAY_AIR, as proto/desk/v1/more.proto does",
		},
		{name: "a message that is extended", deskCase: deskCase{desk: shelf, more: map[string]string{"proto/more/v1/more.proto": extending}}, why: "an extension of proto/more/v1/more.proto is of what changed, or holds it"},
		{
			name:     "a file that declares all of it again",
			deskCase: deskCase{desk: shelf, more: map[string]string{billingFile: edited(billingProto, "import \"desk", "import public \"desk")}},
			why:      billingFile + " declares all of it again (import public)",
		},
		{name: "a file that cannot be read may import it", deskCase: deskCase{desk: shelf, more: map[string]string{billingFile: billingProto + "message {"}}, why: billingFile + " cannot be read"},
		{
			name:     "a file that holds what changed, and whose code goes nowhere the config knows",
			deskCase: deskCase{desk: deskEdit("string sku = 1;", "string sku = 1;\n  string note = 6;"), more: map[string]string{billingFile: edited(billingProto, "example.com/repo/", "example.org/")}},
			why:      billingFile + ", which holds what changed, names no go_package of the workspace",
		},
		{name: "a tree whose files cannot be listed", deskCase: deskCase{desk: shelf, change: func(in *testimpact.Input) { in.Source = unlistedSource{in.Source.(source)} }}, why: "the files of the tree cannot be listed", more: []string{"TestApart", "TestRate"}},
		{name: "a map whose tests run code no recording follows", deskCase: deskCase{desk: shelf, change: func(in *testimpact.Input) { in.Map.Imported = true }}, why: "the map is imported, and its tests run code no recording follows"},
		{
			name: "generated code that one test process builds for the others",
			deskCase: deskCase{desk: shelf, change: func(in *testimpact.Input) {
				in.Config.Shared = []testimpact.Share{{Paths: []string{deskGen + "/"}, Package: "libs/see", Entry: "See"}}
			}},
			why: deskGen + "/desk.pb.go, generated from " + deskFile + ", is part of what one test process builds for the others",
		},
		{
			name: "it changed in a service alone",
			deskCase: deskCase{desk: deskEdit("option deprecated = true;", "option deprecated = false;"), change: func(in *testimpact.Input) {
				in.Config.Shared = []testimpact.Share{{Paths: []string{deskGen + "/deskv1connect/"}, Package: "libs/see", Entry: "See"}}
			}},
			why: deskGen + "/deskv1connect/desk.connect.go, generated from " + deskFile + ", is part of what one test process builds for the others",
		},
		{
			name: "code of a generator nobody knows that runs as the process starts",
			deskCase: deskCase{desk: shelf, change: func(in *testimpact.Input) {
				in.Map.Funcs = append(in.Map.Funcs, deskGen+"/desk.pb.rules.go#init")
			}},
			why: deskGen + "/desk.pb.rules.go, generated from " + deskFile + " by a generator nobody knows, runs code as the process starts",
		},
		{
			name:     "a landing changed it too, and nobody can read the change's base",
			deskCase: deskCase{desk: shelf, change: func(in *testimpact.Input) { in.Since = in.Changes }},
			why:      "it changed before the change too, and the change's base cannot be read",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, _, plan := c.plan(t)
			for _, name := range slices.Concat(ranDeskCode, c.more) {
				if !slices.Contains(got, name) {
					t.Errorf("%s is not picked (picked %q)", name, got)
				}
			}
			if slices.Contains(got, "TestRate") && !slices.Contains(c.more, "TestRate") {
				t.Errorf("picked %q, a test of another file's code", got)
			}
			if note := deskFile + " changed: every test that executed code generated from it runs: " + c.why; !slices.Contains(plan.Notes, note) {
				t.Errorf("notes %q, want %q", plan.Notes, note)
			}
		})
	}
}

// A file that a landing changed too is held against the map's commit's version,
// which the records are of, and against the base's, from which alone what the
// change took back differs. Where the change took back all that landed, the tree
// is the one of the map's commit.
func TestAProtoFileThatALandingChangedTooIsJudgedFromItsBaseAsWell(t *testing.T) {
	t.Parallel()
	const shelf, row, card, name = "string name = 1;", "string name = 1;\n  string row = 2;", "string number = 1;", "string number = 1;\n  string name = 2;"
	holders := []string{"TestBills", "TestCard", "TestInvoice", "TestOrder", "TestPlace", "TestRaw", "TestVoucher"}
	for _, c := range []struct {
		name, base, desk string
		// landed is another file that a landing changed, and that the change leaves.
		landed string
		want   []string
	}{
		{"the change does more", deskEdit(shelf, row), deskEdit(shelf, row, card, name), "", append([]string{"TestShelf"}, holders...)},
		{"the change takes back all that landed", deskEdit(shelf, row), deskProto, "", nil},
		{"the change takes the landing back, and another stays", deskEdit(shelf, row), deskProto, "docs/plan.md", []string{"TestRaw", "TestShelf"}},
		{
			// No recording ran the old code by the new versions of the modules: each
			// record of the file's code is older than that.
			"the change takes the landing back, and a landing of the module's file stays", deskEdit(shelf, row), deskProto, "e2e/go.mod",
			append([]string{"TestRaw", "TestShelf"}, ranDeskCode...),
		},
		{"the change takes back the landing that took the file", "", deskProto, "docs/plan.md", ranDeskCode},
		{"the change takes the landing back and does something else", deskEdit(shelf, row), deskEdit(card, name), "", append([]string{"TestShelf"}, holders...)},
		{"the landing wrote a comment", deskEdit("// Place places one.", "// Place."), deskEdit("// Place places one.", "// Place.", card, name), "", holders},
		{"the change writes a comment", deskEdit(shelf, row), deskEdit(shelf, row, "// Place places one.", "// Place."), "", []string{"TestRaw", "TestShelf"}},
		{"the base cannot be read", deskEdit(shelf, "string"), deskEdit(shelf, row), "", ranDeskCode},
		{"the base says something of the whole file", deskEdit("package desk.v1;", "package desk.v2;"), deskEdit(shelf, row), "", ranDeskCode},
	} {
		landed := map[string]fileEdit{}
		if c.landed != "" {
			landed[c.landed] = fileEdit{"old", "new"}
		}
		got, reasons, plan := deskCase{desk: c.desk, changed: map[string]fileEdit{}, landed: landed, change: func(in *testimpact.Input) {
			trees := in.Source.(source)
			base := maps.Clone(trees.old)
			if base[deskFile] = c.base; c.base == "" {
				delete(base, deskFile)
			}
			in.Source, in.Since = baseSource{trees, base}, append(in.Since, in.Changes...)
		}}.plan(t)
		if want := slices.Compact(slices.Sorted(slices.Values(c.want))); !slices.Equal(got, want) {
			t.Errorf("%s: picked %q, want %q (reasons %q, notes %q)", c.name, got, want, reasons, plan.Notes)
		}
	}
}

// Which records are older than their code is not told by message: a landing of
// a proto file marks every record that holds code of it, but for one that
// changed comments alone.
func TestALandingOfAProtoFileMarksTheRecordsOfItsCode(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, landed string
		want         []string
	}{
		{"a field", deskEdit("string name = 1;", "string name = 1;\n  string row = 2;"), ranDeskCode},
		{"a comment", deskEdit("// Place places one.", "// Place."), nil},
	} {
		// Every test whose record is old runs for a change of a package that
		// came since the map's commit, which its record cannot show.
		got, reasons, plan := deskCase{
			landed:  map[string]fileEdit{deskFile: {deskProto, c.landed}, "libs/fresh/fresh.go": {"", "package fresh\n"}},
			changed: map[string]fileEdit{"libs/fresh/more.go": {"", "package fresh\n"}},
		}.plan(t)
		if !slices.Equal(got, c.want) || slices.ContainsFunc(plan.Notes, func(note string) bool { return strings.HasPrefix(note, deskFile) }) {
			t.Errorf("%s: picked %q, want %q (reasons %q, notes %q)", c.name, got, c.want, reasons, plan.Notes)
		}
		for test, reason := range reasons {
			if !strings.HasPrefix(reason, "its record is older than the code it runs (executed "+deskGen) {
				t.Errorf("%s: %s runs for %q", c.name, test, reason)
			}
		}
	}
}

// What a test meets of a proto file is read off the functions that it executed,
// and a record that is older than its code does not say which these are by now.
// A test with such a record that is not seen to meet what changed runs as before,
// but at the level that trusts it, and where nothing but comments changed. What
// landed is read for no other change.
func TestAnOlderRecordDoesNotSayWhatATestMeetsOfAProtoFile(t *testing.T) {
	t.Parallel()
	shelf := deskEdit("string name = 1;", "string name = 1;\n  string row = 2;")
	const older = "its record is older than the code it runs (executed " + seeFile + " See, which changed, since the map's commit), and the change touches " + deskFile +
		", in a part that the record does not show its test to meet: the test may come to that through a function its record does not hold"
	helper := map[string]string{"e2e/a/a_test.go": "package a\n\nimport deskv1 \"example.com/repo/gen/desk/v1\"\n\nfunc path() string { return deskv1.File_desk_v1_desk_proto.Path() }\n\nfunc TestIdle(t *testing.T) { _ = path() }\n"}
	came := testimpact.Levels{Stale: "came"}
	for _, c := range []struct {
		name string
		deskCase
		// sees is what the code that landed does, want are the tests that run,
		// those of old for their record's age, and read says that what landed was
		// read for that.
		sees      string
		want, old []string
		read      bool
	}{
		{"a field", deskCase{desk: shelf}, "", []string{"TestRaw", "TestSees", "TestShelf"}, []string{"TestSees"}, true},
		{"a field, at the level that trusts such a record", deskCase{desk: shelf, levels: came}, "", []string{"TestRaw", "TestShelf"}, nil, false},
		// It executed no code generated from the file.
		{"a field, beside a helper that reads the descriptor", deskCase{desk: shelf, more: helper}, "", []string{"TestApart", "TestIdle", "TestRaw", "TestSees", "TestShelf"}, []string{"TestApart", "TestSees"}, true},
		{"a field of the message that the test made", deskCase{desk: deskEdit("message Rest {}", "message Rest {\n  string name = 1;\n}")}, "", []string{"TestIdle", "TestRaw", "TestSees"}, nil, true},
		{"a comment", deskCase{desk: deskEdit("// Place places one.", "// Place.")}, "", nil, nil, false},
		{"all of the file", deskCase{desk: deskEdit("package desk.v1;", "package desk.v2;")}, "", ranDeskCode, nil, false},
		// Every test that would be asked runs for what landed already.
		{"a field that the code that landed may see", deskCase{desk: shelf}, "Shelf", ranDeskCode, nil, false},
	} {
		c.landed = map[string]fileEdit{seeFile: {"package see\n\nfunc See() {}\n", "package see\n\nfunc See() { println(" + c.sees + ") }\n"}}
		got, reasons, plan := c.plan(t)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: picked %q, want %q (reasons %q)", c.name, got, c.want, reasons)
		}
		for test, reason := range reasons {
			if old := slices.Contains(c.old, strings.TrimPrefix(test, "e2e/a ")); old != (reason == older) {
				t.Errorf("%s: %s runs for %q", c.name, test, reason)
			}
		}
		if read := testimpact.SinceRead(plan) != nil; read != c.read {
			t.Errorf("%s: what landed was read: %t, want %t", c.name, read, c.read)
		}
	}
}

// A function generated for what changed that a test executes in one run and
// not in another may be executed by any test of the file's code the next time.
func TestAGeneratedFunctionExecutedSometimesReachesTheTestsOfTheFile(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		levels testimpact.Levels
		want   []string
	}{
		{testimpact.Levels{}, ranDeskCode},
		{testimpact.Levels{Sometimes: "function"}, []string{"TestRaw", "TestShelf"}},
	} {
		got, reasons, _ := deskCase{desk: deskEdit("string name = 1;", "string name = 1;\n  string row = 2;"), levels: c.levels, change: func(in *testimpact.Input) {
			in.Map.Sometimes = []int{slices.Index(in.Map.Funcs, deskGen+"/desk.pb.go#Shelf.GetName")}
		}}.plan(t)
		if !slices.Equal(got, c.want) {
			t.Errorf("sometimes=%s: picked %q, want %q (reasons %q)", c.levels.Sometimes, got, c.want, reasons)
		}
	}
}

// The code of other generators is told by the names of messages and services
// too, and what they do not explain counts as changed.
func TestCodeOfOtherGeneratorsIsToldByTheNamesInIt(t *testing.T) {
	t.Parallel()
	const pb, checks, stubs, gateway = deskGen + "/desk.pb.go#", deskGen + "/desk.pb.validate.go#", deskGen + "/desk_grpc.pb.go#", deskGen + "/desk.pb.gw.go#"
	field := deskEdit("string name = 1;", "string name = 1;\n  string row = 2;")
	service := deskEdit("option deprecated = true;", "option deprecated = false;")
	response := deskEdit("message PlaceResponse {\n  string id = 1;", "message PlaceResponse {\n  string id = 1;\n  string note = 2;")
	for _, c := range []struct {
		name, desk, executed string
		want                 bool
	}{
		{"a builder of a changed message", field, pb + "Shelf_builder.Build", true},
		{"a type for the oneof of one that did not", field, pb + "case_Order_Paid.String", false},
		{"a type no message explains", field, pb + "helper.Do", true},
		{"a function beside the types", field, pb + "newHelper", true},
		{"a type for the oneof of a message within a changed one", deskEdit("int64 count = 1;", "int32 count = 1;"), pb + "Line_Note_Text.isLine_Note_Body", true},
		{"a file of that name in another package", field, "gen/other/v1/desk.pb.go#Shelf.GetName", false},
		{"the raw descriptor of the file", field, pb + "file_desk_v1_desk_proto_rawDescGZIP", true},
		{"a method that hands it out", field, pb + "Rest.Descriptor", true},
		{"one of an enum", field, pb + "Speed.EnumDescriptor", true},
		{"the descriptor of an enum alone", field, pb + "Speed.Descriptor", false},
		{"a file that is named another way", field, deskGen + "/desktop.go#Open", false},
		{"the check of a changed message", field, checks + "Shelf.Validate", true},
		{"the check of another", field, checks + "Card.Validate", false},
		{"a function of no message", field, checks + "matches", true},
		{"a function that starts as a message's name does", field, checks + "Card_matches", true},
		{"a stub of a changed service", service, stubs + "_OrderService_Place_Handler", true},
		{"a stub of another", service, stubs + "_ReturnService_Return_Handler", false},
		{"a stub of an rpc that returns a changed message", response, stubs + "_OrderService_Place_Handler", true},
		{"a stub of another rpc", response, stubs + "_OrderService_Cancel_Handler", false},
		{"a gateway's function of the rpc", response, gateway + "request_OrderService_Place_0", true},
		{"a function for the whole service", response, gateway + "RegisterOrderServiceHandler", true},
		{"a function for another service", response, gateway + "RegisterReturnServiceHandler", false},
		{"a stub for the whole service, which holds no message", response, stubs + "RegisterOrderServiceServer", false},
		{"a file of a longer name", field, deskGen + "/desk_notes.pb.go#Note.GetText", false},
		{"a service that has the changed one's name, of a file that imports it", service, "gen/billing/v1/billingv1connect/billing.connect.go#orderServiceClient.Sum", false},
		{"what runs as the process starts, of a file that holds nothing that changed", field, "gen/billing/v1/billing.pb.rules.go#init", false},
	} {
		got, reasons, plan := deskCase{desk: c.desk, more: map[string]string{billingFile: billingProto + "\nservice OrderService {\n  rpc Sum(Rate) returns (Rate);\n}\n", "proto/desk/v1/desk_notes.proto": "syntax = \"proto3\";\npackage desk.v1;\noption go_package = \"example.com/repo/gen/desk/v1;deskv1\";\nmessage Memo {}\n"}, change: func(in *testimpact.Input) {
			// TestRate's own code is of another file.
			at := slices.IndexFunc(in.Map.Tests, func(test testimpact.Test) bool { return test.Name == "TestRate" })
			in.Map.Funcs = append(in.Map.Funcs, c.executed)
			in.Map.Tests[at].Executed = append(in.Map.Tests[at].Executed, len(in.Map.Funcs)-1)
		}}.plan(t)
		if slices.Contains(got, "TestRate") != c.want || len(plan.Notes) > 0 {
			t.Errorf("%s: a test that executed %s is picked = %v, want %v (reasons %q, notes %q)", c.name, c.executed, !c.want, c.want, reasons, plan.Notes)
		}
	}
}

// A comment is copied into the generated code, which reaches the tests that
// read that as a text, and those of a generator that may write it into one.
func TestACommentReachesTheTestsThatReadGeneratedCodeAsAText(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, opened, executed, see string
		landed                      map[string]fileEdit
		want                        bool
	}{
		{name: "nothing"},
		{name: "a generated file", opened: deskGen + "/desk.pb.go", want: true},
		{name: "a file of the tree", opened: seeFile},
		{name: "a test's data", opened: "e2e/a/testdata/out.txt"},
		{name: "code of another generator", executed: "gen/docs/docs.go#Page.Text", want: true},
		{name: "code of typed queries", executed: "gen/queries/db.go#New"},
		{name: "one that the tree holds since", opened: "gen/docs/desk.json", landed: map[string]fileEdit{"gen/docs/desk.json": {"", "{}"}}},
		{name: "what another generator wrote beside the messages", see: "fmt.Sprint(deskv1.ShelfNotes)", want: true},
		{name: "a value of an enum", see: "fmt.Sprint(deskv1.Way_WAY_SEA)"},
	} {
		if c.see != "" {
			c.executed = seeFile + "#See"
		}
		got, reasons, plan := deskCase{desk: deskEdit("// Place places one.", "// Place."), more: map[string]string{seeFile: seeing(c.see)}, landed: c.landed, change: func(in *testimpact.Input) {
			at := slices.IndexFunc(in.Map.Tests, func(test testimpact.Test) bool { return test.Name == "TestIdle" })
			if c.opened != "" {
				in.Map.Tests[at].Read = []string{c.opened}
			}
			if c.executed != "" {
				in.Map.Funcs = append(in.Map.Funcs, "gen/queries/orders.sql.go#Queries.Get", c.executed, c.executed+"More")
				in.Map.Tests[at].Executed = append(in.Map.Tests[at].Executed, len(in.Map.Funcs)-2, len(in.Map.Funcs)-1)
			}
		}}.plan(t)
		// The function See is executed by two others too.
		got = slices.DeleteFunc(got, func(name string) bool { return c.see != "" && (name == "TestApart" || name == "TestSees") })
		if want := map[bool][]string{true: {"TestIdle"}}[c.want]; !slices.Equal(got, want) {
			t.Errorf("%s: picked %q, want %q (reasons %q)", c.name, got, want, reasons)
		}
		// One function of a file says it, however many the test executed.
		if c.want && len(plan.Picks[len(plan.Picks)-1].All) != 1 {
			t.Errorf("%s: picked for %+v of %q", c.name, plan.Picks, plan.PickReasons)
		}
	}
}

// Generated code, and code that uses it, may not compile after a change, which
// every test of a binary shows: one runs where no other does.
func TestOneTestShowsWhatOnlyTheCompilerTells(t *testing.T) {
	t.Parallel()
	const rest, shelf = deskGen + "/desk.pb.go#Rest.ProtoReflect", deskGen + "/desk.pb.go#Shelf.GetName"
	came := deskEdit("string name = 1;", "string name = 1;\n  string row = 2;")
	went := deskEdit("  string name = 1;\n", "")
	speedier := deskEdit("SPEED_UNSPECIFIED = 0;", "SPEED_UNSPECIFIED = 0;\n  SPEED_FAST = 1;")
	const built, used = "it is built with the code generated from " + deskFile + ", which changed, and no other test that is runs", "its package may use what " + deskFile + ", which changed, declares no more or in another way, and no other test of it runs"
	for _, c := range []struct {
		name, desk      string
		sometimes, none bool
		levels          testimpact.Levels
		want            map[string]string
	}{
		{name: "a comment", desk: deskEdit("// Place places one.", "// Place.")},
		{name: "a value that came, whose code none executed", desk: speedier, want: map[string]string{"TestQuick": built}},
		{name: "a field that came, whose code one did", desk: came, want: map[string]string{"e2e/b TestShelf": ""}},
		{name: "a value that is another", desk: deskEdit("SPEED_UNSPECIFIED = 0;", "SPEED_NONE = 0;"), want: map[string]string{"TestQuick": used, "e2e/b TestRest": used, "e2e/c TestRest": used}},
		{name: "a field that went, whose code one executed", desk: went, want: map[string]string{"TestQuick": used, "e2e/b TestShelf": "", "e2e/c TestRest": used}},
		{name: "an rpc that came", desk: deskEdit("  // Place places one.\n", "  rpc Track(CancelRequest) returns (CancelResponse);\n"), want: map[string]string{"TestQuick": used, "e2e/b TestRest": used, "e2e/c TestRest": used}},
		{name: "an rpc's option", desk: deskEdit("option deprecated = true;", "option deprecated = false;"), want: map[string]string{"TestQuick": built}},
		{name: "a value that is another, of a file whose code none executed", desk: deskEdit("SPEED_UNSPECIFIED = 0;", "SPEED_NONE = 0;"), none: true},
		{name: "one that came to such a file", desk: speedier, none: true},
		{name: "a level takes one that the widest picks", desk: went, sometimes: true, levels: testimpact.Levels{Sometimes: "function"}, want: map[string]string{"TestRest": used, "e2e/b TestShelf": "", "e2e/c TestRest": used}},
	} {
		got, reasons, plan := deskCase{desk: c.desk, levels: c.levels, change: func(in *testimpact.Input) {
			packages := in.Map.Packages
			packages["e2e/b"], packages["e2e/c"], packages["e2e/d"] = packages["e2e/a"], packages["e2e/a"], packages["e2e/a"]
			in.Tests = map[string][]string{"e2e/a": {"TestQuick", "TestRest"}, "e2e/b": {"TestRest", "TestShelf"}, "e2e/c": {"TestRest"}, "e2e/d": {"TestNone"}}
			in.Map = testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
				passedTest("e2e/a", "TestQuick", 1, nil), passedTest("e2e/a", "TestRest", 40, []string{rest}),
				passedTest("e2e/b", "TestRest", 20, []string{rest}), passedTest("e2e/b", "TestShelf", 30, []string{shelf}),
				passedTest("e2e/c", "TestRest", 10, []string{rest}),
				passedTest("e2e/d", "TestNone", 5, nil),
			}, packages)
			if c.sometimes {
				in.Map.Sometimes = []int{slices.Index(in.Map.Funcs, shelf)}
			}
			for at := range in.Map.Tests {
				if c.none {
					in.Map.Tests[at].Executed = nil
				}
			}
		}}.plan(t)
		want := slices.Sorted(maps.Keys(c.want))
		if slices.Sort(got); !slices.Equal(got, want) || slices.Contains(plan.Unreached, deskFile) != (len(want) == 0) {
			t.Errorf("%s: picked %q, want %q (reasons %q), and it reaches none: %q", c.name, got, want, reasons, plan.Unreached)
			continue
		}
		for id, why := range c.want {
			if !strings.HasPrefix(id, "e2e/") {
				id = "e2e/a " + id
			}
			if why != "" && reasons[id] != why {
				t.Errorf("%s: %s is picked for %q, want %q", c.name, id, reasons[id], why)
			}
		}
	}
}

// Two files that import each other are none that a generator takes, and end no
// plan.
func TestFilesThatImportEachOtherAreReadOnce(t *testing.T) {
	t.Parallel()
	const imports = "option go_package = \"example.com/repo/gen/desk/v1;deskv1\";"
	desk := deskEdit(imports, imports+"\nimport \"billing/v1/billing.proto\";")
	got, reasons, plan := deskCase{more: map[string]string{deskFile: desk}, desk: edited(desk, "string number = 1;", "string number = 1;\n  string name = 2;")}.plan(t)
	if want := []string{"TestBills", "TestCard", "TestInvoice", "TestOrder", "TestPlace", "TestRaw", "TestVoucher"}; !slices.Equal(got, want) {
		t.Errorf("picked %q, want %q (reasons %q, notes %q)", got, want, reasons, plan.Notes)
	}
}

// What holds a changed message in a file that imports one that imports its file
// is reached too, and a name that two files have had all along is no reason for
// more.
func TestAMessageIsHeldThroughFilesAndFiles(t *testing.T) {
	t.Parallel()
	const report = "gen/report/v1/report.pb.go#Report.GetInvoices"
	got, reasons, plan := deskCase{desk: deskEdit("string number = 1;", "string number = 1;\n  string name = 2;"), more: map[string]string{
		"proto/report/v1/report.proto": "syntax = \"proto3\";\npackage report.v1;\nimport \"billing/v1/billing.proto\";\noption go_package = \"example.com/repo/gen/report/v1;reportv1\";\nmessage Report { repeated billing.v1.Invoice invoices = 1; }\n",
		"proto/desk/v2/desk.proto":     "syntax = \"proto3\";\npackage desk.v1;\noption go_package = \"example.com/repo/gen/desk/v2;deskv2\";\nmessage Card {}\n",
	}, change: func(in *testimpact.Input) {
		at := slices.IndexFunc(in.Map.Tests, func(test testimpact.Test) bool { return test.Name == "TestRate" })
		in.Map.Funcs = append(in.Map.Funcs, report)
		in.Map.Tests[at].Executed = append(in.Map.Tests[at].Executed, len(in.Map.Funcs)-1)
	}}.plan(t)
	if want := []string{"TestBills", "TestCard", "TestInvoice", "TestOrder", "TestPlace", "TestRate", "TestRaw", "TestVoucher"}; !slices.Equal(got, want) {
		t.Errorf("picked %q, want %q (reasons %q, notes %q)", got, want, reasons, plan.Notes)
	}
}

// A rule in the text of an option asks for a value of an enum by its full name:
// the message it is a rule for holds the enum, in a file that does not import
// that of the enum too, and so does what holds the message.
func TestAMessageIsHeldByTheRuleOfAnother(t *testing.T) {
	t.Parallel()
	const box, report = "gen/stock/v1/stock.pb.go#Box.GetWay", "gen/report/v1/report.pb.go#Report.GetBox"
	stock := func(rule string) string {
		return "syntax = \"proto3\";\npackage stock.v1;\noption go_package = \"example.com/repo/gen/stock/v1;stockv1\";\nmessage Box { int32 way = 1 [(rule) = \"" + rule + "\"]; }\n"
	}
	ruled := deskEdit("string name = 1;", "string name = 1 [(rule) = \"this != 'desk.v1.Speed'\"];")
	speed := []string{"SPEED_UNSPECIFIED = 0;", "SPEED_UNSPECIFIED = 0;\n  SPEED_FAST = 1;"}
	for _, c := range []struct {
		name             string
		file, stock, ran string
		edit, want       []string
	}{
		{"a message of the file", ruled, "", box, speed, []string{"TestRaw", "TestShelf", "TestSpeed"}},
		{"one of a file that does not import it", deskProto, stock("this != desk.v1.Speed.SPEED_FAST"), box, speed, []string{"TestRate", "TestRaw", "TestSpeed"}},
		{"one whose rule has a letter by its number", deskProto, stock(`this != desk.v1.Sp\x65ed.SPEED_FAST`), box, speed, []string{"TestRate", "TestRaw", "TestSpeed"}},
		{"what holds that one", deskProto, stock("this != desk.v1.Speed.SPEED_FAST"), report, speed, []string{"TestRate", "TestRaw", "TestSpeed"}},
		{"a rule that asks for what went", deskProto, stock("this != desk.v1.Speed.SPEED_FAST"), box, []string{"enum Speed {\n  SPEED_UNSPECIFIED = 0;\n}\n", ""}, []string{"TestRate", "TestRaw", "TestSpeed"}},
		{"a rule that asks for another one", deskProto, stock("this != desk.v1.Way.WAY_SEA"), box, speed, []string{"TestRaw", "TestSpeed"}},
		{"one that asks for what holds it", deskProto, stock("billing.v1.Invoice{}.order.sku == ''"), box, []string{"string sku = 1;", "bytes sku = 1;"}, []string{"TestBills", "TestInvoice", "TestOrder", "TestPlace", "TestRate", "TestRaw", "TestVoucher"}},
	} {
		more := map[string]string{
			deskFile:                       c.file,
			"proto/report/v1/report.proto": "syntax = \"proto3\";\npackage report.v1;\nimport \"stock/v1/stock.proto\";\noption go_package = \"example.com/repo/gen/report/v1;reportv1\";\nmessage Report { stock.v1.Box box = 1; }\n",
		}
		if c.stock != "" {
			more["proto/stock/v1/stock.proto"] = c.stock
		}
		got, reasons, plan := deskCase{desk: edited(c.file, c.edit[0], c.edit[1]), more: more, change: func(in *testimpact.Input) {
			at := slices.IndexFunc(in.Map.Tests, func(test testimpact.Test) bool { return test.Name == "TestRate" })
			in.Map.Funcs = append(in.Map.Funcs, c.ran)
			in.Map.Tests[at].Executed = append(in.Map.Tests[at].Executed, len(in.Map.Funcs)-1)
		}}.plan(t)
		if !slices.Equal(got, c.want) || len(plan.Notes) > 0 {
			t.Errorf("%s: picked %q, want %q (reasons %q, notes %q)", c.name, got, c.want, reasons, plan.Notes)
		}
	}
}

// A proto file that no compiler takes gets a plan too, whether it is the changed
// one or one that imports it: one in which something stands where it may not,
// and some whose words are changed at random, from a fixed seed, but for those
// that say where the code goes.
func TestADamagedProtoFileHasAPlan(t *testing.T) {
	t.Parallel()
	within := "message Rest { service Place { rpc Do(PlaceRequest) returns (PlaceResponse); } }"
	for _, c := range []deskCase{
		{desk: deskEdit("message Rest {}", within)},
		{desk: deskEdit("service ReturnService {", "message ReturnService {")},
		{desk: deskEdit("service ReturnService {", "enum ReturnService {")},
		{desk: shelf, more: map[string]string{billingFile: edited(billingProto, "service BillingService {", "message BillingService {")}},
	} {
		if got, reasons, _ := c.plan(t); !slices.Contains(got, "TestRaw") {
			t.Errorf("picked %q for a changed file (reasons %q)", got, reasons)
		}
	}
	random := rand.New(rand.NewPCG(3, 4))
	kinds := []string{"service", "rpc", "message", "enum", "oneof", "extend", "group", "option"}
	extra := append([]string{"{", "}", ";", "(", ")", "=", ".", "import"}, kinds...)
	damaged := func(file string) string {
		at := strings.Index(file, "service ")
		words := regexp.MustCompile(`"[^"]*"|\w+|[^\w\s]`).FindAllString(strings.ReplaceAll(file[at:], "// Place places one.", ""), -1)
		for range random.IntN(3) {
			switch at := random.IntN(len(words)); random.IntN(6) {
			case 0:
				words[at] = extra[random.IntN(len(extra))]
			case 1:
				words = slices.Delete(words, at, at+1)
			case 2:
				words = slices.Insert(words, at, extra[random.IntN(len(extra))])
			default:
				// One kind of declaration in the place of another.
				if next := slices.IndexFunc(words[at:], func(word string) bool { return slices.Contains(kinds, word) }); next >= 0 {
					words[at+next] = kinds[random.IntN(len(kinds))]
				}
			}
		}
		return file[:at] + strings.Join(words, " ")
	}
	for range 300 {
		deskCase{desk: damaged(deskProto), more: map[string]string{deskFile: damaged(deskProto), billingFile: damaged(billingProto)}}.plan(t)
	}
}
