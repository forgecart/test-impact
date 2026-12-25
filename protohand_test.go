// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The cases of this file change something in a proto file that TestApart
// executed none of the code of (protochange_test.go): it executed the function
// See of libs/see/see.go, and what every process does that links the generated
// code.

// tracked is the file after an rpc came to one of its services.
var tracked = deskEdit("  // Place places one.\n", "  rpc Track(CancelRequest) returns (CancelResponse);\n")

// apart plans the case and says why TestApart is picked, "" where it is not.
func (c deskCase) apart(t *testing.T) string {
	t.Helper()
	_, reasons, _ := c.plan(t)
	return reasons["e2e/a TestApart"]
}

func TestATestThatExecutedNoneOfTheCodeRunsForWhatItHasAtHand(t *testing.T) {
	t.Parallel()
	const registry = "protoregistry.GlobalFiles.RangeFiles(func(f protoreflect.FileDescriptor) bool { "
	order := deskEdit("string sku = 1;", "string sku = 1;\n  string note = 6;")
	shelf, parcel := deskEdit("string name = 1;", "string name = 1;\n  string row = 2;"), deskEdit("message Rest {}", "message Rest {}\n\nmessage Parcel {}")
	for _, c := range []struct {
		name, desk, see string
		// how is how it can meet what changed, "" where it cannot.
		how string
	}{
		// The registry.
		{"it lists the rpcs of each service", tracked, seeing(registry + "count(f.Services().Get(0).Methods()); return true })"), "names RangeFiles"},
		{"it lists those of the files of a package", tracked, seeing(`types.RangeFilesByPackage("desk.v1", func(f protoreflect.FileDescriptor) bool { count(f.Services().Get(0).Methods()); return true })`), "names RangeFilesByPackage"},
		{"it lists the messages", parcel, seeing("types.RangeMessages(func(m protoreflect.MessageType) bool { count(m); return true })"), "names RangeMessages"},
		{"it counts the messages, and one came", parcel, seeing("count(types.NumMessages())"), "names NumMessages"},
		{"it lists the files for their paths, and a field came", shelf, seeing(registry + "count(f.Path()); return true })"), ""},
		{"it lists the rpcs of each service, and a field came", shelf, seeing(registry + "count(f.Services().Get(0).Methods()); return true })"), ""},
		{"it finds the service by its name", tracked, seeing(`d, _ := protoregistry.GlobalFiles.FindDescriptorByName("desk.v1.OrderService"); count(d.(protoreflect.ServiceDescriptor).Methods())`), "holds the name desk.v1.OrderService in a text"},
		{"it finds an rpc of it", tracked, seeing(`d, _ := protoregistry.GlobalFiles.FindDescriptorByName("desk.v1.OrderService.Track"); count(d)`), "holds the name desk.v1.OrderService in a text"},
		{"it finds another service", tracked, seeing(`d, _ := protoregistry.GlobalFiles.FindDescriptorByName("desk.v1.ReturnService"); count(d.(protoreflect.ServiceDescriptor).Methods())`), ""},
		{"it finds one whose name begins as that of the service does", tracked, seeing(`d, _ := protoregistry.GlobalFiles.FindDescriptorByName("desk.v1.OrderServiceNotes"); count(d.(protoreflect.ServiceDescriptor).Methods())`), ""},
		{"it finds a value of an enum", deskEdit("WAY_SEA = 1;", "WAY_SEA = 2;"), seeing(`d, _ := protoregistry.GlobalFiles.FindDescriptorByName("desk.v1.WAY_SEA"); count(d)`), "holds the name desk.v1.WAY_SEA in a text"},
		{"it finds the file by its path", tracked, seeing(`f, _ := protoregistry.GlobalFiles.FindFileByPath("desk/v1/desk.proto"); count(f.Services().Get(0).Methods())`), "holds the name desk.proto in a text"},
		{"it finds another file", tracked, seeing(`f, _ := protoregistry.GlobalFiles.FindFileByPath("stock/v1/stock.proto"); count(f.Services().Get(0).Methods())`), ""},
		{"it finds one by a name it was handed", tracked, seeing("d, _ := protoregistry.GlobalFiles.FindDescriptorByName(name); count(d.(protoreflect.ServiceDescriptor).Methods())"), ""},

		// The descriptors by their variables.
		{"it lists the rpcs by the file's descriptor", tracked, seeing("count(deskv1.File_desk_v1_desk_proto.Services().Get(0).Methods())"), "names File_desk_v1_desk_proto"},
		{"it renders a page of the file", tracked, seeing("to.Execute(nil, deskv1.File_desk_v1_desk_proto)"), "names File_desk_v1_desk_proto"},
		{"it lists the fields of one message", shelf, seeing(`count(deskv1.File_desk_v1_desk_proto.Messages().ByName("Shelf").Fields())`), "names File_desk_v1_desk_proto"},
		{"it lists those of another", shelf, seeing(`count(deskv1.File_desk_v1_desk_proto.Messages().ByName("Rest").Fields())`), ""},
		{"it lists those of a field's message by a file that imports it", order, strings.Replace(seeing("count(docs.File_billing_v1_billing_proto.Messages().Get(0).Fields().Get(0).Message().Fields())"), `"example.com/other/docs"`, `docs "example.com/repo/gen/billing/v1"`, 1), "names File_billing_v1_billing_proto"},
		{"it lists the rpcs that gRPC's description of the service has", tracked, seeing("for _, m := range deskv1.OrderService_ServiceDesc.Methods { count(m.MethodName) }"), "names OrderService_ServiceDesc"},
		{"it has the service's name of it", tracked, seeing("count(deskv1.OrderService_ServiceDesc.ServiceName)"), ""},

		// What holds the one that changed.
		{"it lists the fields of the messages that one has", order, seeing(`t, _ := protoregistry.GlobalTypes.FindMessageByName("desk.v1.PlaceRequest"); count(t.Descriptor().Fields().Get(0).Message().Fields())`), "holds the name desk.v1.PlaceRequest in a text"},
		{"it lists those of one that has none of it", order, seeing(`t, _ := protoregistry.GlobalTypes.FindMessageByName("desk.v1.CancelRequest"); count(t.Descriptor().Fields().Get(0).Message().Fields())`), ""},
		{"it lists those of one by the file's descriptor", order, seeing(`count(deskv1.File_desk_v1_desk_proto.Messages().ByName("PlaceRequest").Fields().Get(0).Message().Fields())`), "names File_desk_v1_desk_proto"},
		{"it lists those of one of another file", order, seeing(`t, _ := protoregistry.GlobalTypes.FindMessageByName("billing.v1.Invoice"); count(t.Descriptor().Fields().Get(0).Message().Fields())`), "holds the name billing.v1.Invoice in a text"},
		{"it finds that file by its path", order, seeing(`f, _ := protoregistry.GlobalFiles.FindFileByPath("billing/v1/billing.proto"); count(f.Messages().Get(0).Fields().Get(0).Message().Fields())`), "holds the name billing.proto in a text"},
		{"it lists what the rpcs of a service take", order, seeing(`d, _ := protoregistry.GlobalFiles.FindDescriptorByName("desk.v1.OrderService"); count(d.(protoreflect.ServiceDescriptor).Methods().Get(0).Input().Fields())`), "holds the name desk.v1.OrderService in a text"},

		// The path of a call.
		{"it calls the rpc that came", tracked, seeing(`to.post("/desk.v1.OrderService/Track")`), "holds the name desk.v1.OrderService in a text"},
		{"it calls one that was there", tracked, seeing(`to.post("/desk.v1.OrderService/Place")`), ""},
		{"it calls one that takes what changed", deskEdit("Order order = 1;", "Order order = 1;\n  string note = 2;"), seeing(`to.post("/desk.v1.OrderService/Place")`), "holds the name desk.v1.OrderService in a text"},
		{"it calls another of its service", deskEdit("Order order = 1;", "Order order = 1;\n  string note = 2;"), seeing(`to.post("/desk.v1.OrderService/Cancel")`), ""},

		// The constants of the names.
		{"it finds the service by connect's constant", tracked, seeing("d, _ := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(deskv1connect.OrderServiceName)); count(d.(protoreflect.ServiceDescriptor).Methods())"), "names OrderServiceName"},
		{"it finds another by its constant", tracked, seeing("d, _ := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(deskv1connect.ReturnServiceName)); count(d.(protoreflect.ServiceDescriptor).Methods())"), ""},

		// What stands outside the functions.
		{"it uses a constant that has the name", tracked, seeing("d, _ := protoregistry.GlobalFiles.FindDescriptorByName(service); count(d.(protoreflect.ServiceDescriptor).Methods())", `const service = "desk.v1.OrderService"`), "which uses service, changed in " + deskFile + " (" + seeFile + " holds the name desk.v1.OrderService in a text)"},
		{"it uses a variable that has the descriptor", tracked, seeing("count(orders.Methods())", "var orders = deskv1.File_desk_v1_desk_proto.Services().Get(0)"), "which uses orders, changed in " + deskFile + " (" + seeFile + " names File_desk_v1_desk_proto)"},
		{"it uses another", tracked, seeing("count(returns.Methods())", "var (\n\torders = deskv1.File_desk_v1_desk_proto.Services().Get(0)\n\treturns = description()\n)"), ""},

		// Nothing of it.
		{"it does nothing", tracked, seeing("count(name)"), ""},
		{"it names the Go type", shelf, seeing("fmt.Sprint(deskv1.Shelf{})"), ""},
		{"a comment changed", deskEdit("// Place places one.", "// Place."), seeing(registry + "count(f.Services().Get(0).Methods()); return true })"), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			why := deskCase{desk: c.desk, more: map[string]string{seeFile: c.see}}.apart(t)
			if (why != "") != (c.how != "") || !strings.Contains(why, c.how) {
				t.Errorf("picked for %q, want %q", why, c.how)
			}
			if c.how != "" && !strings.Contains(why, "leads to what "+deskFile+" declares, and that changed in ") {
				t.Errorf("reason %q says nothing of what changed", why)
			}
		})
	}
}

// A test that executed code generated from a file which imports the changed one
// has that at hand by the file its message stands in.
func TestAMessageLeadsToWhatItsFileImports(t *testing.T) {
	t.Parallel()
	c := deskCase{desk: tracked, more: map[string]string{seeFile: seeing("count(message.ParentFile().Imports().Get(0).Services().Get(0).Methods())")}}
	if why := c.apart(t); why != "" {
		t.Errorf("one that executed no such code is picked for %q", why)
	}
	c.change = func(in *testimpact.Input) {
		at := slices.IndexFunc(in.Map.Tests, func(test testimpact.Test) bool { return test.Name == "TestApart" })
		in.Map.Tests[at].Executed = slices.Sorted(slices.Values(append(in.Map.Tests[at].Executed, slices.Index(in.Map.Funcs, "gen/billing/v1/billing.pb.go#Rate.GetId"))))
	}
	if why := c.apart(t); !strings.Contains(why, "names ParentFile") {
		t.Errorf("one that did is picked for %q", why)
	}
}

// A variable that is made of a descriptor as the process starts keeps it for those
// that name the variable, and for no other test of the binary.
func TestAVariableKeepsADescriptorForThoseThatNameIt(t *testing.T) {
	t.Parallel()
	c := deskCase{desk: tracked, more: map[string]string{seeFile: seeing("count(first.Methods())",
		"var orders = deskv1.File_desk_v1_desk_proto.Services().Get(0)", "var first = wanted(orders)", "func More(d protoreflect.ServiceDescriptor) { count(d.Methods()) }")}}
	if why := c.apart(t); !strings.Contains(why, "names File_desk_v1_desk_proto") {
		t.Errorf("one that names it is picked for %q", why)
	}
	c.change = func(in *testimpact.Input) {
		in.Map.Funcs = append(in.Map.Funcs, seeFile+"#More")
		at := slices.IndexFunc(in.Map.Tests, func(test testimpact.Test) bool { return test.Name == "TestApart" })
		in.Map.Tests[at].Executed = []int{len(in.Map.Funcs) - 1}
	}
	if why := c.apart(t); why != "" {
		t.Errorf("one that lists the descriptor it is handed is picked for %q", why)
	}
}

// What a file declares is registered in the processes that hold its code.
func TestABinaryThatDoesNotLinkTheCodeHasNothingAtHand(t *testing.T) {
	t.Parallel()
	got, reasons, _ := deskCase{desk: tracked, more: map[string]string{seeFile: seeing("count(types.NumMessages(), " + `types.FindDescriptorByName("desk.v1.OrderService")` + ")")}, change: func(in *testimpact.Input) {
		in.Tests = map[string][]string{"e2e/a": {"TestApart"}, "e2e/b": {"TestFar"}}
		in.Map = testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
			passedTest("e2e/a", "TestApart", 1, []string{seeFile + "#See"}), passedTest("e2e/b", "TestFar", 1, []string{seeFile + "#See"}),
		}, map[string]testimpact.Package{"e2e/a": {Imports: []string{"libs/see", deskGen}}, "e2e/b": {Imports: []string{"libs/see"}}, "libs/see": {}, deskGen: {}})
	}}.plan(t)
	if !slices.Equal(got, []string{"TestApart"}) {
		t.Errorf("picked %q, want the test alone whose binary links the code (reasons %q)", got, reasons)
	}
}

// Of a function that a variable holds the record says who executed one of its
// file: whoever names the variable alone has nothing at hand.
func TestAFunctionThatAVariableHoldsIsAskedOfTheTestsThatExecutedOne(t *testing.T) {
	t.Parallel()
	c := deskCase{desk: tracked, more: map[string]string{seeFile: seeing("count(scopes)", "var scopes = func() int { return count(deskv1.File_desk_v1_desk_proto.Services().Get(0).Methods()) }")}}
	if why := c.apart(t); why != "" {
		t.Errorf("one that names the variable is picked for %q", why)
	}
	c.change = func(in *testimpact.Input) {
		in.Map.Funcs = append(in.Map.Funcs, testimpact.FuncKey(seeFile, testimpact.VarsFunc))
		at := slices.IndexFunc(in.Map.Tests, func(test testimpact.Test) bool { return test.Name == "TestApart" })
		in.Map.Tests[at].Executed = append(in.Map.Tests[at].Executed, len(in.Map.Funcs)-1)
	}
	if why := c.apart(t); !strings.Contains(why, "names File_desk_v1_desk_proto") {
		t.Errorf("one that executed the function is picked for %q", why)
	}
}

// A test's own function, and a helper of its file, have it at hand too.
func TestATestFileThatHasAProtoFileAtHandReachesItsTests(t *testing.T) {
	t.Parallel()
	const imports = "import (\n\tdeskv1 \"example.com/repo/gen/desk/v1\"\n\t\"google.golang.org/protobuf/reflect/protoregistry\"\n)\n\n"
	file := func(more, apart string) string {
		return "package a\n\n" + imports + more + "func TestApart(t *testing.T) { " + apart + " }\n\nfunc TestIdle(t *testing.T) {}\n"
	}
	const scopes = "func scopes() { protoregistry.GlobalFiles.RangeFiles(func(f protoreflect.FileDescriptor) bool { count(f.Services().Get(0).Methods()); return true }) }\n\n"
	for _, c := range []struct {
		name, test string
		want       bool
	}{
		{"it lists the registry", file("", "protoregistry.GlobalFiles.RangeFiles(func(f protoreflect.FileDescriptor) bool { count(f.Services().Get(0).Methods()); return true })"), true},
		{"a helper that it calls does", file(scopes, "scopes()"), true},
		{"a helper that it does not call does", file(scopes, ""), false},
		{"its table is of the descriptions that gRPC has", file("var served = []any{deskv1.OrderService_ServiceDesc}\n\n", "for _, service := range served { service.Methods }"), true},
	} {
		why := deskCase{desk: tracked, more: map[string]string{"e2e/a/a_test.go": c.test}}.apart(t)
		if (why != "") != c.want {
			t.Errorf("%s: picked for %q, want it picked: %v", c.name, why, c.want)
		}
	}
}

// A file that is judged as a whole says nothing of what it declares, unless it is
// new or what it imports is all that keeps it from being told by declaration.
func TestATestThatHasAFileAtHandThatIsJudgedAsAWhole(t *testing.T) {
	t.Parallel()
	const option = "option go_package = \"example.com/repo/gen/desk/v1;deskv1\";"
	lists := map[string]string{seeFile: seeing("count(deskv1.File_desk_v1_desk_proto.Services().Get(0).Methods())")}
	counts := map[string]string{seeFile: seeing("count(types.NumMessages())")}
	imported := func(desk string) string {
		return edited(desk, option, option+"\nimport \"google/protobuf/empty.proto\";")
	}
	extended := func(kind string) string {
		return deskEdit("message Rest {}", "extend google.protobuf.MethodOptions {\n  "+kind+" scope = 50001;\n}\n\nmessage Rest {\n  extend google.protobuf.MethodOptions {\n    string deep_scope = 50002;\n  }\n}")
	}
	const beside = "proto/desk/v1/parcel.proto"
	const parcel = "syntax = \"proto3\";\n\npackage desk.v1;\n\n" + option + "\n\nmessage Parcel {}\n"
	const whole, told = "leads to what " + deskFile + " declares, and that changed", "leads to what " + deskFile + " declares, and that changed in "
	for _, c := range []struct {
		name string
		deskCase
		want string
	}{
		{"a file that it imports came, with an rpc", deskCase{desk: imported(tracked), more: lists}, told + "OrderService: "},
		{"one came alone", deskCase{desk: imported(deskProto), more: lists}, ""},
		{"one came, with a field of a message", deskCase{desk: imported(deskEdit("string name = 1;", "string name = 1;\n  string row = 2;")), more: lists}, ""},
		{"it cannot be read", deskCase{desk: deskProto + "?\n", more: lists}, whole},
		{"it cannot be read, and the test has nothing of it", deskCase{desk: deskProto + "?\n", more: map[string]string{seeFile: seeing("count(name)")}}, ""},
		{"its syntax is another", deskCase{desk: deskEdit("syntax = \"proto3\";", "edition = \"2023\";"), more: lists}, whole},
		{"it went", deskCase{more: lists, changed: map[string]fileEdit{deskFile: {deskProto, ""}}}, whole},
		{"it is new, and one counts the messages", deskCase{more: counts, changed: map[string]fileEdit{beside: {"", parcel}}}, "names NumMessages, which leads to what " + beside + " declares, and that changed in Parcel: "},
		{"it is new, and one lists the rpcs of another", deskCase{more: lists, changed: map[string]fileEdit{beside: {"", parcel}}}, ""},
		{"it has another extension, and one reads that", deskCase{desk: extended("string"), more: map[string]string{deskFile: extended("bytes"), seeFile: seeing("count(proto.GetExtension(options, deskv1.E_Scope))")}}, whole},
		{"it has another extension, and one reads that of a message", deskCase{desk: extended("string"), more: map[string]string{deskFile: extended("bytes"), seeFile: seeing("count(proto.GetExtension(options, deskv1.E_Rest_DeepScope))")}}, whole},
		{"it has another extension, and one reads that of another file", deskCase{desk: extended("string"), more: map[string]string{deskFile: extended("bytes"), seeFile: seeing("count(proto.GetExtension(options, deskv1.E_Secret))")}}, ""},
	} {
		if why := c.apart(t); (why != "") != (c.want != "") || !strings.Contains(why, c.want) {
			t.Errorf("%s: picked for %q, want %q", c.name, why, c.want)
		}
	}
}

// What a landing changed is asked as it is by now too: the test executes that when
// it runs, and its record says nothing of it.
func TestATestHasAtHandWhatALandingBrought(t *testing.T) {
	t.Parallel()
	lists := seeing("count(deskv1.File_desk_v1_desk_proto.Services().Get(0).Methods())")
	for name, landed := range map[string]fileEdit{"it came to list": {seeing("count(name)"), lists}, "it does no more": {lists, seeing("count(name)")}} {
		if why := (deskCase{desk: tracked, landed: map[string]fileEdit{seeFile: landed}}).apart(t); !strings.Contains(why, "names File_desk_v1_desk_proto") {
			t.Errorf("%s: picked for %q", name, why)
		}
	}
}

// Where a test executes a function in one run and not in another, every one that
// executed its package may come to it, unless the level is sometimes=function.
func TestWhatATestHasAtHandFollowsTheLevels(t *testing.T) {
	t.Parallel()
	c := protoCase{
		more:     map[string]string{listFile: "package list\n\nimport ordersv1 \"example.com/repo/gen/orders/v1\"\n\nfunc See() { count(ordersv1.File_orders_v1_orders_proto.Services().Get(0).Methods()) }\n"},
		changed:  map[string]fileEdit{ordersFile: {ordersProto, withRPC}},
		unsteady: true,
	}
	for _, level := range []string{"", "function"} {
		c.levels = testimpact.Levels{Sometimes: level}
		got, reasons, _ := c.plan(t)
		want := []string{"e2e/a TestLists", "e2e/a TestUses", "e2e/c TestApart"}
		if level == "" {
			want = []string{"e2e/a TestLists", "e2e/a TestNear", "e2e/a TestUses", "e2e/c TestApart"}
		}
		if !slices.Equal(got, want) {
			t.Errorf("at the level %q: picked %q, want %q (reasons %q)", level, got, want, reasons)
		}
	}
}

// A test reads as a file what was generated from the proto file. Its record says of
// which directory the file was, and, apart from that, which directories it listed.
func TestATestThatOpenedWhatIsGeneratedRunsForAChangedProtoFile(t *testing.T) {
	t.Parallel()
	const some, listed, stands, may = "opened a generated file of ", "opened the directory ", ", where code generated from " + deskFile + " stands, which changed", ", where what is generated from " + deskFile + ", which changed, may stand"
	shelf, parcel := deskEdit("string name = 1;", "string name = 1;\n  string row = 2;"), deskEdit("message Rest {}", "message Rest {}\n\nmessage Parcel {}")
	comment, broken := deskEdit("// Place places one.", "// Place."), deskProto+"?\n"
	more := map[string]string{"gen/kept.json": "{}\n", "libs/web/web.go": "package web\n", "db/sqlc/orders.yaml": "version: \"2\"\n", "libs/stock/sqlc.yaml": "version: \"2\"\nsql:\n  - engine: postgresql\n    queries: queries\n    schema: schema\n    gen:\n      go: {package: gen, out: gen}\n"}
	for _, c := range []struct {
		name, desk, read, embeds string
		// older is set where the record is one that says nothing of files.
		older bool
		want  string
	}{
		{name: "a file beside its Go code", desk: shelf, read: deskGen + "/*", want: some + deskGen + "/" + stands},
		{name: "one below that", desk: shelf, read: deskGen + "/deskv1connect/*", want: some + deskGen + "/deskv1connect/" + stands},
		{name: "one above it", desk: shelf, read: "gen/*", want: some + "gen/" + stands},
		{name: "one in a directory whose name begins as its own does", desk: shelf, read: deskGen + "beta/*", want: some + deskGen + "beta/" + may},
		{name: "one of another proto file", desk: shelf, read: "gen/stock/v1/*"},
		{name: "one in a directory that holds what nobody knows", desk: shelf, read: "libs/web/gen/*", want: some + "libs/web/gen/" + may},
		{name: "one of typed queries, by the layout", desk: shelf, read: "libs/orders/gen/*"},
		{name: "one of typed queries, by a config", desk: shelf, read: "libs/stock/gen/*"},
		{name: "one of a test's own data", desk: shelf, read: "e2e/a/testdata/gen/*"},
		{name: "one, and a comment changed, which it may hold", desk: comment, read: deskGen + "/*", want: some + deskGen + "/" + stands},
		{name: "one, and the proto file cannot be read", desk: broken, read: deskGen + "/*", want: some + deskGen + "/" + stands},

		{name: "the directory alone, and a field came", desk: shelf, read: deskGen + "/"},
		{name: "the directory alone, and a field came: it may have opened a file", desk: shelf, read: deskGen + "/", older: true, want: listed + deskGen + "/" + stands},
		{name: "the directory alone, and a message came, which may have a file of its own", desk: parcel, read: "gen/", want: listed + "gen/" + stands},
		{name: "the directory alone, and the proto file cannot be read", desk: broken, read: "gen/", want: listed + "gen/" + stands},
		{name: "the directory alone, and a comment changed", desk: comment, read: deskGen + "/", older: true},
		{name: "a directory of no generated code", desk: parcel, read: "libs/web/"},
		{name: "one that git tracks and that holds the directory", desk: deskEdit("message Rest {}", "message Rest {}\n\nmessage Parcel {}", "gen/desk/v1;", "libs/web/gen/desk/v1;"), read: "libs/web/"},

		{name: "a package embeds one", desk: shelf, embeds: "gen/api.json", want: "executed the package libs/see, which embeds gen/api.json" + stands},
		{name: "a package embeds one, and a comment changed", desk: comment, embeds: "gen/api.json"},
		{name: "a package embeds a file that is tracked", desk: shelf, embeds: "gen/kept.json"},
		{name: "a package embeds one that is of no generator", desk: shelf, embeds: "libs/see/api.json"},
	} {
		why := deskCase{desk: c.desk, more: more, change: func(in *testimpact.Input) {
			in.Config.Generated.Dirs = []string{"gen"}
			in.Config.Generated.Sqlc = &testimpact.Sqlc{ConfigFiles: []string{"**/sqlc.yaml"}, Configs: "db/sqlc", ConfigOut: "libs/{name}/gen"}
			if in.Map.CoverVersion = testimpact.CoverVersion; c.older {
				in.Map.CoverVersion = 2
			}
			at := slices.IndexFunc(in.Map.Tests, func(test testimpact.Test) bool { return test.Name == "TestApart" })
			if c.read != "" {
				in.Map.Tests[at].Read = []string{c.read}
			}
			if c.embeds != "" {
				see := in.Map.Packages["libs/see"]
				see.Embeds = []string{c.embeds}
				in.Map.Packages["libs/see"] = see
			}
		}}.apart(t)
		if why != c.want {
			t.Errorf("%s: picked for %q, want %q", c.name, why, c.want)
		}
	}
	queries := protoCase{opened: "gen/queries/*", made: []string{"gen"}, changed: map[string]fileEdit{ordersFile: {ordersProto, withRPC}}}
	if _, reasons, _ := queries.plan(t); reasons["e2e/a TestOther"] != "" {
		t.Errorf("one of typed queries, by what the map holds: picked for %q", reasons["e2e/a TestOther"])
	}
}

// A type written by hand that serves a service lacks the method of an rpc that
// came, and its binary is not built. Which package holds the interface that it has
// to meet, the map says.
func TestAnRPCThatCameRunsATestOfEachBinaryThatLinksItsService(t *testing.T) {
	t.Parallel()
	const connect = deskGen + "/deskv1connect"
	served := deskProto[:strings.Index(deskProto, "// OrderService")] + deskProto[strings.Index(deskProto, "message PlaceRequest"):]
	linking := func(packages map[string]testimpact.Package, linked ...string) testimpact.Package {
		if _, ok := packages[connect]; !ok {
			linked = slices.DeleteFunc(linked, func(dir string) bool { return dir == connect })
		}
		return testimpact.Package{Imports: linked}
	}
	for _, c := range []struct {
		name, desk string
		more       map[string]string
		// executed is what the test of e2e/b did too, and unknown is set where the
		// map has no package of connect's.
		executed string
		unknown  bool
		want     []string
	}{
		{name: "an rpc came", desk: tracked, want: []string{"e2e/b TestServes"}},
		{name: "one went", desk: deskEdit("  rpc Return(CancelRequest) returns (CancelResponse);\n", ""), want: []string{"e2e/b TestServes"}},
		{name: "one takes another message", desk: deskEdit("rpc Return(CancelRequest)", "rpc Return(PlaceRequest)"), want: []string{"e2e/b TestServes"}},
		{name: "a service went", desk: deskEdit("service ReturnService {\n  rpc Return(CancelRequest) returns (CancelResponse);\n}\n", ""), want: []string{"e2e/b TestServes"}},
		{name: "the file cannot be read", desk: deskProto + "?\n", want: []string{"e2e/b TestServes"}},
		{name: "gRPC's code stands beside the messages", desk: tracked, executed: deskGen + "/desk_grpc.pb.go#RegisterOrderServiceServer", want: []string{"e2e/b TestServes", "e2e/c TestHolds"}},
		{name: "no package of connect's is known", desk: tracked, unknown: true, want: []string{"e2e/b TestServes", "e2e/c TestHolds"}},

		{name: "an rpc has another option", desk: deskEdit("option deprecated = true;", "option deprecated = false;")},
		{name: "a message came", desk: deskEdit("message Rest {}", "message Rest {}\n\nmessage Parcel {}")},
		{name: "a service came", desk: deskProto + "\nservice StockService {\n  rpc Count(CancelRequest) returns (CancelResponse);\n}\n"},
		{name: "a comment changed", desk: deskEdit("// Place places one.", "// Place.")},
		{name: "the options of a file without a service changed", more: map[string]string{deskFile: served}, desk: edited(served, "option go_package", "option deprecated = true;\noption go_package")},
	} {
		got, reasons, _ := deskCase{desk: c.desk, change: func(in *testimpact.Input) {
			packages := in.Map.Packages
			if c.unknown {
				delete(packages, connect)
				packages["e2e/a"] = linking(packages, deskGen, connect, "gen/billing/v1", "libs/see")
				packages["libs/see"] = linking(packages, deskGen, connect)
			}
			// One binary links the interfaces, one the messages alone.
			packages["e2e/b"], packages["e2e/c"] = linking(packages, deskGen, connect), linking(packages, deskGen)
			in.Tests = map[string][]string{"e2e/a": {"TestApart"}, "e2e/b": {"TestServes", "TestSlow"}, "e2e/c": {"TestHolds"}}
			serves := passedTest("e2e/b", "TestServes", 5, nil)
			if c.executed != "" {
				serves = passedTest("e2e/b", "TestServes", 5, []string{c.executed})
			}
			in.Map = testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
				passedTest("e2e/a", "TestApart", 1, []string{seeFile + "#See"}), serves, passedTest("e2e/b", "TestSlow", 50, nil), passedTest("e2e/c", "TestHolds", 5, nil),
			}, packages)
		}, more: c.more}.plan(t)
		want := c.want
		if len(want) > 0 {
			want = append([]string{"TestApart"}, want...)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: picked %q, want %q (reasons %q)", c.name, got, want, reasons)
		}
	}
}
