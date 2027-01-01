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

// The cases of the next tests list See of libs/see/see.go, or what entries has, under
// generated.proto.servicesOnly, and have a change to auditFile.
const (
	auditFile = "proto/desk/v1/audit.proto"
	auditHead = "syntax = \"proto3\";\n\npackage desk.v1;\n\nimport \"google/protobuf/descriptor.proto\";\n\noption go_package = \"example.com/repo/gen/desk/v1;deskv1\";\n\n"
	// auditOption is a file with an option that services can carry, and no service.
	auditOption = auditHead + "message Audit {\n  string level = 1;\n}\n\nextend google.protobuf.ServiceOptions {\n  Audit audit = 50010;\n}\n"
	// readsServices lists the files and reads the path and the services of each.
	readsServices = `protoregistry.GlobalFiles.RangeFiles(func(f protoreflect.FileDescriptor) bool {
		if strings.HasPrefix(f.Path(), "desk/") {
			for i := range f.Services().Len() {
				count(f.Services().Get(i).Methods())
			}
		}
		return true
	})`
	// atHandWhole is how a test has auditFile at hand by its list of the files,
	// startsNew why one of those runs that have not.
	atHandWhole = "names RangeFiles, which leads to what " + auditFile + " declares, and that changed"
	startsNew   = "its process starts with the code generated from " + auditFile + ", which is new, and no other test runs that reads the services of every file"
)

// listing is the case with the functions listed.
func (c deskCase) listing(entries ...string) deskCase {
	change := c.change
	c.change = func(in *testimpact.Input) {
		for _, entry := range entries {
			in.Config.Generated.Proto.ServicesOnly = append(in.Config.Generated.Proto.ServicesOnly, testimpact.ServicesOnly{Function: entry, Why: "its test holds it to that"})
		}
		if change != nil {
			change(in)
		}
	}
	return c
}

// sees is the case in which auditFile came and See has the body, beside other code.
func sees(body string, more ...string) deskCase {
	return deskCase{changed: map[string]fileEdit{auditFile: {"", auditOption}}, more: map[string]string{seeFile: seeing(body, more...)}}
}

// apartExecuted has TestApart execute another function of see.go.
func apartExecuted(fn string) func(in *testimpact.Input) {
	return func(in *testimpact.Input) {
		at := slices.IndexFunc(in.Map.Tests, func(test testimpact.Test) bool { return test.Name == "TestApart" })
		in.Map.Funcs = append(in.Map.Funcs, seeFile+"#"+fn)
		in.Map.Tests[at].Executed = append(in.Map.Tests[at].Executed, len(in.Map.Funcs)-1)
	}
}

// A function that the config lists as one that reads of each file of the registry its
// path and its services alone (Proto.ServicesOnly) has a new file that shows in no
// service at hand by no list of them: of the tests that executed it one runs, for the
// start of its process. Whatever else the function does with the registry or with a
// file of it keeps them all, and a note says what.
func TestAFunctionThatReadsServicesAloneHasNoNewFileWithoutOneAtHand(t *testing.T) {
	t.Parallel()
	visits := func(body string) string {
		return "protoregistry.GlobalFiles.RangeFiles(func(f protoreflect.FileDescriptor) bool { " + body + "; return true })"
	}
	const services = "count(f.Services())"
	const withFile, hands, none = "does more with a file than read its path and its services", "hands RangeFiles a function that is written elsewhere", "reads the services of no file"
	type row struct {
		name, body string
		// more is what the function does beside, "" where it does no more.
		more string
	}
	cases := []row{
		{"the path and the services", readsServices, ""},
		{"the services", visits(services), ""},
		{"a registry that it is handed", "types.RangeFiles(func(f protoreflect.FileDescriptor) bool { " + services + "; return true })", ""},
		{"a field of the file's name", visits("x.f = " + "1; " + services), ""},
		{"two lists", visits(services) + "; " + visits("count(f.Services().Len())"), ""},

		{"only the path", visits("count(f.Path())"), none},
		{"how many files there are", "n := 0; protoregistry.GlobalFiles.RangeFiles(func(protoreflect.FileDescriptor) bool { n++; return true })", none},
		{"how many there are, by a file without a name", "n := 0; protoregistry.GlobalFiles.RangeFiles(func(_ protoreflect.FileDescriptor) bool { n++; return true })", none},
		{"the file, handed on", visits(services + "; count(f)"), withFile},
		{"the file, kept", visits(services + "; files = append(files, f)"), withFile},
		{"the file under another name", visits(services + "; g := f; count(g.Messages())"), withFile},
		{"a method of the file, not called", visits(services + "; count(f.Messages)"), withFile},
		{"a visitor of another place", "visit := func(f protoreflect.FileDescriptor) bool { count(f.Messages()); return true }; protoregistry.GlobalFiles.RangeFiles(visit)", hands},
		{"a visitor of another function", "protoregistry.GlobalFiles.RangeFiles(table.add)", hands},
		{"a loop over the files", "for f := range protoregistry.GlobalFiles.RangeFiles { count(f.Messages()) }", "asks the registry for more than the services of each file (GlobalFiles)"},
		{"the method, handed on", visits(services) + "; count(files.RangeFiles)", "asks the registry for more than the services of each file (RangeFiles)"},
		{"the registry, kept", "files := protoregistry.GlobalFiles; files.RangeFiles(func(f protoreflect.FileDescriptor) bool { " + services + "; return true })", "asks the registry for more than the services of each file (GlobalFiles)"},
		{"the registry of types", visits(services + "; count(protoregistry.GlobalTypes)"), "asks the registry for more than the services of each file (GlobalTypes)"},
		{"one list that reads more", visits(services) + "; " + visits("count(f.Services(), f.Messages())"), withFile},
	}
	for _, method := range []string{"Messages", "Enums", "Extensions", "Options", "Package", "Imports", "FullName", "Name", "Syntax", "SourceLocations", "ParentFile"} {
		cases = append(cases, row{"the file's " + method, visits(services + "; count(f." + method + "())"), withFile})
	}
	for _, method := range []string{
		"NumFiles", "NumFilesByPackage", "RangeFilesByPackage", "NumMessages", "RangeMessages", "NumEnums", "RangeEnums", "NumExtensions", "NumExtensionsByMessage", "RangeExtensions", "RangeExtensionsByMessage",
		"FindFileByPath", "FindDescriptorByName", "FindMessageByName", "FindMessageByURL", "FindEnumByName", "FindExtensionByName", "FindExtensionByNumber",
	} {
		cases = append(cases, row{"the registry's " + method, visits(services) + "; count(types." + method + "(name))", "asks the registry for more than the services of each file (" + method + ")"})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			_, reasons, plan := sees(c.body).listing(seeFile + "#See").plan(t)
			want, note := startsNew, seeFile+" See "+c.more+", and the config lists it under generated.proto.servicesOnly: the entry does nothing"
			if c.more != "" {
				// What the function names first is the reason.
				want = ", which leads to what " + auditFile + " declares, and that changed"
			}
			if why := reasons["e2e/a TestApart"]; !strings.HasSuffix(why, want) {
				t.Errorf("picked for %q, want one that ends in %q", why, want)
			}
			if also := reasons["e2e/a TestSees"] != ""; also != (c.more != "") {
				t.Errorf("another test that executed the function runs: %t, want %t", also, !also)
			}
			if noted := slices.Contains(plan.Notes, note); noted != (c.more != "") {
				t.Errorf("notes %q, want %q among them: %t", plan.Notes, note, !noted)
			}
		})
	}
}

// The function has the file at hand by whatever else leads to it, and every function
// that the config does not list has it as before. So has the listed one where the file
// was there already, or may show in a service.
func TestAFunctionThatReadsServicesAloneHasEveryOtherProtoFileAtHand(t *testing.T) {
	t.Parallel()
	const serves, helper = "\nservice AuditService {}\n", "func all(visit func(protoreflect.FileDescriptor) bool) { protoregistry.GlobalFiles.RangeFiles(visit) }"
	const beside = "proto/desk/v1/beside.proto"
	// by is a file of the tree that imports another, with more behind that.
	by := func(imports, more string) string {
		return edited(auditHead, "google/protobuf/descriptor.proto", imports) + more
	}
	audit := func(old, updated string, more ...string) deskCase {
		c := deskCase{changed: map[string]fileEdit{auditFile: {old, updated}}, more: map[string]string{seeFile: seeing(readsServices)}}
		for i := 0; i < len(more); i += 2 {
			c.more[more[i]] = more[i+1]
		}
		return c
	}
	with := func(c deskCase, change func(in *testimpact.Input)) deskCase { c.change = change; return c }
	// landed has the base of the change hold the file, where a source reads it.
	landed := func(read bool) func(in *testimpact.Input) {
		return func(in *testimpact.Input) {
			trees := in.Source.(source)
			in.Since = append(in.Since, testimpact.Change{Path: auditFile, Status: 'A'})
			if read {
				in.Source = baseSource{trees, treeWith(trees.old, map[string]string{auditFile: edited(auditOption, "level", "depth")})}
			}
		}
	}
	for _, c := range []struct {
		name string
		deskCase
		// entry is the function that the config lists, "" for See.
		entry, want string
	}{
		{name: "the file is new", deskCase: audit("", auditOption), want: startsNew},
		{name: "a method reads the services", deskCase: with(sees("table.fill()", "type rules struct{}\n\nfunc (r *rules) fill() { "+readsServices+" }"), apartExecuted("rules.fill")), entry: seeFile + "#rules.fill", want: startsNew},
		{name: "it is new, without an extension", deskCase: audit("", auditHead+"message Audit {}\n")},

		{name: "no entry lists the function", deskCase: audit("", auditOption), entry: seeFile + "#Saw", want: atHandWhole},
		{name: "the tree has not the file of the entry", deskCase: audit("", auditOption), entry: "libs/saw/saw.go#See", want: atHandWhole},
		{name: "it names the file's variable too", deskCase: sees(readsServices + "; count(deskv1.File_desk_v1_audit_proto)"), want: "names File_desk_v1_audit_proto"},
		{name: "it has the name of the message in a text", deskCase: sees(readsServices + `; count("desk.v1.Audit")`), want: "holds the name desk.v1.Audit in a text"},
		{name: "it reads the extension", deskCase: sees(readsServices + "; count(deskv1.E_Audit)"), want: "names E_Audit"},
		{name: "a function that it calls lists the files", deskCase: with(sees("all(nil)", helper), apartExecuted("all")), want: atHandWhole},
		{name: "the test executed another that lists them", deskCase: with(sees(readsServices, "func More() { "+readsServices+" }"), apartExecuted("More")), want: atHandWhole},
		{name: "the test executed another that counts the extensions", deskCase: with(sees(readsServices, "func More() { count(types.NumExtensions()) }"), apartExecuted("More")), want: "names NumExtensions"},
		{name: "the test executed another that looks an extension up by its number", deskCase: with(sees(readsServices, "func More() { count(protoregistry.GlobalTypes.FindExtensionByNumber(name, number)) }"), apartExecuted("More")), want: "names FindExtensionByNumber"},
		{name: "the test opened what was generated", deskCase: with(audit("", auditOption), func(in *testimpact.Input) {
			at := slices.IndexFunc(in.Map.Tests, func(test testimpact.Test) bool { return test.Name == "TestApart" })
			in.Map.Tests[at].Read = []string{deskGen + "/"}
		}), want: "opened the directory " + deskGen + "/"},

		{name: "the file has a service", deskCase: audit("", auditOption+serves), want: atHandWhole},
		{name: "it does not parse", deskCase: audit("", auditOption+"?\n"), want: atHandWhole},
		{name: "it stood already", deskCase: audit(edited(auditOption, "50010", "50011"), auditOption), want: atHandWhole},
		{name: "it had a service", deskCase: audit(auditOption+serves, auditOption), want: "names RangeFiles"},
		{name: "it went", deskCase: audit(auditOption, ""), want: atHandWhole},
		{name: "a landing brought it, and the change edits it", deskCase: with(audit("", auditOption), landed(true)), want: atHandWhole},
		{name: "a landing brought it, and nobody reads the base", deskCase: with(audit("", auditOption), landed(false)), want: atHandWhole},
		{name: "a file with a service imports it", deskCase: audit("", auditOption, beside, by("desk/v1/audit.proto", "service BesideService {}\n")), want: atHandWhole},
		{name: "one does through another file", deskCase: audit("", auditOption, beside, by("desk/v1/audit.proto", "message Beside {}\n"), billingFile, edited(billingProto, "desk/v1/desk.proto\";", "desk/v1/desk.proto\";\nimport \"desk/v1/beside.proto\";")), want: atHandWhole},
		{name: "one without a service does", deskCase: audit("", auditOption, beside, by("desk/v1/audit.proto", "message Beside {}\n")), want: startsNew},
		{name: "another file does not parse", deskCase: audit("", auditOption, beside, "?\n"), want: atHandWhole},
		{name: "another file has its name", deskCase: audit("", auditOption, beside, auditHead+"enum Level {\n  Audit = 0;\n}\n"), want: atHandWhole},
		{name: "another file has the number of its extension", deskCase: audit("", auditOption, beside, auditHead+"message Beside {\n  extend google.protobuf.ServiceOptions {\n    string beside = 0xC35A;\n  }\n}\n"), want: atHandWhole},
		{name: "another file has it for another message", deskCase: audit("", auditOption, beside, auditHead+"extend google.protobuf.MethodOptions {\n  string beside = 50010;\n}\n"), want: startsNew},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			entry := c.entry
			if entry == "" {
				entry = seeFile + "#See"
			}
			_, reasons, plan := c.listing(entry).plan(t)
			if why := reasons["e2e/a TestApart"]; (why != "") != (c.want != "") || !strings.Contains(why, c.want) {
				t.Errorf("picked for %q, want %q", why, c.want)
			}
			file, fn, _ := strings.Cut(entry, "#")
			note := "the tree under test holds no function " + file + " " + fn + ", which the config lists under generated.proto.servicesOnly: the entry does nothing"
			if unheld := entry == seeFile+"#Saw" || file != seeFile; slices.Contains(plan.Notes, note) != unheld {
				t.Errorf("notes %q, want %q among them: %t", plan.Notes, note, unheld)
			}
		})
	}
}

// A file without a service often declares the options that services carry. A function
// that reads them without a name, such as one that prints all options of a service,
// meets what changed there: in a file that stood already, and in a new one from the
// first service on that carries it, whose file imports it.
func TestAFunctionThatReadsTheOptionsOfAServiceMeetsTheFileThatDeclaresThem(t *testing.T) {
	t.Parallel()
	const prints = "protoregistry.GlobalFiles.RangeFiles(func(f protoreflect.FileDescriptor) bool { count(f.Path(), prototext.Format(f.Services().Get(0).Options())); return true })"
	proto2 := func(value string) string {
		return edited(edited(auditOption, "proto3", "proto2"), "message Audit {\n  string level = 1;\n}\n\nextend google.protobuf.ServiceOptions {\n  Audit audit = 50010;\n}", "extend google.protobuf.ServiceOptions {\n  optional string audit = 50010 [default = \""+value+"\"];\n}")
	}
	level := func(number string) string {
		return auditHead + "enum Level {\n  LEVEL_UNSPECIFIED = 0;\n  LEVEL_ALL = " + number + ";\n}\n\nextend google.protobuf.ServiceOptions {\n  Level audit = 50010;\n}\n"
	}
	carries := edited(edited(deskProto, "package desk.v1;\n", "package desk.v1;\n\nimport \"desk/v1/audit.proto\";\n"), "service ReturnService {\n", "service ReturnService {\n  option (audit) = {level: \"all\"};\n")
	for _, c := range []struct {
		name    string
		changed map[string]fileEdit
		desk    string
	}{
		{"the default of an option is another", map[string]fileEdit{auditFile: {proto2("none"), proto2("all")}}, ""},
		{"a value of an option has another number", map[string]fileEdit{auditFile: {level("1"), level("2")}}, ""},
		{"a service carries the new option", map[string]fileEdit{auditFile: {"", auditOption}}, carries},
	} {
		for _, body := range []string{prints, strings.Replace(prints, "prototext.Format(f.Services().Get(0).Options())", "proto.GetExtension(f.Services().Get(0).Options(), deskv1.E_Audit)", 1)} {
			_, reasons, plan := deskCase{changed: c.changed, desk: c.desk, more: map[string]string{seeFile: seeing(body)}}.listing(seeFile + "#See").plan(t)
			if why := reasons["e2e/a TestApart"]; why == "" || why == startsNew {
				t.Errorf("%s: picked for %q, want that it has the file at hand (%s)", c.name, why, body)
			}
			if slices.ContainsFunc(plan.Notes, func(note string) bool { return strings.Contains(note, "servicesOnly") }) {
				t.Errorf("%s: notes %q, want none of the entry", c.name, plan.Notes)
			}
		}
	}
}

// Of the tests that have the new file at hand no more one runs, the cheapest: a
// process that links a library with one of the file's names stops as it starts. None
// is added where one of them runs anyway.
func TestOneTestStartsWithANewFileThatShowsInNoService(t *testing.T) {
	t.Parallel()
	c := sees(readsServices).listing(seeFile + "#See")
	if picked, reasons, _ := c.plan(t); !slices.Equal(picked, []string{"TestApart"}) || reasons["e2e/a TestApart"] != startsNew {
		t.Errorf("picked %q for %q, want TestApart alone for %q", picked, reasons["e2e/a TestApart"], startsNew)
	}
	c.changed = map[string]fileEdit{auditFile: {"", auditOption}, deskFile: {deskProto, deskEdit("message Rest {}", "message Rest {\n  string left = 1;\n}")}}
	if _, reasons, _ := c.plan(t); reasons["e2e/a TestSees"] == "" || reasons["e2e/a TestApart"] != "" {
		t.Errorf("with a change that TestSees runs for: TestSees runs for %q, and TestApart for %q, want the first alone", reasons["e2e/a TestSees"], reasons["e2e/a TestApart"])
	}
}

// A helper of a test file that the config lists has such a file at hand no more than
// another function. No record holds it, so the cheapest test of all whose binary links
// the generated code runs.
func TestAHelperThatReadsServicesAloneHasNoNewFileWithoutOneAtHand(t *testing.T) {
	t.Parallel()
	const testFile = "e2e/a/a_test.go"
	test := "package a\n\nimport \"google.golang.org/protobuf/reflect/protoregistry\"\n\nfunc scopes() { " + readsServices + " }\n\nfunc TestApart(t *testing.T) { scopes() }\n"
	c := deskCase{changed: map[string]fileEdit{auditFile: {"", auditOption}}, more: map[string]string{testFile: test}}
	if why := c.apart(t); why == "" || why == startsNew {
		t.Errorf("not listed: picked for %q, want that it has the file at hand", why)
	}
	if why := c.listing(testFile + "#scopes").apart(t); why != startsNew {
		t.Errorf("listed: picked for %q, want %q", why, startsNew)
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

// A test that has at hand for sure what changed runs at every level, though there
// is more that it would be asked for at a wider one alone: a way up from a message,
// in a function of a package it executed that another test executes in one run and
// not in another.
func TestWhatATestHasAtHandForSureIsNotHeldBackForMore(t *testing.T) {
	t.Parallel()
	const upFile, rate = "libs/up/up.go", "gen/billing/v1/billing.pb.go#Rate.GetId"
	registry := seeing("protoregistry.GlobalFiles.RangeFiles(func(f protoreflect.FileDescriptor) bool { count(f.Services().Get(0).Methods()); return true })")
	asks := seeing("_, ok := to.(deskv1connect.OrderServiceHandler); count(ok)")
	for _, c := range []struct{ name, see, up, how string }{
		{"it lists the registry", registry, "count(d.ParentFile().Services())", "names RangeFiles"},
		{"it asks for the interface, and more code may", asks, "_, ok := d.(deskv1connect.OrderServiceHandler); count(ok)", "asks for OrderServiceHandler"},
		{"it may alone", seeing("count(name)"), "count(d.ParentFile().Services())", ""},
		{"it may ask for the interface alone", seeing("count(name)"), "_, ok := d.(deskv1connect.OrderServiceHandler); count(ok)", ""},
	} {
		for _, sometimes := range []string{"", "function"} {
			_, reasons, _ := deskCase{desk: tracked, levels: testimpact.Levels{Sometimes: sometimes}, more: map[string]string{
				seeFile: c.see, upFile: "package up\n\nimport (\n\t\"example.com/repo/gen/desk/v1/deskv1connect\"\n\t\"google.golang.org/protobuf/reflect/protoreflect\"\n)\n\nfunc Climb(d protoreflect.Descriptor) { " + c.up + " }\n\nfunc Rest() {}\n",
			}, change: func(in *testimpact.Input) {
				packages := in.Map.Packages
				linked := packages["libs/see"].Imports
				packages["libs/up"] = testimpact.Package{Imports: linked}
				packages["e2e/a"] = testimpact.Package{Imports: append([]string{"libs/see", "libs/up"}, linked...)}
				packages["e2e/b"] = packages["e2e/a"]
				in.Tests = map[string][]string{"e2e/a": {"TestApart"}, "e2e/b": {"TestClimbs"}}
				in.Map = testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
					passedTest("e2e/a", "TestApart", 1, []string{seeFile + "#See", upFile + "#Rest", rate}), passedTest("e2e/b", "TestClimbs", 2, []string{upFile + "#Climb", rate}),
				}, packages)
				in.Map.Sometimes = []int{slices.Index(in.Map.Funcs, upFile+"#Climb")}
			}}.plan(t)
			why := reasons["e2e/a TestApart"]
			if want := c.how != "" || sometimes == ""; (why != "") != want || !strings.Contains(why, c.how) && sometimes != "" {
				t.Errorf("%s, at the level %q: picked for %q, want %q", c.name, sometimes, why, c.how)
			}
		}
	}
}

// Where the files of the tree cannot be listed nobody can tell which code has a file
// at hand: every test runs whose binary links what is generated from it.
func TestEveryTestHasAFileAtHandWhereTheTreeCannotBeListed(t *testing.T) {
	t.Parallel()
	for _, linked := range []bool{true, false} {
		why := deskCase{desk: tracked, change: func(in *testimpact.Input) {
			in.Source = unlistedSource{in.Source.(source)}
			if !linked {
				in.Map.Packages["e2e/a"] = testimpact.Package{Imports: []string{"libs/names"}}
			}
		}}.apart(t)
		if want := "its binary links the package " + deskGen + ", generated from " + deskFile + ", which changed, and the files of the tree cannot be listed"; linked != (why == want) || !linked && why != "" {
			t.Errorf("its binary links the code: %t, picked for %q", linked, why)
		}
	}
}
