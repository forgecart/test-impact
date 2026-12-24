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

// The cases of this file are an rpc that comes to a service of a proto file
// whose generated code the tree does not hold, on the fixture of
// protoinit_test.go: the Go types that gain a method with it, those of the
// workspace that embed one among them, and a type written by hand that no
// longer serves the service.

// rpcCame are the tests a new rpc and a new lookup of it pick in any case.
var rpcCame = []string{"e2e/a TestFast", "e2e/a TestMocks", "e2e/a TestUses", "e2e/b TestQuick", "e2e/c TestApart"}

// adminFile is a proto file beside the fixture's in the same package of Go
// code, each name of which holds that of the service.
const (
	adminFile  = protoRoot + "/orders/v1/admin.proto"
	adminProto = "syntax = \"proto3\";\npackage orders.v1;\noption go_package = \"example.com/repo/gen/orders/v1;ordersv1\";\nservice OrderServiceAdmin {}\nmessage OrderServicePlaceRequest { message Line {} }\nenum OrderServiceState { ORDER_SERVICE_STATE_UNSPECIFIED = 0; }\n"
)

func TestATypeThatGainsAMethodForANewRPCIsFollowed(t *testing.T) {
	t.Parallel()
	const imports = "package list\n\nimport (\n\tordersv1 \"example.com/repo/gen/orders/v1\"\n\t\"example.com/repo/gen/orders/v1/ordersv1connect\"\n)\n\n"
	const embeds = "type server struct {\n\tordersv1connect.UnimplementedOrderServiceHandler\n}\n\n"
	const place = "func See() any { return reflect.TypeOf(server{}).Method(0) }\n"
	see := func(body string) string { return imports + "func See(x any) {\n\t" + body + "\n}\n" }
	for _, c := range []struct {
		name string
		// list is libs/list/list.go, and beside near.go, the package's other
		// file.
		list, beside string
		// how is how the test that executed See sees what came; "" where it
		// cannot.
		how string
	}{
		{name: "it asks a type that embeds the one that serves nothing for a method by its place", list: imports + embeds + place, how: "uses server, changed in " + ordersFile},
		{name: "another file declares the type", list: "package list\n\n" + place, beside: imports + embeds + "func Near() {}\n", how: "uses server"},
		{name: "the type embeds one that does", list: imports + "type base struct{ *ordersv1connect.UnimplementedOrderServiceHandler }\n\ntype server struct{ base }\n\n" + place, how: "uses server"},
		{name: "the type embeds gRPC's", list: imports + "type server struct{ ordersv1.UnimplementedOrderServiceServer }\n\n" + place, how: "uses server"},
		{name: "it hands such a value to a library", list: imports + embeds + "func See() { rpc.Register(&server{}) }\n", how: "uses server"},
		{name: "it asks for twirp's interface", list: see("_, _ = x.(ordersv1.OrderService)"), how: "uses OrderService, changed in " + ordersFile},
		{name: "it asks for drpc's interface", list: see("_, _ = x.(ordersv1.DRPCOrderServiceServer)"), how: "uses DRPCOrderServiceServer"},
		{name: "it asks for one beside those that do not grow", list: see("_, _ = x.(ordersv1.OrderService)\n\tuse(ordersv1connect.OrderServiceName, ordersv1connect.OrderServiceHandler(nil))"), how: "uses OrderService, OrderServiceHandler, changed in " + ordersFile},
		{name: "its import has no name", list: "package list\n\nimport \"example.com/repo/gen/orders/v1\"\n\nfunc See(x any) { _, _ = x.(ordersv1.OrderService) }\n", how: "uses OrderService"},
		{name: "it imports every name", list: "package list\n\nimport . \"example.com/repo/gen/orders/v1\"\n\nfunc See(x any) { _, _ = x.(OrderService) }\n", how: "uses OrderService"},

		{name: "it embeds the type of another package's service", list: "package list\n\nimport \"example.com/other/ordersv1connect\"\n\n" + embeds + place},
		{name: "it names the service and one of its rpcs by their constants", list: see("use(ordersv1connect.OrderServiceName, ordersv1connect.OrderServicePlaceProcedure, ordersv1.OrderServicePathPrefix)")},
		{name: "it makes a client, or what serves the service", list: see("use(ordersv1connect.NewOrderServiceClient, ordersv1.RegisterOrderServiceServer, ordersv1.DRPCRegisterOrderService)")},
		{name: "it names the stream of one rpc", list: see("_, _ = x.(ordersv1.OrderService_PlaceServer)")},
		{name: "it names a message whose name holds the service's", list: see("use(ordersv1.OrderServicePlaceRequest{}, ordersv1.OrderServicePlaceRequest_Line{})")},
		{name: "it names an enum whose name does", list: see("use(ordersv1.OrderServiceState(0), ordersv1.OrderServiceState_ORDER_SERVICE_STATE_UNSPECIFIED)")},
		{name: "it names another service whose name does", list: see("_, _ = x.(ordersv1connect.OrderServiceAdminHandler)")},
		{name: "it names a type of its own that has the service's name", list: imports + "type OrderService struct{}\n\nfunc See() any { return OrderService{} }\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			more := map[string]string{listFile: c.list, adminFile: adminProto}
			if c.beside != "" {
				more["libs/list/near.go"] = c.beside
			}
			got, reasons, notes := protoCase{more: more, changed: withLookup(withRPC)}.plan(t)
			want := slices.Clone(rpcCame)
			if c.how != "" {
				want = append(want, "e2e/a TestLists")
			}
			if slices.Sort(want); !slices.Equal(got, want) {
				t.Errorf("picked %q, want %q (reasons %q, notes %q)", got, want, reasons, notes)
			}
			if reason := reasons["e2e/a TestLists"]; !strings.Contains(reason, c.how) {
				t.Errorf("reason %q, want one that says %q", reason, c.how)
			}
		})
	}
}

// Many a test file has a fake that embeds the type that serves nothing. It
// reaches the tests that can run it, and no other test of its package.
func TestAFakeOfATestFileThatGrewReachesTheTestsThatRunIt(t *testing.T) {
	t.Parallel()
	const (
		fake  = "package a\n\nimport \"example.com/repo/gen/orders/v1/ordersv1connect\"\n\ntype fake struct {\n\tordersv1connect.UnimplementedOrderServiceHandler\n}\n\n"
		tests = "func TestOther(t *testing.T) { %s }\n\nfunc TestReads(t *testing.T) {}\n"
	)
	every := []string{"e2e/a TestBills", "e2e/a TestLists", "e2e/a TestNear", "e2e/a TestOther", "e2e/a TestReads"}
	own := []string{"e2e/a TestOther"}
	for _, c := range []struct {
		name, more, body string
		levels           testimpact.Levels
		want             []string
		how              string
	}{
		{name: "the test makes one", body: "serve(fake{})", want: own, how: "it references fake of e2e/a/a_test.go, which uses UnimplementedOrderServiceHandler, changed in " + ordersFile},
		{name: "a helper makes it", more: "func newFake() *fake { return &fake{} }\n\n", body: "serve(newFake())", want: own, how: "it references fake"},
		{name: "the compiler is asked whether it serves", more: "var _ ordersv1connect.OrderServiceHandler = (*fake)(nil)\n\n", body: "serve(fake{})", want: own, how: "it references fake"},
		{name: "the test names the type itself", body: "serve(ordersv1connect.UnimplementedOrderServiceHandler{})", want: own, how: "TestOther of e2e/a/a_test.go, which uses UnimplementedOrderServiceHandler"},
		{name: "no test names it"},
		{name: "one is made as the process starts", more: "var served = serve(fake{})\n\n", want: every, how: "what runs as the process of its package starts can see it"},
		{name: "one is made as the process starts, for no name", more: "var _ = serve(fake{})\n\n", want: every, how: "what runs as the process of its package starts can see it"},
		{name: "at the level that follows no declaration", body: "serve(fake{})", levels: testimpact.Levels{DeclUses: "direct"}},
		{
			name: "at that level, a helper names the interface", more: "func client() ordersv1connect.OrderServiceClient { return nil }\n\n", body: "client()",
			levels: testimpact.Levels{DeclUses: "direct"}, want: own, how: "it references client of e2e/a/a_test.go, which uses OrderServiceClient",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			file := fake + c.more + strings.Replace(tests, "%s", c.body, 1)
			got, reasons, _ := protoCase{more: map[string]string{"e2e/a/a_test.go": file}, changed: withLookup(withRPC), levels: c.levels}.plan(t)
			if want := slices.Sorted(slices.Values(append(slices.Clone(rpcCame), c.want...))); !slices.Equal(got, want) {
				t.Errorf("picked %q, want %q (reasons %q)", got, want, reasons)
			}
			if reason := reasons["e2e/a TestOther"]; !strings.Contains(reason, c.how) {
				t.Errorf("reason %q, want one that says %q", reason, c.how)
			}
		})
	}
}

// Code that names a type that grew and landed since the map's commit leaves
// open which tests see it, and a change of a server does not: the test that
// ran it has an old record, and the type is followed as it is now.
func TestWhatLandedSinceIsAskedForTheTypesThatGrew(t *testing.T) {
	t.Parallel()
	const imports = "package list\n\nimport (\n\t\"example.com/repo/gen/orders/v1\"\n\t\"example.com/repo/gen/orders/v1/ordersv1connect\"\n)\n\n"
	const server = imports + "type server struct {\n\tordersv1connect.UnimplementedOrderServiceHandler\n}\n\n"
	const quiet = "func See() {}\n"
	for _, c := range []struct {
		name, was, is string
		// opens names the type whose naming leaves it open.
		opens string
		want  []string
	}{
		{name: "a type that embeds one", was: imports + quiet, is: server + quiet, opens: "UnimplementedOrderServiceHandler"},
		{name: "one of an import without a name", was: imports + quiet, is: imports + "func See(x any) { _, _ = x.(ordersv1.OrderService) }\n", opens: "OrderService"},
		{name: "one of a dot import", was: "package list\n\n" + quiet, is: "package list\n\nimport . \"example.com/repo/gen/orders/v1\"\n\nfunc See(x any) { _, _ = x.(OrderService) }\n", opens: "OrderService"},
		{name: "a server changed", was: server + quiet, is: server + "func See() { server{}.start() }\n", want: []string{"e2e/a TestLists"}},
		{name: "a constant of the service", was: imports + quiet, is: imports + "func See() { use(ordersv1connect.OrderServiceName) }\n"},
		{name: "a type of its own of that name", was: imports + quiet, is: imports + "type OrderService struct{}\n\nfunc See() { use(OrderService{}) }\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, reasons, notes := protoCase{changed: withLookup(withRPC), landed: map[string]fileEdit{listFile: {c.was, c.is}}}.plan(t)
			why := "a declaration of " + listFile + " landed since the map's commit and names " + c.opens + ", whose generated type grew"
			want := append(slices.Clone(rpcCame), c.want...)
			if c.opens != "" {
				want = append(slices.Clone(everyLinker), "e2e/c TestApart")
			}
			if slices.Sort(want); !slices.Equal(got, want) {
				t.Errorf("picked %q, want %q (reasons %q)", got, want, reasons)
			}
			if noted := slices.ContainsFunc(notes, func(note string) bool { return strings.HasSuffix(note, why) }); noted != (c.opens != "") {
				t.Errorf("notes %q; want one that says %q: %v", notes, why, !noted)
			}
		})
	}
}

// A type written by hand to serve a service lacks the method of an rpc that
// came, and the binary that links it may no longer build: one test of each
// binary that links the generated code runs, with or without a lookup.
func TestAnRPCThatComesRunsATestOfEachBinaryThatLinksItsCode(t *testing.T) {
	t.Parallel()
	cheapest := []string{"e2e/a TestFast", "e2e/b TestQuick", "e2e/c TestApart"}
	uses := []string{"e2e/a TestUses"}
	served := slices.Sorted(slices.Values(append(slices.Clone(cheapest), uses...)))
	const how = ", and code that serves it by hand may no longer build: the cheapest test of its binary, which links the generated code"
	for _, c := range []struct {
		name    string
		changed map[string]fileEdit
		landed  map[string]fileEdit
		want    []string
		why     string
	}{
		{name: "an rpc came", changed: map[string]fileEdit{ordersFile: {ordersProto, withRPC}}, want: served, why: "an rpc of OrderService came or changed in " + ordersFile},
		{
			name:    "an rpc takes something else, where the file changed in more than what it gained",
			changed: map[string]fileEdit{ordersFile: {ordersProto, edited(withValue, "Place(PlaceRequest)", "Place(PlaceResponse)")}},
			want:    served, why: "an rpc of OrderService came or changed in " + ordersFile,
		},
		{name: "the file cannot be read", changed: map[string]fileEdit{ordersFile: {ordersProto, ordersProto + "message {\n"}}, want: served, why: ordersFile + " changed and cannot be read"},
		{name: "an rpc went", changed: map[string]fileEdit{ordersFile: {withRPC, ordersProto}}, want: uses},
		{name: "an rpc gained an option", changed: map[string]fileEdit{ordersFile: {ordersProto, edited(ordersProto, "returns (PlaceResponse);", "returns (PlaceResponse) { option deprecated = true; }")}}, want: uses},
		{name: "a service came", changed: map[string]fileEdit{ordersFile: {ordersProto, withKinds + "service Late { rpc Track(PlaceRequest) returns (PlaceResponse); }\n"}}, want: uses},
		{name: "a message gained a field", changed: map[string]fileEdit{ordersFile: {ordersProto, withField}}, want: uses},
		{name: "the file is new", changed: map[string]fileEdit{ordersFile: {"", withRPC}}, want: uses},
		{name: "the file went", changed: map[string]fileEdit{ordersFile: {withRPC, ""}}, want: uses},
		{name: "an rpc landed before the change", changed: map[string]fileEdit{"libs/v/new.go": {"", "package v\n"}}, landed: map[string]fileEdit{ordersFile: {ordersProto, withRPC}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, reasons, _ := protoCase{changed: maps.Clone(c.changed), landed: c.landed}.plan(t)
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q (reasons %q)", got, c.want, reasons)
			}
			for _, test := range cheapest {
				if c.why != "" && reasons[test] != c.why+how {
					t.Errorf("%s: reason %q, want %q", test, reasons[test], c.why+how)
				}
			}
		})
	}
}
