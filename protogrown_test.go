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
	in.Map.Methods = &testimpact.Methods{Version: testimpact.MethodsVersion}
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
		{"it asks so by a new one", tracked, seeing("count(typ.Implements(reflect.TypeOf(new(deskv1connect.OrderServiceHandler)).Elem()))"), handler},
		{"it asserts to an interface that it writes in place", tracked, seeing("_, ok := to.(interface { fmt.Stringer; deskv1connect.OrderServiceHandler }); count(ok)"), handler},
		{"it asserts to a type that is another name for it", tracked, seeing("_, ok := to.(desk); count(ok)", "type desk = deskv1connect.OrderServiceHandler"), "asks for desk"},
		{"it asserts to one that is declared as it", tracked, seeing("_, ok := to.(desk); count(ok)", "type desk deskv1connect.OrderServiceHandler"), "asks for desk"},
		{"it asserts to an interface that embeds one which does", tracked, seeing("_, ok := to.(closer); count(ok)", "type closer interface {\n\tdesk\n\tClose() error\n}", "type desk interface{ deskv1connect.OrderServiceHandler }"), "asks for closer"},
		{"the package of the interface asks", tracked, seeing("_, ok := to.(OrderServiceHandler); count(ok)"), handler},
		{"it asks for the client's", tracked, seeing("_, ok := to.(deskv1connect.OrderServiceClient); count(ok)"), "asks for OrderServiceClient"},
		{"it asks for the one that gRPC has", tracked, seeing("_, ok := to.(deskv1.OrderServiceServer); count(ok)"), "asks for OrderServiceServer"},
		{"it asks for twirp's", tracked, seeing("_, ok := to.(deskv1.OrderService); count(ok)"), "asks for OrderService"},
		{"it asks for drpc's", tracked, seeing("_, ok := to.(deskv1.DRPCOrderServiceServer); count(ok)"), "asks for DRPCOrderServiceServer"},
		{"an rpc takes another message", deskEdit("rpc Place(PlaceRequest)", "rpc Place(CancelRequest)"), seeing("_, ok := to.(deskv1connect.OrderServiceHandler); count(ok)"), handler},
		{"an rpc went", deskEdit("  // Place places one.\n  rpc Place(PlaceRequest) returns (PlaceResponse);\n", ""), seeing("_, ok := to.(deskv1connect.OrderServiceHandler); count(ok)"), handler},
		{"an rpc streams what it takes", deskEdit("rpc Place(PlaceRequest)", "rpc Place(stream PlaceRequest)"), seeing("_, ok := to.(deskv1connect.OrderServiceHandler); count(ok)"), handler},
		{"the file cannot be read", deskProto + "?\n", seeing("_, ok := to.(deskv1connect.ReturnServiceHandler); count(ok)"), "asks for ReturnServiceHandler"},

		{"it keeps what it asks with", tracked, seeing("count(typ.Implements(kept))", "var kept = reflect.TypeFor[deskv1connect.OrderServiceHandler]()"), handler},
		{"it asks for that of another service", tracked, seeing("_, ok := to.(deskv1connect.ReturnServiceHandler); count(ok)"), ""},
		{"a message changed", shelf, seeing("_, ok := to.(deskv1connect.OrderServiceHandler); count(ok)"), ""},
		{"an rpc has another option", deskEdit("option deprecated = true;", "option deprecated = false;"), seeing("_, ok := to.(deskv1connect.OrderServiceHandler); count(ok)"), ""},
		{"it is handed one", tracked, seeing("var h deskv1connect.OrderServiceHandler = wanted(); count(h)"), ""},
		{"it asserts to a type that has it in a field", tracked, seeing("_, ok := to.(desk); count(ok)", "type desk struct{ of deskv1connect.OrderServiceHandler }"), ""},
		{"it asserts to an interface that hands one out", tracked, seeing("_, ok := to.(desk); count(ok)", "type desk interface{ Desk() deskv1connect.OrderServiceHandler }"), ""},
		{"it looks up what it has for the name of another rpc", tracked, seeing(`count(rules[deskv1connect.OrderServicePlaceProcedure], rules[deskv1.OrderService_Place_FullMethodName], rules["/desk.v1.OrderService/Place"])`), ""},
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

// So is one that asks by a name which another package of the workspace has for the
// interface, in a file that says nothing of the service.
func TestATestThatAsksByAnotherPackagesNameForTheInterfaceSeesANewRPC(t *testing.T) {
	t.Parallel()
	const namesFile, clause = "libs/names/names.go", "package names\n\nimport \"example.com/repo/gen/desk/v1/deskv1connect\"\n\n"
	for declared, how := range map[string]string{"type Desk = deskv1connect.OrderServiceHandler\n": "asks for Desk", "type Desk = deskv1connect.ReturnServiceHandler\n": ""} {
		why := deskCase{desk: tracked, more: map[string]string{seeFile: seeing("_, ok := to.(names.Desk); count(ok)"), namesFile: clause + declared}, change: listsNoMethods}.apart(t)
		if (why != "") != (how != "") || !strings.Contains(why, how) {
			t.Errorf("%s: picked for %q, want %q", declared, why, how)
		}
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
		{"it embeds what another generator wrote", tracked, seeing("count(reflect.TypeOf(server{}).NumMethod())", "type server struct{ deskv1.DRPCOrderServiceUnimplementedServer }"), listed},
		{"it embeds gRPC's", tracked, seeing("count(reflect.TypeOf(server{}).NumMethod())", "type server struct{ deskv1.UnimplementedOrderServiceServer }"), listed},

		{"it serves one, and lists nothing", tracked, seeing("serve(server{})", server), ""},
		{"it lists those of a type that embeds nothing", tracked, seeing("count(reflect.TypeOf(server{}).NumMethod())", "type server struct{}"), ""},
		{"it lists those of one that embeds another service's", tracked, seeing("count(reflect.TypeOf(server{}).NumMethod())", "type server struct{ deskv1connect.UnimplementedReturnServiceHandler }"), ""},
		{"a message changed", deskEdit("string name = 1;", "string name = 1;\n  string row = 2;"), seeing("count(reflect.TypeOf(server{}).NumMethod())", server), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			why := deskCase{desk: c.desk, more: map[string]string{seeFile: c.see}, change: func(in *testimpact.Input) {
				listsNoMethods(in)
				in.Map.Funcs = append(in.Map.Funcs, deskGen+"/desk_drpc.pb.go#DRPCOrderServiceUnimplementedServer.Place")
			}}.apart(t)
			if (why != "") != (c.how != "") || !strings.Contains(why, c.how) {
				t.Errorf("picked for %q, want %q", why, c.how)
			}
		})
	}
}

// So is one that has the method for something that asks for it by its name. An
// interface can have it that way only where the messages of the rpc were there.
func TestATestThatMayAskForTheMethodOfANewRPCSeesIt(t *testing.T) {
	t.Parallel()
	const server = "type server struct{ deskv1connect.UnimplementedOrderServiceHandler }"
	const tracks = "type tracks interface {\n\tTrack(context.Context, *connect.Request[deskv1.CancelRequest]) (*connect.Response[deskv1.CancelResponse], error)\n}"
	parcel := deskEdit("  // Place places one.\n", "  rpc Track(TrackRequest) returns (CancelResponse);\n", "message Rest {}", "message Rest {}\n\nmessage TrackRequest {}")
	serves, asks := seeing("serve(server{})", server), seeing("_, ok := any(server{}).(tracks); count(ok)", server, tracks)
	reader := testimpact.MethodsVersion
	for _, c := range []struct {
		name, desk, see string
		// was is the proto file at the map's commit, deskProto where it is "",
		// methods what the map says of the code outside the workspace, and landed
		// what changed since the map.
		was     string
		methods *testimpact.Methods
		landed  map[string]fileEdit
		how     string
	}{
		{name: "an interface has it", desk: tracked, see: asks, methods: &testimpact.Methods{Version: reader}, how: seeFile + " asks for a method of that name"},
		{name: "it is looked up", desk: parcel, see: seeing(`count(reflect.ValueOf(server{}).MethodByName("Track").IsValid())`, server), methods: &testimpact.Methods{Version: reader}, how: seeFile + " looks a method of that name up"},
		{name: "a library may ask", desk: tracked, see: serves, methods: &testimpact.Methods{Version: reader, Names: []string{"Track"}}, how: "code outside the repository may ask for a method of that name"},
		{name: "nobody knows what the libraries ask for", desk: parcel, see: serves, how: "the map does not say"},
		{name: "another reader read them", desk: parcel, see: serves, methods: &testimpact.Methods{Version: reader + 1}, how: "the map does not say"},
		{name: "others may be linked since", desk: parcel, see: serves, methods: &testimpact.Methods{Version: reader}, landed: map[string]fileEdit{"go.mod": {"module example.com/repo\n", "module example.com/repo\n\ngo 1.30\n"}}, how: "go.mod changed since the map's commit"},
		{name: "a package that nobody knows is linked since", desk: parcel, see: serves, methods: &testimpact.Methods{Version: reader}, landed: map[string]fileEdit{"libs/names/more.go": {"", "package names\n\nimport _ \"example.com/repo/libs/later\"\n"}}, how: "the map does not know the package example.com/repo/libs/later"},
		{name: "the file could not be read, and has a service without an rpc", was: deskProto + "?\n", desk: deskProto + "service StockService {}\n", see: seeing("count(reflect.TypeOf(server{}).NumMethod())", "type server struct{ deskv1connect.UnimplementedStockServiceHandler }"), methods: &testimpact.Methods{Version: reader}, how: "another method for each rpc that did"},

		{name: "the interface has a message of its own for it", desk: parcel, see: asks, methods: &testimpact.Methods{Version: reader}},
		{name: "a library that may ask knows no message that came", desk: parcel, see: serves, methods: &testimpact.Methods{Version: reader, Names: []string{"Track"}}},
		{name: "another method is looked up", desk: tracked, see: seeing(`count(reflect.ValueOf(server{}).MethodByName("Place").IsValid())`, server), methods: &testimpact.Methods{Version: reader}},
		{name: "nobody knows, and it has none of the types", desk: tracked, see: seeing("count(name)")},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			more := map[string]string{seeFile: c.see}
			if c.was != "" {
				more[deskFile] = c.was
			}
			why := deskCase{desk: c.desk, more: more, landed: c.landed, change: func(in *testimpact.Input) {
				listsNoMethods(in)
				in.Map.Methods = c.methods
			}}.apart(t)
			if (why != "") != (c.how != "") || !strings.Contains(why, c.how) {
				t.Errorf("picked for %q, want %q", why, c.how)
			}
		})
	}
}
