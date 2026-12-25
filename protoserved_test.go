// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// calls declares methods of a type written by hand for some rpcs of the desk's
// OrderService, each "<rpc> <message>", in the form that connect has them.
func calls(receiver string, rpcs ...string) string {
	var code strings.Builder
	for _, rpc := range rpcs {
		name, message, _ := strings.Cut(rpc, " ")
		fmt.Fprintf(&code, "func (%s) %s(ctx context.Context, r *connect.Request[deskv1.%sRequest]) (*connect.Response[deskv1.%sResponse], error) { return nil, nil }\n\n", receiver, name, message, message)
	}
	return code.String()
}

// A type written by hand that serves a service, or stands in for it, lacks the
// method of an rpc that came, and a binary that holds it is not built. One of its
// tests runs, where no other does.
func TestATypeThatServesByHandRunsATestOfItsBinaryForANewRPC(t *testing.T) {
	t.Parallel()
	const connect, handler = deskGen + "/deskv1connect", "package b\n\nimport deskv1 \"example.com/repo/gen/desk/v1\"\n\n"
	const place, cancel, track = "Place Place", "Cancel Cancel", "Track Cancel"
	const answers = "type fake struct{ deskv1connect.UnimplementedOrderServiceHandler }\n\n"
	binary := []string{"e2e/b TestServes"}
	served := deskProto[:strings.Index(deskProto, "// OrderService")] + deskProto[strings.Index(deskProto, "message PlaceRequest"):]
	const none, one = "service StockService {}\n", "service StockService {\n  rpc Count(CancelRequest) returns (CancelResponse);\n}\n"
	streams := func(more string) string {
		return deskEdit("rpc Place(PlaceRequest) returns (PlaceResponse);", "rpc Place(stream PlaceRequest) returns (PlaceResponse);"+more)
	}
	for _, c := range []struct {
		name, desk string
		// was is the proto file at the map's commit, deskProto where it is "".
		was string
		// test is the test file of the package e2e/b, ext one of its external test
		// package, and code a file of libs/fake, which the binaries of e2e/b, e2e/c
		// and e2e/d link.
		test, ext, code string
		// alone is all of the test file, where it is set.
		alone string
		// executed is what the test of e2e/b did, and unknown is set where the map
		// has no package of connect's.
		executed string
		unknown  bool
		want     []string
	}{
		{name: "it has each method that there was", desk: tracked, test: calls("fake", place, cancel), want: binary},
		{name: "its pointer has", desk: tracked, test: calls("f *fake", place, cancel), want: binary},
		{name: "an rpc takes another message", desk: deskEdit("rpc Place(PlaceRequest)", "rpc Place(CancelRequest)"), test: calls("fake", place, cancel), want: binary},
		{name: "an rpc streams what it takes", desk: deskEdit("rpc Place(PlaceRequest)", "rpc Place(stream PlaceRequest)"), test: calls("fake", place, cancel), want: binary},
		{name: "its own method hides the one of what answers every rpc, which takes another message", desk: deskEdit("rpc Place(PlaceRequest)", "rpc Place(CancelRequest)"), test: answers + calls("fake", place), want: binary},
		{name: "it hides that of an rpc that streams what it takes", desk: deskEdit("rpc Place(PlaceRequest)", "rpc Place(stream PlaceRequest)"), test: answers + calls("fake", place), want: binary},
		{name: "one takes the message of that name of another package", desk: deskEdit("rpc Place(PlaceRequest)", "rpc Place(desk.v2.PlaceRequest)"), test: calls("fake", place, cancel), want: binary},
		{name: "one returns another", desk: deskEdit("returns (PlaceResponse)", "returns (CancelResponse)"), test: calls("fake", place, cancel), want: binary},
		{name: "one has another name", desk: deskEdit("rpc Place(", "rpc Order("), test: calls("fake", place, cancel), want: binary},
		{name: "the file cannot be read", desk: deskProto + "?\n", test: calls("fake", place, cancel), want: binary},
		{name: "nor could it", was: deskProto + "?\n", desk: tracked, want: []string{"e2e/b TestServes", "e2e/c TestHolds"}},
		{name: "it has one, and embeds what may have the other", desk: tracked, test: "type fake struct{ base }\n\n" + calls("fake", place), want: binary},
		{name: "one of its name in the external test package has the new method", desk: tracked, test: calls("fake", place, cancel), ext: calls("fake", track), want: binary},
		{name: "it is an interface", desk: tracked, test: "type desk interface {\n\tPlace(context.Context, *deskv1.PlaceRequest) (*deskv1.PlaceResponse, error)\n\tCancel(context.Context, *deskv1.CancelRequest) (*deskv1.CancelResponse, error)\n}\n", want: binary},
		{name: "it takes a stream as gRPC has it", was: streams(""), desk: streams("\n  rpc Track(CancelRequest) returns (CancelResponse);"), test: "func (fake) Place(stream deskv1.OrderService_PlaceServer) error { return nil }\n\n" + calls("fake", cancel), want: binary},
		{
			name: "its rpcs take and return messages of other files alone",
			was:  served + "service StockService {\n  rpc Count(google.protobuf.Empty) returns (stock.v1.Box);\n}\n", desk: served + "service StockService {\n  rpc Count(google.protobuf.Empty) returns (stock.v1.Box);\n  rpc Order(google.protobuf.Empty) returns (stock.v1.Box);\n}\n",
			alone: "package b\n\nimport stockv1 \"example.com/repo/gen/stock/v1\"\n\nfunc (fake) Count(ctx context.Context, r *emptypb.Empty) (*stockv1.Box, error) { return nil, nil }\n", want: binary,
		},
		{name: "it stands in code that three binaries link, one of them without the interface", desk: tracked, code: calls("fake", place, cancel), want: []string{"e2e/b TestServes", "e2e/c TestHolds"}},
		{name: "a service without an rpc has one now, and any type had what it asked for", was: deskProto + none, desk: deskProto + one, want: []string{"e2e/b TestServes", "e2e/c TestHolds"}},

		{name: "no type has the methods", desk: tracked},
		{name: "it has one alone, with nothing that has the other", desk: tracked, test: "type fake struct{}\n\n" + calls("fake", place)},
		{name: "it is an interface with one alone", desk: tracked, test: "type desk interface {\n\tPlace(context.Context, *deskv1.PlaceRequest) (*deskv1.PlaceResponse, error)\n}\n"},
		{name: "its methods take something else", desk: tracked, test: "func (store) Place(ctx context.Context, sku string) error { return nil }\n\nfunc (store) Cancel(ctx context.Context, id string) error { return nil }\n"},
		{name: "the change wrote the method", desk: tracked, test: calls("fake", place, cancel, track)},
		{name: "it embeds the type that answers every rpc", desk: tracked, test: answers + calls("fake", place, cancel)},
		{name: "it embeds that, and hides an rpc that is as it was", desk: deskEdit("rpc Place(PlaceRequest)", "rpc Place(CancelRequest)"), test: answers + calls("fake", cancel)},
		{name: "it embeds that, and another rpc streams what it takes", desk: deskEdit("rpc Place(PlaceRequest)", "rpc Place(stream PlaceRequest)"), test: answers + calls("fake", cancel)},
		{name: "it embeds the interface", desk: tracked, test: "type fake struct{ deskv1connect.OrderServiceClient }\n\n" + calls("fake", place, cancel)},
		{name: "an rpc has another option, and a type has one method and embeds what has the other", desk: deskEdit("option deprecated = true;", "option deprecated = false;"), test: "type fake struct{ base }\n\n" + calls("fake", place)},
		{name: "an rpc went, whose method does no harm", desk: deskEdit("  // Place places one.\n  rpc Place(PlaceRequest) returns (PlaceResponse);\n", ""), test: calls("fake", place, cancel)},
		{name: "the service went", desk: served, test: calls("fake", place, cancel)},
		{name: "another service came", desk: deskProto + one, test: calls("fake", place, cancel)},
		{name: "an rpc has another option", desk: deskEdit("option deprecated = true;", "option deprecated = false;"), test: calls("fake", place, cancel)},
		{name: "a message came", desk: deskEdit("message Rest {}", "message Rest {}\n\nmessage Parcel {}"), test: calls("fake", place, cancel)},
		{name: "a comment changed", desk: deskEdit("// Place places one.", "// Place."), test: calls("fake", place, cancel)},
		{name: "a file without a service changed as a whole", was: served, desk: edited(served, "option go_package", "option deprecated = true;\noption go_package"), test: calls("fake", place, cancel)},

		// The interface stands in the package of connect's generator, or, with
		// gRPC's, in that of the messages, which the binary of e2e/d links.
		{name: "gRPC's code stands beside the messages", desk: tracked, code: calls("fake", place, cancel), executed: deskGen + "/desk_grpc.pb.go#RegisterOrderServiceServer", want: []string{"e2e/b TestServes", "e2e/c TestHolds", "e2e/d TestFar"}},
		{name: "no package of connect's is known", desk: tracked, code: calls("fake", place, cancel), unknown: true, want: []string{"e2e/b TestServes", "e2e/c TestHolds", "e2e/d TestFar"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			more := map[string]string{"e2e/b/b_test.go": handler + c.test, "e2e/b/ext_test.go": strings.Replace(handler, "package b", "package b_test", 1) + c.ext, "libs/fake/fake.go": strings.Replace(handler, "package b", "package fake", 1) + c.code}
			if c.was != "" {
				more[deskFile] = c.was
			}
			if c.alone != "" {
				more["e2e/b/b_test.go"] = c.alone
			}
			got, reasons, _ := deskCase{desk: c.desk, more: more, change: func(in *testimpact.Input) {
				in.Tests = map[string][]string{"e2e/a": {"TestApart"}, "e2e/b": {"TestServes", "TestSlow"}, "e2e/c": {"TestHolds"}, "e2e/d": {"TestFar"}}
				serves := passedTest("e2e/b", "TestServes", 5, nil)
				if c.executed != "" {
					serves = passedTest("e2e/b", "TestServes", 5, []string{c.executed})
				}
				served, messages := testimpact.Package{Imports: []string{"libs/fake", deskGen, connect}}, testimpact.Package{Imports: []string{"libs/fake", deskGen}}
				packages := map[string]testimpact.Package{
					"e2e/a": {Imports: []string{"libs/see"}}, "libs/see": {}, "e2e/b": served, "e2e/c": served, "e2e/d": messages, "libs/fake": {Imports: []string{deskGen}}, deskGen: {}, connect: {Imports: []string{deskGen}},
				}
				if c.unknown {
					delete(packages, connect)
					packages["e2e/b"], packages["e2e/c"] = messages, messages
				}
				// That of e2e/c links the package of e2e/b, and none of its test files.
				holds := packages["e2e/c"]
				holds.Imports = append([]string{"e2e/b"}, holds.Imports...)
				packages["e2e/c"] = holds
				in.Map = testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
					passedTest("e2e/a", "TestApart", 1, []string{seeFile + "#See"}), serves, passedTest("e2e/b", "TestSlow", 50, nil),
					passedTest("e2e/c", "TestHolds", 5, nil), passedTest("e2e/d", "TestFar", 5, nil),
				}, packages)
			}}.plan(t)
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q (reasons %q)", got, c.want, reasons)
			}
		})
	}
}
