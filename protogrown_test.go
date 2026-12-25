// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The cases of this file are an rpc that comes to a service, and code that sees it
// by the Go types that have a method more with it. TestApart executed that code and
// none of what was generated from the file (protochange_test.go).

// listsNoMethods says of the fixture that no library which its binary links lists
// the methods of a type.
func listsNoMethods(in *testimpact.Input) {
	in.Map.Methods = &testimpact.Methods{}
	linked := []string{"fmt", "reflect", "text/template"}
	for _, dir := range []string{deskGen, deskGen + "/deskv1connect", "gen/billing/v1", "libs/names", "libs/see"} {
		linked = append(linked, "example.com/repo/"+dir)
	}
	in.Map.SetLinked(map[string][]string{"e2e/a": linked})
}

// A type written by hand is no value of the service's interface any more.
func TestATestThatAsksForTheInterfaceOfAServiceSeesANewRPC(t *testing.T) {
	t.Parallel()
	const handler = "asks for OrderServiceHandler"
	shelf := deskEdit("string name = 1;", "string name = 1;\n  string row = 2;")
	for _, c := range []struct{ name, desk, see, how string }{
		{"it asserts to it", tracked, seeing("_, ok := to.(deskv1connect.OrderServiceHandler); count(ok)"), handler},
		{"it switches on it", tracked, seeing("switch to.(type) { case fmt.Stringer, deskv1connect.OrderServiceHandler: count(name) }"), handler},
		{"it asks whether a type has its methods", tracked, seeing("count(typ.Implements(reflect.TypeFor[deskv1connect.OrderServiceHandler]()))"), handler},
		{"it asks so by a nil", tracked, seeing("count(typ.Implements(reflect.TypeOf((*deskv1connect.OrderServiceHandler)(nil)).Elem()))"), handler},
		{"it hands it on beside another", tracked, seeing("count(as[string, deskv1connect.OrderServiceHandler](to))"), handler},
		{"it asks for the client's", tracked, seeing("_, ok := to.(deskv1connect.OrderServiceClient); count(ok)"), "asks for OrderServiceClient"},
		{"it asks for the one that gRPC has", tracked, seeing("_, ok := to.(deskv1.OrderServiceServer); count(ok)"), "asks for OrderServiceServer"},
		{"it asks for twirp's", tracked, seeing("_, ok := to.(deskv1.OrderService); count(ok)"), "asks for OrderService"},
		{"it asks for drpc's", tracked, seeing("_, ok := to.(deskv1.DRPCOrderServiceServer); count(ok)"), "asks for DRPCOrderServiceServer"},
		{"an rpc takes another message", deskEdit("rpc Place(PlaceRequest)", "rpc Place(CancelRequest)"), seeing("_, ok := to.(deskv1connect.OrderServiceHandler); count(ok)"), handler},

		{"it asks for that of another service", tracked, seeing("_, ok := to.(deskv1connect.ReturnServiceHandler); count(ok)"), ""},
		{"a message changed", shelf, seeing("_, ok := to.(deskv1connect.OrderServiceHandler); count(ok)"), ""},
		{"an rpc has another option", deskEdit("option deprecated = true;", "option deprecated = false;"), seeing("_, ok := to.(deskv1connect.OrderServiceHandler); count(ok)"), ""},
		{"it is handed one", tracked, seeing("var h deskv1connect.OrderServiceHandler = wanted(); count(h)"), ""},
		{"it takes the type of whatever it has", tracked, seeing("switch v := to.(type) { case string: count(v) }"), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			why := deskCase{desk: c.desk, more: map[string]string{seeFile: c.see}, change: listsNoMethods}.apart(t)
			if (why != "") != (c.how != "") || !strings.Contains(why, c.how) {
				t.Errorf("picked for %q, want %q", why, c.how)
			}
		})
	}
}

// A type that embeds the generated one which answers every rpc has a method more:
// it is found as one that is written by hand is.
func TestATestThatListsTheMethodsOfAServerSeesANewRPC(t *testing.T) {
	t.Parallel()
	const server, listed = "type server struct{ deskv1connect.UnimplementedOrderServiceHandler }", "another method for each rpc that did"
	for _, c := range []struct{ name, desk, see, how string }{
		{"it counts them", tracked, seeing("count(reflect.TypeOf(server{}).NumMethod())", server), listed},
		{"it takes one by its place", tracked, seeing("count(reflect.TypeOf(server{}).Method(0).Name)", server), listed},
		{"a type between them embeds it", tracked, seeing("count(reflect.TypeOf(server{}).NumMethod())", "type base struct{ *deskv1connect.UnimplementedOrderServiceHandler }", "type server struct{ base }"), listed},
		{"it renders a template that names the method", tracked, seeing(`count(template.Must(template.New("").Parse("{{.Track}}")), server{})`, server), listed},
		{"it renders one that names another", tracked, seeing(`count(template.Must(template.New("").Parse("{{.Place}}")), server{})`, server), ""},
		{"it lists those of the interface", tracked, seeing("count(reflect.TypeFor[deskv1connect.OrderServiceHandler]().NumMethod())"), "OrderServiceHandler"},
		{"it embeds gRPC's", tracked, seeing("count(reflect.TypeOf(server{}).NumMethod())", "type server struct{ deskv1.UnimplementedOrderServiceServer }"), listed},

		{"it serves one, and lists nothing", tracked, seeing("serve(server{})", server), ""},
		{"it lists those of a type that embeds nothing", tracked, seeing("count(reflect.TypeOf(server{}).NumMethod())", "type server struct{}"), ""},
		{"it lists those of one that embeds another service's", tracked, seeing("count(reflect.TypeOf(server{}).NumMethod())", "type server struct{ deskv1connect.UnimplementedReturnServiceHandler }"), ""},
		{"a message changed", deskEdit("string name = 1;", "string name = 1;\n  string row = 2;"), seeing("count(reflect.TypeOf(server{}).NumMethod())", server), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			why := deskCase{desk: c.desk, more: map[string]string{seeFile: c.see}, change: listsNoMethods}.apart(t)
			if (why != "") != (c.how != "") || !strings.Contains(why, c.how) {
				t.Errorf("picked for %q, want %q", why, c.how)
			}
		})
	}
}
