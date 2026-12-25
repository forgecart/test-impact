// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The cases of this file change something in a proto file that TestSees did
// not execute the code of (protochange_test.go), and ask whether the function
// See of libs/see/see.go, which it did execute, can meet that otherwise.

// The changes of the cases.
var (
	// response gives a field to a message that an rpc returns, request to one
	// that rpcs take, and shelf to one that nothing holds.
	response = deskEdit("message PlaceResponse {\n  string id = 1;", "message PlaceResponse {\n  string id = 1;\n  string note = 2;")
	request  = deskEdit("message CancelRequest {\n  string id = 1;", "message CancelRequest {\n  string id = 1;\n  string note = 2;")
	shelf    = deskEdit("string name = 1;", "string name = 1;\n  string row = 2;")
	// line gives one to a message that has another within it, and parcel is a
	// message that came.
	line   = deskEdit("int64 count = 1;", "int64 count = 1;\n  string unit = 3;")
	parcel = deskProto + "\nmessage Parcel {}\n"
	// speedier gives an enum a value, and renumbered another number to one.
	speedier   = deskEdit("SPEED_UNSPECIFIED = 0;", "SPEED_UNSPECIFIED = 0;\n  SPEED_FAST = 1;")
	renumbered = deskEdit("WAY_SEA = 1;", "WAY_SEA = 2;")
	// card gives a field to a message that others hold, and option changes one
	// of an rpc.
	card   = deskEdit("string number = 1;", "string number = 1;\n  string name = 2;")
	option = deskEdit("option deprecated = true;", "option deprecated = false;")
)

// seeing is libs/see/see.go with that body of See, which holds a descriptor of
// each kind, and more declarations.
func seeing(body string, more ...string) string {
	return `package see

import (
	"fmt"
	"os/exec"

	"connectrpc.com/grpcreflect"
	"example.com/other/docs"
	deskv1 "example.com/repo/gen/desk/v1"
	"example.com/repo/gen/desk/v1/deskv1connect"
	"example.com/repo/libs/names"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/dynamicpb"
)

func See(file protoreflect.FileDescriptor, service protoreflect.ServiceDescriptor, method protoreflect.MethodDescriptor, message protoreflect.MessageDescriptor, name protoreflect.FullName, types registry, to page) {
	` + body + "\n}\n" + strings.Join(append([]string{""}, more...), "\n")
}

func TestCodeThatCanMeetWhatChangedKeepsItsTests(t *testing.T) {
	t.Parallel()
	const (
		finds   = "_, err := protoregistry.GlobalTypes.FindMessageByName(desc.FullName()); err == nil"
		dynamic = "return dynamicpb.NewMessage(desc)"
	)
	for _, c := range []struct {
		name, desk, see string
		// how is what the pick of TestSees says, "" where it is not picked.
		how string
	}{
		// The lists of a file's descriptor, and of the registry.
		{"it lists the messages", shelf, seeing("file.Messages().Get(0)"), "it is led to (Messages)"},
		{"it keeps the list, and lists them", shelf, seeing("all := file.Messages(); fmt.Sprint(all.Len(), all.Get(0).Fields())"), "it is led to (Messages)"},
		{"it counts them", shelf, seeing("_ = file.Messages().Len()"), ""},
		{"it counts them, and one came", parcel, seeing("_ = file.Messages().Len()"), "(Messages)"},
		{"it counts those of the registry, and one came", parcel, seeing("types.NumMessages()"), "(NumMessages)"},
		{"it looks one up that did not change", shelf, seeing(`file.Messages().ByName("Rest").Fields()`), ""},
		{"it looks the changed one up", shelf, seeing(`file.Messages().ByName("Shelf").Fields()`), "holds the name Shelf in a text"},
		{"it looks one up by a name it was handed", shelf, seeing("file.Messages().ByName(name.Name()).Fields()"), "it is led to (Messages)"},
		{"it looks one up for its name", shelf, seeing("_ = file.Messages().ByName(name.Name()).FullName()"), ""},
		{"it looks one up for its name, and one came", parcel, seeing("_ = file.Messages().ByName(name.Name()).FullName()"), "it is led to (Messages)"},
		{"it looks whether there is one of a name, and one came", parcel, seeing("fmt.Sprint(file.Messages().ByName(name.Name()) == nil)"), "it is led to (Messages)"},
		{"it looks whether there is one of a name, and none came", shelf, seeing("fmt.Sprint(file.Messages().ByName(name.Name()) == nil)"), ""},
		{"it looks whether there is one of a name that did not change, and one came", parcel, seeing(`fmt.Sprint(file.Messages().ByName("Rest") == nil)`), ""},
		{"it looks whether there is an enum of a name, and a message came", parcel, seeing("fmt.Sprint(file.Enums().ByName(name.Name()) == nil)"), ""},
		{"it takes the method of the type", shelf, seeing("list := protoreflect.FileDescriptor.Messages; list(file).Get(0)"), "hands on what leads to it (Messages)"},
		{"it calls the method as a function of the type", shelf, seeing("protoreflect.FileDescriptor.Messages(file).Get(0)"), "hands on what leads to it (Messages)"},
		{"it calls a method of a type of the registry so", shelf, seeing("(*protoregistry.Types).FindMessageByName(nil, name)"), "hands on what leads to it (FindMessageByName)"},
		{"it lists the enums", speedier, seeing("file.Enums().Get(0)"), "it is led to (Enums)"},
		{"it ranges over the registry", shelf, seeing("types.RangeMessages(nil)"), "it is led to (RangeMessages)"},
		{"it asks for a place in the list, and a message came", parcel, seeing("message.Index()"), "(Index)"},
		{"it asks for a place in the list", shelf, seeing("message.Index()"), ""},

		// What an rpc returns, and what it takes.
		{"it asks what an rpc returns for its fields", response, seeing("method.Output().Fields()"), "it is led to (Output)"},
		{"it asks it for its name", response, seeing("_ = method.Output().FullName()"), ""},
		{"it compares it", response, seeing("_ = method.Output() == message"), ""},
		{"it asks what an rpc takes, which did not change", response, seeing("method.Input().Fields()"), ""},
		{"it asks what an rpc takes, which did", request, seeing("method.Input().Fields()"), "it is led to (Input)"},
		{"it asks the rpc of a name that returns another", response, seeing(`service.Methods().ByName("Cancel").Output().Fields()`), ""},
		{"it asks the rpc a function of its own finds by a name", response, seeing(`rpcOf("Cancel").Output().Fields()`), "it is led to (Output)"},
		{"it asks the one a method of its own does", response, seeing(`to.rpcOf("Cancel").Output().Fields()`), "it is led to (Output)"},
		{"it keeps that rpc", response, seeing(`cancel := service.Methods().ByName("Cancel"); cancel.Output().Fields()`), ""},
		{"it asks the rpc of a name that returns it", response, seeing(`service.Methods().ByName("Place").Output().Fields()`), "it is led to (Output)"},
		{"it keeps what an rpc returns, for its name", response, seeing("out := method.Output(); fmt.Sprint(out.Name())"), ""},
		{"it keeps it, for its fields", response, seeing("out := method.Output(); fmt.Sprint(out.Name(), out.Fields())"), "it is led to (Output)"},
		{"it keeps it, for its fields and then for its name", response, seeing("out := method.Output(); fmt.Sprint(out.Fields(), out.Name())"), "it is led to (Output)"},
		{"it keeps it in parentheses", response, seeing("out := (method.Output()); fmt.Sprint(out.Fields())"), "it is led to (Output)"},
		{"it declares a variable for it in parentheses", response, seeing("var out = (method.Output()); fmt.Sprint(out.Fields())"), "it is led to (Output)"},
		{"it asks for its name in parentheses", response, seeing("_ = (method.Output()).FullName()"), ""},
		{"it drops it", response, seeing("method.Output()"), ""},
		{"it keeps a method of it", response, seeing("fields := method.Output().Fields; fmt.Sprint(fields())"), "it is led to (Output)"},
		{"it returns it", response, seeing("fmt.Sprint(func() protoreflect.MessageDescriptor { return method.Output() }().Fields())"), "it is led to (Output)"},
		{"it puts it into a list", response, seeing("for _, out := range []protoreflect.MessageDescriptor{method.Output()} { out.Fields() }"), "it is led to (Output)"},
		{"it takes it for a key", response, seeing("seen[method.Output()] = true"), "it is led to (Output)"},
		{"it tells its type by a switch", response, seeing("switch out := method.Output().(type) { case interface{ Fields() }: out.Fields() }"), "it is led to (Output)"},
		{"it asks it for a member as a list has them", response, seeing("_ = method.Output().ByName()"), "it is led to (Output)"},
		{"it declares a variable for it", response, seeing("var out = method.Output(); out.Fields()"), "it is led to (Output)"},
		{"it hands the variable on to another by a short declaration", response, seeing("out := method.Output(); other := out; other.Fields()"), "it is led to (Output)"},
		{"it hands the variable on to a field", response, seeing("out := method.Output(); to.of = out"), "it is led to (Output)"},
		{"it hands the variable on to another", response, seeing("out := method.Output(); var other = out; other.Fields()"), "it is led to (Output)"},
		{"it keeps it under its own name again", response, seeing("out := method.Output(); { out := out; fmt.Sprint(out.Name()) }"), ""},
		{"it keeps it so, for its fields", response, seeing("out := method.Output(); { out := out; fmt.Sprint(out.Fields()) }"), "it is led to (Output)"},
		{"two variables that are set to each other", response, seeing("a := method.Output(); { b := a; { a := b; fmt.Sprint(a.Name(), b.Name()) } }"), ""},
		{"it sets a field to it", response, seeing("to.of = method.Output()"), "it is led to (Output)"},
		{"it sets a variable outside it", response, seeing("kept = method.Output()", "var kept protoreflect.MessageDescriptor"), "it is led to (Output)"},
		{"it hands the method on", response, seeing("defer to.ask(method.Output)"), "hands on what leads to it (Output)"},
		{"a program's output", response, seeing(`out, _ := exec.Command("git", "log").Output(); fmt.Sprint(out)`), ""},
		{"a test's output", response, strings.Replace(strings.Replace(seeing("to.write(tb.Output())"), "to page)", "to page, tb testing.TB)", 1), "\t\"fmt\"\n", "\t\"fmt\"\n\t\"testing\"\n", 1), ""},
		{"one of two rpcs", response, strings.Replace(seeing("cmp.Or(method, method).Output().Fields()"), "\t\"fmt\"\n", "\t\"cmp\"\n\t\"fmt\"\n", 1), "it is led to (Output)"},
		{"a field of that name", response, seeing("_ = to.Output.text"), ""},

		// Another function it hands that to.
		{"to one that asks for its name", response, seeing("text(method.Output())", "func text(of protoreflect.MessageDescriptor) string { return string(of.FullName()) }"), ""},
		{"to one that asks for its fields", response, seeing("text(method.Output())", "func text(of protoreflect.MessageDescriptor) int { return of.Fields().Len() }"), "it is led to (Output)"},
		{"to one that asks its second argument for its fields", response, seeing("text(1, method.Output())", "func text(n int, of protoreflect.MessageDescriptor) int { return of.Fields().Len() }"), "it is led to (Output)"},
		{"to one that has no name for it", response, seeing("text(method.Output())", "func text(protoreflect.MessageDescriptor) {}"), "it is led to (Output)"},
		{"to one that is written in another language", response, seeing("text(method.Output())", "func text(of protoreflect.MessageDescriptor) string"), "it is led to (Output)"},
		{"to one that hands it on to such a one", response, seeing("text(method.Output())", "func text(of protoreflect.MessageDescriptor) int { return count(of) }", "func count(of protoreflect.MessageDescriptor) int { return of.Fields().Len() }"), "it is led to (Output)"},
		{"to one of the generated code, which nobody reads", response, seeing("deskv1.Describe(method.Output())"), "it is led to (Output)"},
		{"to one that hands it to itself", response, seeing("text(method.Output())", "func text(of protoreflect.MessageDescriptor) string { return text(of) + string(of.Name()) }"), ""},
		{"to two that hand it to each other", response, seeing("text(method.Output())", "func text(of protoreflect.MessageDescriptor) string { return count(of) }", "func count(of protoreflect.MessageDescriptor) string { return text(of) + string(of.Name()) }"), "it is led to (Output)"},
		{"to the second of two, of which the first asks for its fields", response, seeing("text(method.Output()); count(method.Output())", "func text(of protoreflect.MessageDescriptor) string { count(of); return of.Fields() }", "func count(of protoreflect.MessageDescriptor) string { return text(of) }"), "it is led to (Output)"},
		{"to one of its own that has the name of another", response, seeing("text := func(of protoreflect.MessageDescriptor) { of.Fields() }; text(method.Output())", "func text(of protoreflect.MessageDescriptor) {}"), "it is led to (Output)"},
		{"to one that takes any number", response, seeing("text(method.Output())", "func text(of ...protoreflect.MessageDescriptor) {}"), "it is led to (Output)"},
		{"to a method", response, seeing("to.text(method.Output())", "func (page) text(of protoreflect.MessageDescriptor) {}"), "it is led to (Output)"},
		{"to a package of the workspace that asks for its name", response, seeing("names.Of(method.Output())"), ""},
		{"to a package of the workspace that asks for its fields", response, seeing("names.All(method.Output())"), "it is led to (Output)"},
		{"to a package outside the workspace", response, seeing("docs.Write(method.Output())"), "it is led to (Output)"},

		// The registry, asked for a name.
		{"it finds the changed message", shelf, seeing(`t, _ := types.FindMessageByName("desk.v1.Shelf"); t.Descriptor().Fields()`), "holds the name Shelf in a text"},
		{"it finds another", shelf, seeing(`t, _ := types.FindMessageByName("desk.v1.Card"); t.Descriptor().Fields()`), ""},
		{"it finds another by a name it converts", shelf, seeing(`t, _ := types.FindMessageByName(protoreflect.FullName("desk.v1.Card")); t.Descriptor().Fields()`), ""},
		{"it finds one by what a function makes of a text", shelf, seeing(`t, _ := types.FindMessageByName(names.For("shelf")); t.Descriptor().Fields()`), "it is led to (FindMessageByName)"},
		{"it finds one by what a function says", shelf, seeing("t, _ := types.FindMessageByName(wanted()); t.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it finds one and asks for its name", shelf, seeing("t, _ := types.FindMessageByName(name); _ = t.Descriptor().FullName()"), ""},
		{"it finds one and asks for its name, and one came", parcel, seeing("t, _ := types.FindMessageByName(name); _ = t.Descriptor().FullName()"), "it is led to (FindMessageByName)"},
		{"it asks whether there is one of a name, and one came", parcel, seeing("_, err := types.FindMessageByName(name); fmt.Sprint(err)"), "it is led to (FindMessageByName)"},
		{"it asks whether there is one of a name, and none came", shelf, seeing("_, err := types.FindMessageByName(name); fmt.Sprint(err)"), ""},
		{"it asks whether there is anything of a name, and a field came", shelf, seeing("_, err := types.FindDescriptorByName(name); fmt.Sprint(err)"), "it is led to (FindDescriptorByName)"},
		{"it asks whether there is anything of a name, and an option changed", option, seeing("_, err := types.FindDescriptorByName(name); fmt.Sprint(err)"), ""},
		{"it asks whether the registry knows a descriptor at hand, and one came", parcel, seeing("_, err := types.FindMessageByName(message.FullName()); fmt.Sprint(err)"), ""},
		{"it hands what it looks up to one that compares it, and one came", parcel, seeing("d, _ := types.FindDescriptorByName(name); there(d)", "func there(of protoreflect.Descriptor) bool { return of != nil }"), "it is led to (FindDescriptorByName)"},
		{"it takes what it finds for an rpc, and a message came", parcel, seeing("d, _ := types.FindDescriptorByName(name); d.(protoreflect.MethodDescriptor).Options()"), ""},
		{"it finds one by a name it was handed", shelf, seeing("t, _ := types.FindMessageByName(name); t.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it finds one by its type's address", shelf, seeing("t, _ := types.FindMessageByURL(name); t.Descriptor().Fields()"), "it is led to (FindMessageByURL)"},
		{"it finds one and makes a message, which executes its code", shelf, seeing("t, _ := types.FindMessageByName(name); m := t.New(); t.Descriptor().Fields(); m.Descriptor()"), ""},
		{"it makes nothing of it", shelf, seeing("t, _ := types.FindMessageByName(name); t.Zero(); t.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it calls a function before", shelf, seeing("t, _ := types.FindMessageByName(name); found(); t.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it makes something of a field", shelf, seeing("t, _ := types.FindMessageByName(name); to.of.New(); t.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it makes one of a number", shelf, seeing("t, _ := types.FindMessageByName(name); t.New(1); t.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it makes one as an if starts", shelf, seeing("t, _ := types.FindMessageByName(name); if m := t.New(); ok {}; t.Descriptor().Fields()"), ""},
		{"it makes none as an if starts", shelf, seeing("t, _ := types.FindMessageByName(name); if m := found(); ok {}; t.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it may make none", shelf, seeing("t, _ := types.FindMessageByName(name); if ok { t.New() }; t.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it may make none, by a condition's second half", shelf, seeing("t, _ := types.FindMessageByName(name); if ok && t.New() != nil {}; t.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it makes one in a condition", shelf, seeing("t, _ := types.FindMessageByName(name); if t.New() != nil {}; t.Descriptor().Fields()"), ""},
		{"it makes one in a function that may not run", shelf, seeing("t, _ := types.FindMessageByName(name); f := func() { t.New() }; t.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it makes one afterwards", shelf, seeing("t, _ := types.FindMessageByName(name); t.Descriptor().Fields(); t.New()"), "it is led to (FindMessageByName)"},
		{"it makes one of another type", shelf, seeing("t, _ := types.FindMessageByName(name); u, _ := types.FindMessageByName(name); u.New(); t.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it hands the type on to a name that another type has too", shelf, seeing("t, _ := types.FindMessageByName(name); t.New(); { u := t; u.Descriptor().Fields() }; u, _ := types.FindMessageByName(name); u.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it finds another after it made one", shelf, seeing("t, _ := types.FindMessageByName(name); t.New(); t, err := types.FindMessageByName(name); t.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it may jump over the making", shelf, seeing("t, _ := types.FindMessageByName(name); if ok { goto done }; t.New(); done: t.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it finds a value that has another number", renumbered, seeing(`v, _ := types.FindDescriptorByName("desk.v1.WAY_SEA"); fmt.Sprint(v)`), "holds the name WAY_SEA in a text"},
		{"it makes messages of every type of the registry", shelf, seeing("read(dynamicpb.NewTypes(protoregistry.GlobalFiles))"), "makes messages of every type it has the descriptor of (NewTypes)"},
		{"it finds what an rpc takes, which did not change", response, seeing("t, _ := types.FindMessageByName(method.Input().FullName()); t.Descriptor().Fields()"), ""},
		{"it finds what an rpc returns, and what one takes changed", request, seeing("t, _ := types.FindMessageByName(method.Output().FullName()); t.Descriptor().Fields()"), ""},
		{"it finds what holds a message", request, seeing("t, _ := types.FindMessageByName(message.Parent().FullName()); t.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it finds what another method of an rpc's request says", response, seeing("t, _ := types.FindMessageByName(method.Input().Extra()); t.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it finds what a function returned", response, seeing("m := wanted(); t, _ := types.FindMessageByName(m.FullName()); t.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it finds the second of what a method returned", response, seeing("_, m := method.Input(); t, _ := types.FindMessageByName(m.FullName()); t.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it finds what a variable holds that is declared with another", request, seeing("var m = method.Input(); m = method.Output(); t, _ := types.FindMessageByName(m.FullName()); t.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it finds what a variable holds that is the second of two", response, seeing("var n, m = both(); m = method.Input(); t, _ := types.FindMessageByName(m.FullName()); t.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it finds what a variable holds that is set to the second of two", response, seeing("m := method.Input(); _, m = both(); t, _ := types.FindMessageByName(m.FullName()); t.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it finds what a loop's variable holds that has the name of another", response, seeing("m := method.Input(); for _, m := range all { t, _ := types.FindMessageByName(m.FullName()); t.Descriptor().Fields() }"), "it is led to (FindMessageByName)"},
		{"it finds what the first of a loop's variables does", response, seeing("m := method.Input(); for m := range all { t, _ := types.FindMessageByName(m.FullName()); t.Descriptor().Fields() }"), "it is led to (FindMessageByName)"},
		{"it finds what a variable holds that others may set", response, seeing("m := method.Input(); fill(&m); t, _ := types.FindMessageByName(m.FullName()); t.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it finds what an rpc returns", response, seeing("t, _ := types.FindMessageByName(method.Output().FullName()); t.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it finds what a variable holds that is set twice", response, seeing("t, _ := types.FindMessageByName(message.FullName()); message = method.Input(); t.Descriptor().Fields()"), "it is led to (FindMessageByName)"},
		{"it takes what it finds for a service", shelf, seeing("d, _ := types.FindDescriptorByName(name); s := d.(protoreflect.ServiceDescriptor); s.Methods()"), ""},
		{"it takes what it finds for an rpc", shelf, seeing("d, _ := types.FindDescriptorByName(name); d.(protoreflect.MethodDescriptor).Options()"), ""},
		{"it takes what it finds for a service, and one changed", option, seeing("d, _ := types.FindDescriptorByName(name); s := d.(protoreflect.ServiceDescriptor); s.Options()"), "it is led to (FindDescriptorByName)"},
		{"it takes what it finds for a file, and asks for its path", shelf, seeing("d, _ := types.FindDescriptorByName(name); f := d.(protoreflect.FileDescriptor); fmt.Sprint(f.Path())"), ""},
		{"it takes what it finds for a file, and prints it", shelf, seeing("d, _ := types.FindDescriptorByName(name); f := d.(protoreflect.FileDescriptor); fmt.Sprint(f)"), "hands a descriptor to fmt"},
		{"it takes what it finds for a message", shelf, seeing("d, _ := types.FindDescriptorByName(name); m := d.(protoreflect.MessageDescriptor); m.Fields()"), "it is led to (FindDescriptorByName)"},

		// A message of a name the registry does not know is none of the file's.
		{"it makes a message of the registry's type, or else its own", response, seeing("fresh(method.Output())", "func fresh(desc protoreflect.MessageDescriptor) any { if "+finds+" { return nil }; "+dynamic+" }"), ""},
		{"it does so in an else", response, seeing("fresh(method.Output())", "func fresh(desc protoreflect.MessageDescriptor) any { if "+finds+" { found() } else { "+dynamic+" }; return nil }"), ""},
		{"it goes on where the registry knows it", response, seeing("fresh(method.Output())", "func fresh(desc protoreflect.MessageDescriptor) any { if "+finds+" { found() }; "+dynamic+" }"), "it is led to (Output)"},
		{"it asks for something else too", response, seeing("fresh(method.Output())", "func fresh(desc protoreflect.MessageDescriptor) any { if "+finds+" && ok { return nil }; "+dynamic+" }"), "it is led to (Output)"},
		{"it does so where the registry knows it", response, seeing("fresh(method.Output())", "func fresh(desc protoreflect.MessageDescriptor) any { if "+finds+" { "+dynamic+" }; return nil }"), "it is led to (Output)"},
		{"it does so in the else of something else", response, seeing("fresh(method.Output())", "func fresh(desc protoreflect.MessageDescriptor) any { if x := found(); ok { return nil } else { "+dynamic+" } }"), "it is led to (Output)"},
		{"it does so after something else", response, seeing("fresh(method.Output())", "func fresh(desc protoreflect.MessageDescriptor) any { if ok { return nil }; if t := found(); t != nil { return nil }; "+dynamic+" }"), "it is led to (Output)"},
		{"it does nothing where the registry knows it", response, seeing("fresh(method.Output())", "func fresh(desc protoreflect.MessageDescriptor) any { if "+finds+" {}; "+dynamic+" }"), "it is led to (Output)"},
		{"it asks another registry", response, seeing("fresh(method.Output())", "func fresh(desc protoreflect.MessageDescriptor) any { if "+strings.Replace(finds, "protoregistry.GlobalTypes", "own", 1)+" { return nil }; "+dynamic+" }"), "it is led to (Output)"},
		{"it asks after it made one", response, seeing("fresh(method.Output())", "func fresh(desc protoreflect.MessageDescriptor) any { dynamicpb.NewMessage(desc); if "+finds+" { return nil }; return nil }"), "it is led to (Output)"},

		// What is declared within it.
		{"it asks what a message stands in", line, seeing("message.Parent().Fields()"), "it is led to (Parent)"},
		{"it asks that for its name", line, seeing("_ = message.Parent().Name()"), ""},
		{"nothing stands in the one that changed", shelf, seeing("message.Parent().Fields()"), ""},

		// The rpcs of a service that changed.
		{"it asks an rpc for its options", option, seeing("service.Methods().ByName(name.Name()).Options()"), "it is led to (Methods)"},
		{"it asks the rpc that changed", option, seeing(`service.Methods().ByName("Cancel").Options()`), "holds the name Cancel in a text"},
		{"it asks another rpc", option, seeing(`service.Methods().ByName("Place").Options()`), ""},
		{"it asks a service for its rpcs", option, seeing("file.Services().ByName(name.Name()).Methods()"), "lists what a descriptor or a type holds (Methods)"},
		{"it asks what another service returns", option, seeing(`file.Services().ByName("ReturnService").FullName()`), ""},
		{"it asks an rpc for what it returns, and one returns another message", deskEdit("rpc Return(CancelRequest) returns (CancelResponse)", "rpc Return(CancelRequest) returns (PlaceResponse)"), seeing("method.Output().Fields()"), "it is led to (Output)"},
		{"it asks it for what it takes, and one takes another", deskEdit("rpc Return(CancelRequest)", "rpc Return(PlaceRequest)"), seeing("method.Input().Fields()"), "it is led to (Input)"},
		{"it asks an rpc for its service", option, seeing("method.Parent().Options()"), "it is led to (Parent)"},
		{"it lists the rpcs, and a message changed", shelf, seeing("service.Methods().Get(0).Options()"), ""},
		{"it names the service in a path", option, seeing(`fmt.Sprint("/desk.v1.OrderService/Place")`), "holds the name OrderService in a text"},
		{"it names the interface that gRPC's generator wrote", option, seeing("var client deskv1.OrderServiceClient; fmt.Sprint(client)"), "names OrderServiceClient, generated for what changed or holds it"},
		{"it names the interface of the service", option, seeing("var client deskv1connect.OrderServiceClient; fmt.Sprint(client)"), "names OrderServiceClient, generated for what changed or holds it"},

		// A call that is made by hand, by the path of an rpc.
		{"it calls the rpc that returns it", response, seeing(`to.post("/desk.v1.OrderService/Place")`), "names the path of OrderService/Place, an rpc that takes or returns what changed"},
		{"it calls one that takes it", request, seeing(`to.post("https://desk/desk.v1.OrderService/Cancel?get=1")`), "names the path of OrderService/Cancel, an rpc that takes or returns what changed"},
		{"it calls another", response, seeing(`to.post("/desk.v1.OrderService/Cancel")`), ""},
		{"it calls one of another service, which has its name", response, seeing(`to.post("/desk.v1.ReorderService/Place", "/desk.v1.OrderService/Placed")`), ""},
		{"it calls the one of two services of that name", deskEdit("message CancelResponse {}", "message CancelResponse {\n  string id = 1;\n}", "rpc Return(CancelRequest)", "rpc Cancel(CancelRequest)"), seeing(`to.post("/desk.v1.ReturnService/Cancel")`), "holds the name ReturnService in a text"},
		{"it puts the name of the service before it", response, seeing(`to.post(string(service.FullName()) + "/Place")`), "names the path of OrderService/Place"},
		{"it puts that into the text", response, seeing(`to.post(fmt.Sprintf("/%s/Place", service.FullName()))`), "names the path of OrderService/Place"},
		{"it keeps the path outside its functions", response, seeing("to.post(place)", `const place = "/desk.v1.OrderService/Place"`), "which uses place, changed in " + deskFile + " (" + seeFile + " names the path of OrderService/Place, an rpc that takes or returns what changed)"},
		{"it keeps one that nobody uses", response, seeing("to.post(name)", `const place = "/desk.v1.OrderService/Place"`), ""},
		{"it serves the rpc by the constant of its path", response, seeing("to.Handle(deskv1connect.OrderServicePlaceProcedure)"), ""},

		// Code that is no part of the workspace.
		{"it serves the descriptors", shelf, seeing("grpcreflect.NewStaticReflector(string(name))"), "hands descriptors to connectrpc.com/grpcreflect"},
		{"it prints the file's descriptor", shelf, seeing("fmt.Sprint(file)"), "hands a descriptor to fmt"},
		{"it prints its name", shelf, seeing("fmt.Sprint(file.Path())"), ""},
		{"it hands it to a package outside the workspace", shelf, seeing("docs.Write(file)"), "hands a descriptor to example.com/other/docs"},
		{"it hands it to a method nobody knows", shelf, seeing("to.Publish(file)"), "hands a descriptor to the method Publish"},
		{"it hands it to a method of the generated code, which nobody reads", shelf, seeing("to.Handle(file)"), "hands a descriptor to the method Handle"},
		{"it hands it to a method of the package", shelf, seeing("to.Publish(file)", "func (page) Publish(of protoreflect.FileDescriptor) {}"), ""},
		{"it hands it to one of a library of that name, by a field", shelf, seeing("to.out.Publish(file)", "type page struct{ out *docs.Writer }", "func (page) Publish(of protoreflect.FileDescriptor) {}"), "hands a descriptor to the method Publish"},
		{"it hands it to a method of the package, by a field", shelf, seeing("to.next.Publish(file)", "type page struct{ next *page }", "func (page) Publish(of protoreflect.FileDescriptor) {}"), ""},
		{"it hands it to one of an interface of the package", shelf, seeing("to.Publish(file)", "type publisher interface{ Publish(of protoreflect.FileDescriptor) }"), ""},
		{"it hands it to a method of the package that takes anything", shelf, seeing("to.Publish(file)", "func (page) Publish(of any) { docs.Write(of) }"), "hands a descriptor to the method Publish"},
		{"it hands it to one that takes what its type was given", shelf, seeing("to.Publish(file)", "func (book[T]) Publish(of T) { docs.Write(of) }"), "hands a descriptor to the method Publish"},
		{"it hands it to a method of another package of the workspace", shelf, seeing("to.Print(file)"), ""},
		{"a method hands it to one of its own name", shelf, seeing("var b book; b.Publish(file)", "func (b book) Publish(of protoreflect.FileDescriptor) { b.next.Publish(of) }"), "hands a descriptor to the method Publish"},
		{"it hands it to one that takes what has a path", shelf, seeing("to.Publish(file)", "func (page) Publish(of interface{ Path() string }) { docs.Write(of) }"), "hands a descriptor to the method Publish"},
		{"it hands it to one of two, of which the first takes anything", shelf, seeing("to.Publish(file)", "func (book) Publish(of ...any) { docs.Write(of) }", "func (page) Publish(of protoreflect.FileDescriptor) {}"), "hands a descriptor to the method Publish"},
		{"it hands it to one of two that takes anything", shelf, seeing("to.Publish(file)", "func (page) Publish(of protoreflect.FileDescriptor) {}", "func (book) Publish(of ...any) { docs.Write(of) }"), "hands a descriptor to the method Publish"},
		{"it asks protobuf's first module", shelf, strings.Replace(seeing("proto.MessageType(string(name))"), `"example.com/other/docs"`, `"github.com/golang/protobuf/proto"`, 1), "hands descriptors to github.com/golang/protobuf/proto"},
		{"it lets an expression name any type of a message's file", shelf, strings.Replace(seeing("docs.Types(to.Card)"), `"example.com/other/docs"`, `docs "cel.dev/cel-go/cel"`, 1), "hands descriptors to cel.dev/cel-go/cel"},
		{"it renders a template", shelf, seeing("to.Execute(nil, names.All)"), "renders a template (Execute)"},
		{"it runs the go command", shelf, seeing(`exec.Command("go", "vet", "./...")`), "runs the go command"},
		{"it reads a generated file", shelf, seeing(`read("gen/desk/v1/desk.pb.go")`), "holds the name .pb in a text"},
		{"it reads a directory of generated code", shelf, seeing(`read("gen/desk")`), "holds the name gen/desk in a text"},
		{"it reads one, beside a comment with a pattern", shelf, "// Package see is one of libs/*.\n" + seeing(`read("gen/desk")`), "holds the name gen/desk in a text"},
		{"it reads Go packages", shelf, strings.Replace(seeing(`docs.Import(string(name), "", 0)`), "example.com/other/docs", "go/build", 1), ""},
		{"it reads Go packages by their import's name", shelf, strings.Replace(seeing(`docs.Import(string(name), "", 0)`), `"example.com/other/docs"`, `docs "go/build"`, 1), "reads Go packages by go/build"},
		{"it serves the descriptors, below a comment that has a line as code has", shelf, "/*\nPackage see sees\ntype by type.\n*/\n" + seeing("grpcreflect.NewStaticReflector(string(name))"), "hands descriptors to connectrpc.com/grpcreflect"},

		// Its names.
		{"it holds the message's name in a sentence", shelf, seeing(`fmt.Sprint("a Shelf of books")`), ""},
		{"it holds its full name in one", shelf, seeing(`fmt.Sprint("no desk.v1.Shelf here")`), "holds the name Shelf in a text"},
		{"it names the message's type", shelf, seeing("fmt.Sprint(deskv1.Shelf{})"), "names Shelf, generated for what changed or holds it"},
		{"it names the type of the field of a oneof", card, seeing("fmt.Sprint(deskv1.Order_Voucher{})"), "names Order_Voucher, generated for what changed or holds it"},
		{"it names one that has another's name", card, seeing("fmt.Sprint(deskv1.Order_Card_{})"), "names Order_Card_, generated for what changed or holds it"},
		{"it names the type that makes one", card, seeing("fmt.Sprint(deskv1.Order_builder{})"), "names Order_builder, generated for what changed or holds it"},
		{"it names that of another's field", shelf, seeing("fmt.Sprint(deskv1.Order_Voucher{})"), ""},
		{"it does so where the import does not say the package's name", shelf, strings.Replace(seeing("fmt.Sprint(deskv1.Shelf{})"), "deskv1 ", "", 1), "names Shelf, generated for what changed or holds it"},
		{"it does so by an import of all names of the package", shelf, strings.Replace(seeing("fmt.Sprint(Shelf{})"), "deskv1 ", ". ", 1), "names Shelf, generated for what changed or holds it"},
		{"it names another's", shelf, seeing("fmt.Sprint(deskv1.Card{})"), ""},
		{"it names the type of one that holds it", card, seeing("fmt.Sprint(deskv1.PlaceRequest{})"), "names PlaceRequest, generated for what changed or holds it"},
		{"it names one of another file that holds it", card, strings.Replace(seeing("fmt.Sprint(docs.Invoice{})"), "example.com/other/docs", "example.com/repo/gen/billing/v1", 1), ""},
		{"it does so by the name of its import", card, strings.Replace(seeing("fmt.Sprint(docs.Invoice{})"), `"example.com/other/docs"`, `docs "example.com/repo/gen/billing/v1"`, 1), "names Invoice, generated for what changed or holds it"},
		{"it names one whose code no test executed", shelf, seeing("fmt.Sprint(deskv1.CancelResponse{})"), ""},
		{"it names the type of an enum that got a value", speedier, seeing("fmt.Sprint(deskv1.Speed(0))"), ""},
		{"it names a value that stays", speedier, seeing("fmt.Sprint(deskv1.Speed_SPEED_UNSPECIFIED)"), ""},
		{"it reads the names of the values", speedier, seeing("fmt.Sprint(deskv1.Speed_name)"), "which uses Speed_name, changed in " + deskFile},
		{"it reads those of another enum", speedier, seeing("fmt.Sprint(deskv1.Way_name)"), ""},
		{"it names a value that has another number", renumbered, seeing("fmt.Sprint(deskv1.Way_WAY_SEA)"), "which uses Way_WAY_SEA, changed in " + deskFile},
		{"it does so by another name of the import", renumbered, strings.ReplaceAll(seeing("fmt.Sprint(deskv1.Way_WAY_SEA)"), "deskv1", "pb"), "which uses Way_WAY_SEA, changed in " + deskFile},
		{"it does so by an import of all names", renumbered, strings.Replace(seeing("fmt.Sprint(Way_WAY_SEA)"), "deskv1 ", ". ", 1), "Way_WAY_SEA, changed in " + deskFile},
		{"it reads the default of a field", shelf, seeing("fmt.Sprint(deskv1.Default_Shelf_Name)"), "which uses Default_Shelf_Name, changed in " + deskFile},
		{"it reads that of a field of another", shelf, seeing("fmt.Sprint(deskv1.Default_Card_Number)"), ""},
		{"it reads the number of a field", shelf, seeing("fmt.Sprint(deskv1.Shelf_Name_case)"), "which uses Shelf_Name_case, changed in " + deskFile},
		{"it reads that of a field of one that holds what changed", card, seeing("fmt.Sprint(deskv1.Order_Voucher_case)"), "which uses Order_Voucher_case, changed in " + deskFile},
		{"it reads that of another's", shelf, seeing("fmt.Sprint(deskv1.Order_Voucher_case, deskv1.Order_Paid_not_set_case)"), ""},
		{"it reads that of one of another file that holds what changed", card, strings.Replace(seeing("fmt.Sprint(docs.Invoice_Order_case)"), `"example.com/other/docs"`, `docs "example.com/repo/gen/billing/v1"`, 1), "which uses Invoice_Order_case, changed in " + deskFile},
		{"it reads what another generator wrote for a file that holds nothing that changed", shelf, strings.Replace(seeing("fmt.Sprint(docs.InvoiceRules)"), `"example.com/other/docs"`, `docs "example.com/repo/gen/billing/v1"`, 1), ""},
		{"it reads what another generator wrote beside the messages", shelf, seeing("fmt.Sprint(deskv1.ShelfRules)"), "which uses ShelfRules, changed in " + deskFile},
		{"it reads what another wrote, which has the name of a function elsewhere", shelf, seeing("fmt.Sprint(deskv1.See)"), "which uses See, changed in " + deskFile},
		{"it reads what another wrote, which has the name of a message elsewhere", shelf, seeing("fmt.Sprint(deskv1.Invoice)"), "which uses Invoice, changed in " + deskFile},
		{"it reads the path of the file by its variable", shelf, seeing("fmt.Sprint(deskv1.File_desk_v1_desk_proto.Path())"), ""},
		{"it reads an option by the variable of its extension", shelf, seeing("fmt.Sprint(deskv1.E_Secret)"), ""},
		{"it reads the name of an rpc that gRPC's generator wrote", shelf, seeing("fmt.Sprint(deskv1.OrderService_Place_FullMethodName)"), ""},
		{"it reads what another wrote beside the services", shelf, seeing("fmt.Sprint(deskv1connect.Policies)"), "which uses Policies, changed in " + deskFile},
		{"it reads the names of a service and of its rpcs", option, seeing("fmt.Sprint(deskv1connect.OrderServiceName, deskv1connect.OrderServicePlaceProcedure)"), ""},
		{"it serves a service that did not change", shelf, seeing("deskv1connect.RegisterOrderServiceHandler(to, nil)"), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, reasons, plan := deskCase{desk: c.desk, more: map[string]string{
				seeFile:               c.see,
				"libs/names/names.go": "package names\n\nimport \"google.golang.org/protobuf/reflect/protoreflect\"\n\nfunc Of(d protoreflect.Descriptor) string { return string(d.FullName()) }\n\nfunc All(d protoreflect.MessageDescriptor) int { return d.Fields().Len() }\n\nfunc (l *List) Print(d protoreflect.FileDescriptor) {}\n",
			}}.plan(t)
			reason := reasons["e2e/a TestSees"]
			if picked := slices.Contains(got, "TestSees"); picked != (c.how != "") || !strings.Contains(reason, c.how) {
				t.Errorf("TestSees is picked = %v for %q, want %q (notes %q)", picked, reason, c.how, plan.Notes)
			}
			// One that executed code of the file and not See, and one that did
			// the opposite: it is asked where See finds the file by itself
			// (protohand_test.go).
			if slices.Contains(got, "TestIdle") || slices.Contains(got, "TestApart") != (c.how != "" && waysToDesk.MatchString(c.see)) {
				t.Errorf("picked %q (reasons %q)", got, reasons)
			}
		})
	}
}

// waysToDesk says that code finds what the file of the desk declares without a
// descriptor given to it: a full name does that, and so does the path of a call,
// but for that of an rpc whose service alone changed.
var waysToDesk = regexp.MustCompile(`(Range|Num)(Files|FilesByPackage|Messages|Enums)\(|File_desk_v1_desk_proto|_ServiceDesc|desk\.v1\.\w+[^/\w]|(post\(|= )"[^"]*desk\.v1\.\w+/`)

// What stands outside the functions is seen by those that name it, and where
// it runs as the process starts by every test of the binary.
func TestADeclarationThatCanMeetWhatChangedReachesTheTestsThatNameIt(t *testing.T) {
	t.Parallel()
	const holder = "libs/see/holder.go"
	for _, c := range []struct {
		name, holds, see string
		want             []string
	}{
		{"another name of the type", "type Rack = deskv1.Shelf", "_ = Rack{}", []string{"TestSees"}},
		{"a list of it", "type Racks []*deskv1.Shelf", "_ = Racks{{Name: name}}", []string{"TestSees"}},
		{"a struct with one", "type rack struct{ of deskv1.Shelf }", "var r rack; _ = r.of.Name", []string{"TestSees"}},
		{"a struct with some", "type rack struct{ of [2]deskv1.Shelf }", "var r rack; _ = r.of[0].Name", []string{"TestSees"}},
		{"another name of that", "type Rack = deskv1.Shelf\n\ntype Racks []Rack", "_ = Racks{{Name: name}}", []string{"TestSees"}},
		{"a variable", "var first = &deskv1.Shelf{}", "_ = first.Name", []string{"TestSees"}},
		{"a variable that holds a function of it", "var name = func(of deskv1.Shelf) string { return of.Name }", "_ = name", []string{"TestSees"}},
		{"a constant with its size", "const size = unsafe.Sizeof(deskv1.Shelf{})", "_ = size", []string{"TestSees"}},
		{"nobody names it", "type Rack = deskv1.Shelf", "_ = 1", nil},
		{"a struct with a pointer to one", "type rack struct{ of *deskv1.Shelf }", "var r rack; _ = r.of", nil},
		{"a struct with a list of some", "type rack struct{ of []deskv1.Shelf }", "var r rack; _ = r.of", nil},
		{"a struct with a pointer that a decoder sets", "type rack struct{ Of *deskv1.Shelf }", "var r rack; json.Unmarshal(text, &r); _ = r.Of.Name", []string{"TestSees"}},
		{"a struct with a list that one sets", "type rack struct{ by, Of map[string][]*deskv1.Shelf }", "var r rack; json.Unmarshal(text, &r); _ = r.Of", []string{"TestSees"}},
		{"a struct that has its fields and methods", "type rack struct{ *deskv1.Shelf }", "var r rack; _ = r.Label", []string{"TestSees"}},
		{"an interface and a function's type that take one", "type racks interface{ Put(deskv1.Shelf) }\n\ntype put func(deskv1.Shelf)", "var r racks; var p put; _, _ = r, p", nil},
		{"a type of a message that did not change", "type Rack = deskv1.Card", "_ = Rack{}", nil},
		{"a variable that is never named", "var _ = deskv1.Shelf{}", "_ = 1", nil},
		{"one that says what the type has", "var _ labels = (*deskv1.Shelf)(nil)", "_ = 1", nil},
		{"one whose value a function is handed", "var _ = keep(&deskv1.Shelf{})", "_ = 1", []string{"TestIdle", "TestSees"}},
		{"one whose type a function is given", "var _ = keep[deskv1.Shelf]()", "_ = 1", []string{"TestIdle", "TestSees"}},
		{"one whose value a function hands back", "func made(of any) any { return of }\n\nvar _ = made(&deskv1.Shelf{})", "_ = 1", nil},
		{"one that new makes", "var _ = []proto.Message{new(deskv1.Shelf), (*deskv1.Card)(nil)}", "_ = 1", nil},
		{"one beside a call that looks like that", "var _ = []any{deskv1.Shelf{}, (*names.Keep)(nil)}", "_ = 1", []string{"TestIdle", "TestSees"}},
		{"one that new makes of what a function returns", "var _ = new(keep(deskv1.Shelf{}))", "_ = 1", []string{"TestIdle", "TestSees"}},
		{"one that a channel hands over", "var _ = <-shelves(deskv1.Shelf{})", "_ = 1", []string{"TestIdle", "TestSees"}},
		{"one that a channel in it hands over", "var _ = []any{deskv1.Shelf{}, <-shelves}", "_ = 1", []string{"TestIdle", "TestSees"}},
		{"one that a function in it keeps, which nobody called", "var _ = func() { keep(deskv1.Shelf{}) }", "_ = 1", nil},
		{"one beside what a function is handed", "var (\n\t_ = deskv1.Shelf{}\n\t_ = keep(1)\n)", "_ = 1", nil},
		{"one beside another whose value a function is handed", "var (\n\t_ = keep(1)\n\t_ = keep(deskv1.Shelf{})\n)", "_ = 1", []string{"TestIdle", "TestSees"}},
		{"a name in a text of a constant", `const shelf = "desk.v1.Shelf"`, "_ = 1", []string{"TestIdle", "TestSees"}},
		{"a function that asks the registry, in a variable", "var find = func() { t, _ := types.FindMessageByName(name); t.Descriptor().Fields() }", "_ = 1", []string{"TestIdle", "TestSees"}},
		{"a variable set to what lists a descriptor", "var all = deskv1.File_desk_v1_desk_proto.Messages()", "_ = 1", []string{"TestIdle", "TestSees"}},
		{"a function that runs at its first call, which nobody called", "var first = sync.OnceValue(func() any { return keep(deskv1.Shelf{}) })", "_ = 1", nil},
		{"one that is called", "var first = sync.OnceValue(func() any { return keep(deskv1.Shelf{}) })", "_ = first()", []string{"TestSees"}},
		{"one that another variable's function calls", "var first = sync.OnceValue(func() any { return keep(deskv1.Shelf{}) })\n\nvar then = sync.OnceFunc(func() { first() })", "then()", []string{"TestSees"}},
		{"one that another variable takes its value from", "var first = sync.OnceValue(func() any { return keep(deskv1.Shelf{}) })\n\nvar value = first()", "_ = 1", []string{"TestIdle", "TestSees"}},
		{"one that is called where it is made", "var first = sync.OnceValue(func() any { return keep(deskv1.Shelf{}) })()", "_ = 1", []string{"TestIdle", "TestSees"}},
	} {
		got, reasons, _ := deskCase{desk: shelf, more: map[string]string{
			seeFile: "package see\n\nfunc See() { " + c.see + " }\n",
			holder:  "package see\n\nimport (\n\t\"sync\"\n\n\tdeskv1 \"example.com/repo/gen/desk/v1\"\n\t\"example.com/repo/libs/names\"\n)\n\n" + c.holds + "\n",
		}}.plan(t)
		got = slices.DeleteFunc(got, func(name string) bool { return name != "TestIdle" && name != "TestSees" })
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: picked %q, want %q (reasons %q)", c.name, got, c.want, reasons)
		}
	}
}

// What a variable does as the process starts is the same in every test of a
// binary. Where one of them answers for it, it is one of those that are asked: a
// cheaper one that has nothing to do with the file does not run.
func TestATestThatIsAskedAnswersForWhatAVariableDoesAtStart(t *testing.T) {
	t.Parallel()
	const holder = "libs/see/holder.go"
	probe := testimpact.Levels{Startup: "probe"}
	const cheapest = "the cheapest test of its binary"
	for _, c := range []struct {
		name, desk, holds, how string
		levels                 testimpact.Levels
		// executes is set where TestCancel executed a function of a variable.
		executes bool
	}{
		{"a function is handed its value", shelf, "var _ = keep(&deskv1.Shelf{})", cheapest, probe, false},
		{"it is made with what may fail", shelf, "func pair(of, by any) any { return []any{of, by} }\n\nvar _ = pair(&deskv1.Shelf{}, regexp.MustCompile(\"a\"))", cheapest, testimpact.Levels{}, false},
		{"a function is handed a value of an enum", renumbered, "var _ = keep(deskv1.Way_WAY_SEA)", cheapest, probe, false},
		{"a function in it is one a test executed", shelf, "var name = func() string { return reflect.TypeFor[deskv1.Shelf]().Field(1).Name }", "executed a function of a package-level variable of " + holder + ", which names Shelf", testimpact.Levels{}, true},
		{"a function that runs at its first call is one a test executed", shelf, "var name = sync.OnceValue(func() string { return reflect.TypeFor[deskv1.Shelf]().Field(1).Name })", "executed a function of a package-level variable of " + holder + ", which names Shelf", testimpact.Levels{}, true},
	} {
		plan := func(holds string) map[string]string {
			_, reasons, _ := deskCase{desk: c.desk, levels: c.levels, more: map[string]string{
				holder: "package see\n\nimport (\n\t\"reflect\"\n\t\"regexp\"\n\t\"sync\"\n\n\tdeskv1 \"example.com/repo/gen/desk/v1\"\n)\n\n" + holds + "\n",
			}, change: func(in *testimpact.Input) {
				if at := slices.IndexFunc(in.Map.Tests, func(test testimpact.Test) bool { return test.Name == "TestCancel" }); c.executes {
					in.Map.Funcs = append(in.Map.Funcs, holder+"#(vars)")
					in.Map.Tests[at].Executed = append(in.Map.Tests[at].Executed, len(in.Map.Funcs)-1)
				}
			}}.plan(t)
			return reasons
		}
		// TestCancel is the cheapest of the tests that executed code of the file.
		before, got := plan("var _ = 1"), plan(c.holds)
		if before["e2e/a TestCancel"] != "" || !strings.Contains(got["e2e/a TestCancel"], c.how) || len(got) != len(before)+1 {
			t.Errorf("%s: picked %q, and without that %q", c.name, got, before)
		}
	}
}

// Code that stands in the package of the generated code names what is
// generated there without the package's name.
func TestCodeInTheGeneratedPackageCanMeetWhatChanged(t *testing.T) {
	t.Parallel()
	const beside = deskGen + "/more.go"
	for _, c := range []struct{ name, desk, code, see, idle, sees string }{
		{name: "it names the type", desk: shelf, code: "func More() any { return Shelf{} }", idle: "names Shelf, generated for what changed or holds it"},
		{name: "it names that of a message within another", desk: deskEdit("string text = 1;", "string text = 1;\n    string by = 2;"), code: "func More() any { return Line_Note{} }", idle: "names Line_Note, generated for what changed or holds it"},
		{name: "it names another's", desk: shelf, code: "func More() any { return Card{} }"},
		{name: "it names a value", desk: renumbered, code: "func More() any { return Way_WAY_SEA }", idle: "which uses Way_WAY_SEA, changed in " + deskFile},
		{name: "it names one that stays", desk: renumbered, code: "func More() any { return Way_WAY_UNSPECIFIED }"},
		{name: "another package names what it declares", desk: shelf, code: "const Rules = 1\n\nfunc More() {}", see: "fmt.Sprint(deskv1.Rules)"},
	} {
		_, reasons, _ := deskCase{desk: c.desk, more: map[string]string{beside: "package deskv1\n\n" + c.code + "\n", seeFile: seeing(c.see)}, change: func(in *testimpact.Input) {
			at := slices.IndexFunc(in.Map.Tests, func(test testimpact.Test) bool { return test.Name == "TestIdle" })
			in.Map.Funcs = append(in.Map.Funcs, beside+"#More")
			in.Map.Tests[at].Executed = append(in.Map.Tests[at].Executed, len(in.Map.Funcs)-1)
		}}.plan(t)
		for name, want := range map[string]string{"TestIdle": c.idle, "TestSees": c.sees} {
			if reason := reasons["e2e/a "+name]; (reason != "") != (want != "") || !strings.Contains(reason, want) {
				t.Errorf("%s: %s is picked for %q, want %q", c.name, name, reason, want)
			}
		}
	}
}

// A file is only read whole where a word of it says that it may meet a change:
// each way has such words, in a file that holds nothing else.
func TestAWayIsFoundByItsWordsAlone(t *testing.T) {
	t.Parallel()
	const (
		kept  = "libs/see/kept.go"
		names = "libs/names/names.go"
	)
	keeps := map[string]string{
		kept:  "package see\n\nimport \"google.golang.org/protobuf/reflect/protoreflect\"\n\nfunc schema() protoreflect.FileDescriptor { return nil }\n\ntype page struct {\n\tlayout protoreflect.FileDescriptor\n\tlayouts []protoreflect.FileDescriptor\n}\n",
		names: "package names\n\nimport \"google.golang.org/protobuf/reflect/protoreflect\"\n\nvar Schema protoreflect.FileDescriptor\n\ntype Page struct{ Of protoreflect.FileDescriptor }\n\nvar text protoreflect.Name\n",
	}
	// A message within Shelf changes, which an rpc of two services takes.
	file := deskEdit("string name = 1;", "string name = 1;\n\n  message Board {\n    string wood = 1;\n  }", "service ReturnService {", "service StockService {\n  rpc Stock(Shelf) returns (Rest);\n}\n\nservice ReturnService {\n  rpc Stock(Shelf) returns (Rest);")
	for _, c := range []struct{ name, before, imports, body, how string }{
		{name: "nothing", imports: `"fmt"`, body: "fmt.Sprint(1)"},
		{name: "a list", body: "of.Messages().Get(0)", how: "(Messages)"},
		{name: "a list that is handed on", imports: `"google.golang.org/protobuf/reflect/protoreflect"`, body: "defer ask(of.Messages)", how: "(Messages)"},
		{name: "one whose dot ends the line above", body: "of.\n\t\tMessages().\n\t\tGet(0)", how: "(Messages)"},
		{name: "one behind a comment", body: "of. // the file\n\t\tMessages().Get(0)", how: "(Messages)"},
		{name: "one behind a comment on its line", body: "of. /* the file */ Messages().Get(0)", how: "(Messages)"},
		{name: "a field of that name", imports: `"fmt"`, body: "fmt.Sprint(of.Messages == nil)"},
		{name: "a finder", body: "of.FindMessageByName(name).Descriptor().Fields()", how: "(FindMessageByName)"},
		{name: "a template", body: "of.Execute(nil, name)", how: "renders a template (Execute)"},
		{name: "every type of a file", imports: `"google.golang.org/protobuf/types/dynamicpb"`, body: "ask(dynamicpb.NewTypes(of))", how: "(NewTypes)"},
		{name: "the type", imports: `deskv1 "example.com/repo/gen/desk/v1"`, body: "ask(deskv1.Shelf{})", how: "names Shelf"},
		{name: "that of a message within it, by an import of all names", imports: `. "example.com/repo/gen/desk/v1"`, body: "ask(Shelf_Board{})", how: "names Shelf_Board"},
		{name: "its name", body: `ask("desk.v1.Shelf")`, how: "holds the name Shelf"},
		{name: "the path of an rpc that takes it", body: `ask("/desk.v1.StockService/Stock")`, how: "names the path of StockService/Stock"},
		{name: "that of one of the same name", body: `ask("/desk.v1.ReturnService/Stock")`, how: "names the path of ReturnService/Stock"},
		{name: "the name of one", body: `ask("Stock")`},
		{name: "the go command", imports: `"os/exec"`, body: `exec.Command("go", "vet")`, how: "runs the go command"},
		{name: "a package that reads Go packages", imports: `"go/build"`, body: `build.Import(name, "", 0)`, how: "reads Go packages by go/build"},
		{name: "one that reads descriptors", imports: `"connectrpc.com/grpcreflect"`, body: "grpcreflect.NewStaticReflector(name)", how: "hands descriptors to connectrpc.com/grpcreflect"},
		{name: "one below a comment that has a line as code has", before: "/*\nPackage see sees\ntype by type.\n*/\n", imports: `"connectrpc.com/grpcreflect"`, body: "grpcreflect.NewStaticReflector(name)", how: "hands descriptors to connectrpc.com/grpcreflect"},
		{name: "protobuf's first module", imports: `"github.com/golang/protobuf/proto"`, body: "proto.MessageType(name)", how: "hands descriptors to github.com/golang/protobuf/proto"},
		{name: "a fork of it", imports: `"github.com/gogo/protobuf/proto"`, body: "proto.MessageType(name)", how: "hands descriptors to github.com/gogo/protobuf/proto"},
		{name: "a fork of that", imports: `"github.com/cosmos/gogoproto/proto"`, body: "proto.MessageType(name)", how: "hands descriptors to github.com/cosmos/gogoproto/proto"},
		{name: "one whose expressions name types", imports: `"github.com/google/cel-go/common/types"`, body: "types.NewRegistry(of)", how: "hands descriptors to github.com/google/cel-go/common/types"},
		{name: "one that writes for a schema registry", imports: `"github.com/confluentinc/confluent-kafka-go/v2/schemaregistry/serde/protobuf"`, body: "protobuf.NewSerializer(of)", how: "hands descriptors to github.com/confluentinc/confluent-kafka-go/v2/schemaregistry/serde/protobuf"},
		{name: "protobuf itself", imports: `"google.golang.org/protobuf/proto"`, body: "proto.Marshal(of)"},
		{name: "a directory of generated code", body: `ask("gen/desk")`, how: "holds the name gen/desk"},
		{name: "a package of generated code by the end of its path", body: `ask("../desk/v1")`, how: "holds the name desk/v1"},
		{name: "a file of a service's code", body: `ask("desk.connect.go")`, how: "holds the name .connect.go"},
		{name: "one beside a comment with a pattern", before: "// Package see is one of libs/*.\n", body: `ask("gen/desk") /* it asks */`, how: "holds the name gen/desk"},
		{name: "an import of generated code alone", imports: `_ "example.com/repo/gen/desk/v1"`, body: "ask(1)"},
		{name: "the variable of a descriptor", imports: "\"fmt\"\n\tdeskv1 \"example.com/repo/gen/desk/v1\"", body: "fmt.Sprint(deskv1.File_desk_v1_desk_proto)", how: "hands a descriptor to fmt"},
		{name: "a function of the package that returns one", imports: `"fmt"`, body: "fmt.Sprint(schema())", how: "hands a descriptor to fmt"},
		{name: "a field that holds one", imports: `"fmt"`, body: "fmt.Sprint(of.layout)", how: "hands a descriptor to fmt"},
		{name: "one before a comment", imports: `"fmt"`, body: "fmt.Sprint(of.layout /* its file */)", how: "hands a descriptor to fmt"},
		{name: "one that is taken for another type", imports: `"fmt"`, body: "fmt.Sprint(of.layout.(file))", how: "hands a descriptor to fmt"},
		{name: "one that is, on the next line", imports: `"fmt"`, body: "fmt.Sprint(of.layout.\n\t\t(file))", how: "hands a descriptor to fmt"},
		{name: "a field that holds some", imports: `"fmt"`, body: "fmt.Sprint(of.layouts...)", how: "hands a descriptor to fmt"},
		{name: "a list of one that is handed on, where no package of protobuf's is named", body: "defer ask(of.layout.Messages)", how: "(Messages)"},
		{name: "the registry itself", imports: "\"fmt\"\n\t\"google.golang.org/protobuf/reflect/protoregistry\"", body: "fmt.Sprint(protoregistry.GlobalFiles)", how: "hands a descriptor to fmt"},
		{name: "a variable of another package that holds one", imports: "\"fmt\"\n\t\"example.com/repo/libs/names\"", body: "fmt.Sprint(names.Schema)", how: "hands a descriptor to fmt"},
		{name: "a field of a type of another package", imports: "\"fmt\"\n\t\"example.com/repo/libs/names\"", body: "fmt.Sprint(names.One.Of)", how: "hands a descriptor to fmt"},
		{name: "a name that another package keeps to itself", imports: "\"fmt\"\n\t\"example.com/repo/libs/names\"", body: "fmt.Sprint(names.One.text)"},
	} {
		see := c.before + "package see\n\n"
		if c.imports != "" {
			see += "import (\n\t" + c.imports + "\n)\n\n"
		}
		_, reasons, _ := deskCase{desk: edited(file, "string wood = 1;", "string wood = 1;\n    string row = 2;"), more: map[string]string{deskFile: file, seeFile: see + "func See() { " + c.body + " }\n", kept: keeps[kept], names: keeps[names]}}.plan(t)
		if reason := reasons["e2e/a TestSees"]; (reason != "") != (c.how != "") || !strings.Contains(reason, c.how) {
			t.Errorf("%s: TestSees is picked for %q, want %q", c.name, reason, c.how)
		}
	}
}

// An import that gives a package no name stands for the one in its clause,
// which its path need not say: a proto file has it, or a Go file of the tree.
func TestAPackageIsCalledByTheNameInItsClause(t *testing.T) {
	t.Parallel()
	const labels = "package labels\n\nimport \"google.golang.org/protobuf/reflect/protoreflect\"\n\nvar Schema protoreflect.FileDescriptor\n\nfunc Write(of protoreflect.FileDescriptor) {}\n"
	for _, c := range []struct{ name, imports, body, how string }{
		{"a type of a proto file's", `"example.com/repo/gen/desk/v1"`, "fmt.Sprint(deskv1.Shelf{})", "names Shelf"},
		{"a variable of one of the tree", `"example.com/repo/libs/names"`, "fmt.Sprint(labels.Schema)", "hands a descriptor to fmt"},
		{"a function of it", `"example.com/repo/libs/names"`, "labels.Write(file)", ""},
		{"one of a package that a build makes", `"example.com/repo/gen/notes-v1"`, "notes.Write(file)", "hands a descriptor to the method Write"},
		{"one of a package of another name", `labels "example.com/repo/gen/notes-v1"`, "labels.Write(file)", ""},
	} {
		see := "package see\n\nimport (\n\t\"fmt\"\n\n\t" + c.imports + "\n\t\"google.golang.org/protobuf/reflect/protoreflect\"\n)\n\nfunc See(file protoreflect.FileDescriptor) { " + c.body + " }\n"
		_, reasons, _ := deskCase{desk: shelf, more: map[string]string{seeFile: see, "libs/names/names.go": labels}}.plan(t)
		if reason := reasons["e2e/a TestSees"]; (reason != "") != (c.how != "") || !strings.Contains(reason, c.how) {
			t.Errorf("%s: TestSees is picked for %q, want %q", c.name, reason, c.how)
		}
	}
}

// Whether a method takes a descriptor is asked of every file and package at
// hand: one of that name that takes anything is enough to doubt it.
func TestAMethodOfOneNameIsAskedEverywhere(t *testing.T) {
	t.Parallel()
	const typed, anything, imports = "func (page) Publish(of protoreflect.FileDescriptor) {}\n", "func (book) Publish(of any) {}\n", "\n\nimport \"google.golang.org/protobuf/reflect/protoreflect\"\n\nvar _ protoreflect.Name\n\n"
	for _, c := range []struct {
		name string
		more map[string]string
		want bool
	}{
		{"both say what they take", map[string]string{"libs/see/a.go": "package see" + imports + typed, "libs/names/names.go": "package names" + imports + typed}, false},
		{"one of two files does not", map[string]string{"libs/see/a.go": "package see" + imports + typed, "libs/see/b.go": "package see\n\n" + anything}, true},
		{"the first of two does not", map[string]string{"libs/see/a.go": "package see\n\n" + anything, "libs/see/b.go": "package see" + imports + typed}, true},
		{"one of two packages does not", map[string]string{"libs/see/a.go": "package see" + imports + typed, "libs/names/names.go": "package names\n\n" + anything}, true},
		{"the package itself does not", map[string]string{"libs/see/a.go": "package see\n\n" + anything, "libs/names/names.go": "package names" + imports + typed}, true},
		{"a field that holds a function says it", map[string]string{"libs/see/a.go": "package see" + imports + "type page struct{ Publish func(protoreflect.FileDescriptor) }\n"}, false},
		{"a field that holds one does not", map[string]string{"libs/see/a.go": "package see\n\ntype page struct{ Publish func(any) }\n"}, true},
		{"a package nobody imports says it", map[string]string{"libs/other/other.go": "package other" + imports + typed}, false},
	} {
		files := maps.Clone(c.more)
		files[seeFile] = seeing("to.Publish(file)")
		_, reasons, _ := deskCase{desk: shelf, more: files, change: func(in *testimpact.Input) { in.Map.Packages["libs/other"] = testimpact.Package{} }}.plan(t)
		if reason := reasons["e2e/a TestSees"]; (reason != "") != c.want {
			t.Errorf("%s: TestSees is picked for %q, want one = %v", c.name, reason, c.want)
		}
	}
}

// A function, or a method, is only asked what it does where it is the one that
// the tests executed.
func TestAFunctionThatMayBeAnotherIsNotFollowed(t *testing.T) {
	t.Parallel()
	const (
		head   = "package see\n\nimport \"google.golang.org/protobuf/reflect/protoreflect\"\n\n"
		name   = head + "func text(of protoreflect.MessageDescriptor) string { return string(of.FullName()) }\n"
		fields = head + "func text(of protoreflect.MessageDescriptor) int { return of.Fields().Len() }\n"
		typed  = head + "func (page) Publish(of protoreflect.FileDescriptor) {}\n"
		calls  = "text(method.Output())"
		hands  = "to.Publish(file)"
		file   = "libs/see/text.go"
	)
	for _, c := range []struct {
		name, see       string
		more            map[string]string
		changed, landed map[string]fileEdit
		how             string
	}{
		{name: "a function that asks for its name", see: calls, more: map[string]string{file: name}},
		{name: "one that another file declares too, for another system", see: calls, more: map[string]string{file: name, "libs/see/text_windows.go": fields}, how: "it is led to (Output)"},
		{name: "one that another file declares too, which stands before it", see: calls, more: map[string]string{file: name, "libs/see/other.go": fields}, how: "it is led to (Output)"},
		{name: "one that the change changed", see: calls, changed: map[string]fileEdit{file: {fields, name}}, how: "it is led to (Output)"},
		{name: "one that a landing changed", see: calls, landed: map[string]fileEdit{file: {fields, name}}, how: "it is led to (Output)"},
		{name: "one that changed, and that another file declares", see: calls, more: map[string]string{file: name}, changed: map[string]fileEdit{"libs/see/other.go": {name, name + "\n"}}, how: "it is led to (Output)"},
		{name: "a method that takes a descriptor", see: hands, more: map[string]string{file: typed}},
		{name: "one that a landing changed", see: hands, landed: map[string]fileEdit{file: {strings.Replace(typed, "protoreflect.FileDescriptor", "any", 1), typed}}, how: "hands a descriptor to the method Publish"},
	} {
		more := map[string]string{seeFile: seeing(c.see)}
		maps.Copy(more, c.more)
		_, reasons, _ := deskCase{desk: response, more: more, changed: c.changed, landed: c.landed}.plan(t)
		if reason := reasons["e2e/a TestSees"]; (reason != "") != (c.how != "") || !strings.Contains(reason, c.how) {
			t.Errorf("%s: TestSees is picked for %q, want %q", c.name, reason, c.how)
		}
	}
}

// The values of an enum within a message are named after the message.
func TestTheValuesOfAnEnumWithinAMessageAreKnown(t *testing.T) {
	t.Parallel()
	shelf := deskEdit("string name = 1;", "string name = 1;\n  enum Wood { WOOD_OAK = 0; WOOD_ASH = 1; }")
	for value, want := range map[string]string{"Shelf_WOOD_OAK": "", "Shelf_WOOD_ASH": "which uses Shelf_WOOD_ASH, changed in " + deskFile, "Shelf_Wood_name": "which uses Shelf_Wood_name, changed in " + deskFile} {
		_, reasons, _ := deskCase{desk: edited(shelf, "WOOD_ASH = 1;", "WOOD_ASH = 2;"), more: map[string]string{deskFile: shelf, seeFile: seeing("fmt.Sprint(deskv1." + value + ")")}}.plan(t)
		if reason := reasons["e2e/a TestSees"]; (reason != "") != (want != "") || !strings.Contains(reason, want) {
			t.Errorf("%s: TestSees is picked for %q, want %q", value, reason, want)
		}
	}
}

// A name of generated code is known where another proto file, or a function that
// the map holds, explains it.
func TestNamesOfGeneratedCodeThatAreExplainedReachNobody(t *testing.T) {
	t.Parallel()
	const below = deskGen + "/more"
	for _, c := range []struct{ name, see, how string }{
		{"a value of another file's enum", "fmt.Sprint(deskv1.Mood_MOOD_GOOD)", ""},
		{"that enum", "fmt.Sprint(deskv1.Mood(0))", ""},
		{"a value of an enum of a package below", "fmt.Sprint(docs.Kind_KIND_BIG)", ""},
		{"a function another generator wrote", "deskv1connect.Mount(to)", ""},
		{"a type another generator wrote", "fmt.Sprint(deskv1connect.Mounter{})", ""},
		{"a variable another generator wrote", "fmt.Sprint(deskv1connect.Mounts)", "which uses Mounts, changed in " + deskFile},
	} {
		got, reasons, _ := deskCase{desk: shelf, more: map[string]string{
			seeFile:                    strings.Replace(seeing(c.see), `"example.com/other/docs"`, `docs "example.com/repo/`+below+`"`, 1),
			"proto/desk/v1/mood.proto": "syntax = \"proto3\";\npackage desk.v1;\noption go_package = \"example.com/repo/gen/desk/v1;deskv1\";\nenum Mood { MOOD_GOOD = 0; }\n",
			"proto/desk/v1/kind.proto": "syntax = \"proto3\";\npackage kind.v1;\noption go_package = \"example.com/repo/" + below + ";kindv1\";\nenum Kind { KIND_BIG = 0; }\n",
		}, change: func(in *testimpact.Input) {
			in.Map.Packages[below] = testimpact.Package{}
			see := in.Map.Packages["libs/see"]
			see.Imports = append(slices.Clone(see.Imports), below, deskGen+"/deskv1connect")
			in.Map.Packages["libs/see"] = see
			in.Map.Funcs = append(in.Map.Funcs, deskGen+"/deskv1connect/desk.mount.go#Mount", deskGen+"/deskv1connect/desk.mount.go#Mounter.Do")
		}}.plan(t)
		reason := reasons["e2e/a TestSees"]
		if picked := slices.Contains(got, "TestSees"); picked != (c.how != "") || !strings.Contains(reason, c.how) {
			t.Errorf("%s: TestSees is picked = %v for %q, want %q", c.name, picked, reason, c.how)
		}
	}
}

// A test file can meet what changed too: its test, and those that reference a
// declaration of it that can.
func TestATestFileThatCanMeetWhatChangedKeepsItsTests(t *testing.T) {
	t.Parallel()
	const head = "package a\n\nimport (\n\t\"example.com/repo/gen/desk/v1/deskv1connect\"\n\t\"google.golang.org/protobuf/reflect/protoreflect\"\n)\n\nvar place protoreflect.MethodDescriptor\n\n"
	// A package that the test file does not import has a method Publish that
	// takes a descriptor, and says so.
	const names = "package names\n\nimport \"google.golang.org/protobuf/reflect/protoreflect\"\n\nfunc (page) Publish(of protoreflect.FileDescriptor) {}\n"
	for _, c := range []struct {
		name, tests string
		want        []string
	}{
		{"nothing", "func TestIdle(t *testing.T) {}\n\nfunc TestSees(t *testing.T) {}\n", nil},
		{"a test function", "func TestIdle(t *testing.T) {}\n\nfunc TestSees(t *testing.T) { place.Output().Fields() }\n", []string{"TestSees"}},
		{"one that asks for a name", "func TestIdle(t *testing.T) {}\n\nfunc TestSees(t *testing.T) { t.Log(place.Output().Name()) }\n", nil},
		{"a helper", "func fields() any { return place.Output().Fields() }\n\nfunc TestIdle(t *testing.T) {}\n\nfunc TestSees(t *testing.T) { fields() }\n", []string{"TestSees"}},
		{"a variable, which is set as the process starts", "var output = place.Output()\n\nfunc TestIdle(t *testing.T) {}\n\nfunc TestSees(t *testing.T) {}\n", []string{"TestIdle", "TestSees"}},
		{"what else runs then", "func TestMain(m *testing.M) { place.Output().Fields() }\n\nfunc TestIdle(t *testing.T) {}\n\nfunc TestSees(t *testing.T) {}\n", []string{"TestIdle", "TestSees"}},
		{"a file that does not parse", "func TestSees(t *testing.T) { place.Output()\n", []string{"TestIdle", "TestSees"}},
		{"one that calls the rpc by the constant of its path", "func TestIdle(t *testing.T) { post(deskv1connect.OrderServiceCancelProcedure) }\n\nfunc TestSees(t *testing.T) { post(deskv1connect.OrderServicePlaceProcedure) }\n", []string{"TestSees"}},
		{"one that does so by gRPC's", "func TestIdle(t *testing.T) {}\n\nfunc TestSees(t *testing.T) { post(deskv1connect.OrderService_Place_FullMethodName) }\n", []string{"TestSees"}},
		{"one that calls it by a constant of its own", "const place = deskv1connect.OrderServicePlaceProcedure\n\nfunc TestIdle(t *testing.T) {}\n\nfunc TestSees(t *testing.T) { post(place) }\n", []string{"TestSees"}},
		{"a method of a test file, which takes a descriptor", "func (page) Publish(of protoreflect.FileDescriptor) {}\n\nfunc TestIdle(t *testing.T) {}\n\nfunc TestSees(t *testing.T) { page{}.Publish(place.ParentFile()) }\n", nil},
		{"one that takes anything, whatever that of another package does", "func (page) Publish(of any) {}\n\nfunc TestIdle(t *testing.T) {}\n\nfunc TestSees(t *testing.T) { page{}.Publish(place.ParentFile()) }\n", []string{"TestSees"}},
	} {
		got, reasons, _ := deskCase{desk: response, more: map[string]string{"e2e/a/a_test.go": head + c.tests, "libs/names/names.go": names}}.plan(t)
		got = slices.DeleteFunc(got, func(name string) bool { return name != "TestIdle" && name != "TestSees" })
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: picked %q, want %q (reasons %q)", c.name, got, c.want, reasons)
		}
	}
}

// Where a helper of a test file reads the file's descriptor, the other tests of
// the package are asked too, though they executed none of its code: they were
// picked for the helper before. For a change of all of the file they still are.
func TestTheTestsBesideAHelperThatReadsTheDescriptorAreAsked(t *testing.T) {
	t.Parallel()
	const file = "package a\n\nimport deskv1 \"example.com/repo/gen/desk/v1\"\n\n"
	for _, c := range []struct {
		name, desk, tests, see string
		// apart is what the pick of TestApart says, which executed See alone.
		apart string
	}{
		{name: "no helper", desk: shelf, tests: "func TestIdle(t *testing.T) { _ = deskv1.File_desk_v1_desk_proto.Path() }\n", see: "file.Messages().Get(0)"},
		{name: "a helper", desk: shelf, tests: "func fields() any { return deskv1.File_desk_v1_desk_proto.Messages() }\n", see: "file.Messages().Get(0)", apart: "a test file of its package reads the descriptor of " + deskFile + ", which changed in Shelf, and can meet that without executing the code generated for it: executed " + seeFile + " See, which asks more than its name of what it is led to (Messages)"},
		{name: "a variable that no test names", desk: shelf, tests: "var file = deskv1.File_desk_v1_desk_proto\n", see: "file.Messages().Get(0)", apart: "a test file of its package reads the descriptor of " + deskFile + ", which changed in Shelf, and can meet that without executing the code generated for it: executed " + seeFile + " See, which asks more than its name of what it is led to (Messages)"},
		{name: "a helper, and it asks for nothing that changed", desk: shelf, tests: "func fields() any { return deskv1.File_desk_v1_desk_proto.Messages() }\n", see: "file.Path()"},
		{name: "a helper, and all of the file changed", desk: deskEdit("package desk.v1;", "package desk.v2;"), tests: "func fields() any { return deskv1.File_desk_v1_desk_proto.Messages() }\n", see: "file.Path()", apart: "the test file e2e/a/a_test.go of its package reads the descriptor of " + deskFile + " outside its test functions, which changed"},
		{name: "a test function, and all of the file changed", desk: deskEdit("package desk.v1;", "package desk.v2;"), tests: "func TestIdle(t *testing.T) { _ = deskv1.File_desk_v1_desk_proto.Path() }\n", see: "file.Path()"},
		{name: "a helper, and a comment changed", desk: deskEdit("// Place places one.", "// Place."), tests: "func fields() any { return deskv1.File_desk_v1_desk_proto.Messages() }\n", see: "file.Messages().Get(0)"},
	} {
		_, reasons, _ := deskCase{desk: c.desk, more: map[string]string{"e2e/a/a_test.go": file + c.tests, seeFile: seeing(c.see)}}.plan(t)
		if reason := reasons["e2e/a TestApart"]; reason != c.apart {
			t.Errorf("%s: TestApart is picked for %q, want %q", c.name, reason, c.apart)
		}
	}
}

// A test that executed the code generated for what changed runs for that alone:
// what else it can meet is not asked.
func TestATestThatExecutedWhatChangedIsNotAskedWhatElseItCanMeet(t *testing.T) {
	t.Parallel()
	_, _, plan := deskCase{desk: shelf, more: map[string]string{seeFile: seeing("file.Messages().Get(0)")}, change: func(in *testimpact.Input) {
		at := slices.IndexFunc(in.Map.Tests, func(test testimpact.Test) bool { return test.Name == "TestSees" })
		in.Map.Funcs = append(in.Map.Funcs, deskGen+"/desk.pb.go#Shelf.ProtoReflect")
		in.Map.Tests[at].Executed = append(in.Map.Tests[at].Executed, len(in.Map.Funcs)-1)
	}}.plan(t)
	at := slices.IndexFunc(plan.Picks, func(pick testimpact.Pick) bool { return pick.Name == "TestSees" })
	if at < 0 || len(plan.Picks[at].All) != 1 {
		t.Errorf("TestSees is picked for %+v of %q, want for the code it executed alone", plan.Picks[max(at, 0)], plan.PickReasons)
	}
}

// A test that reads a Go type by reflection executes nothing of it. It ran for
// another changed proto file, whose code it did execute, as long as each was
// judged as a whole: it is asked of all of them.
func TestATestOfOneChangedProtoFileIsAskedOfTheOthers(t *testing.T) {
	t.Parallel()
	const stockFile = "proto/stock/v1/stock.proto"
	stock := "syntax = \"proto3\";\npackage stock.v1;\noption go_package = \"example.com/repo/gen/stock/v1;stockv1\";\nmessage Box {}\n"
	box := fileEdit{stock, edited(stock, "message Box {}", "message Box {\n  string size = 1;\n}")}
	rate := fileEdit{billingProto, edited(billingProto, "message Rate {\n  string id = 1;", "message Rate {\n  string id = 1;\n  string note = 2;")}
	sees := func(name string) string {
		return "package see\n\nimport (\n\t\"reflect\"\n\n\tbillingv1 \"example.com/repo/gen/billing/v1\"\n\tdeskv1 \"example.com/repo/gen/desk/v1\"\n\tstockv1 \"example.com/repo/gen/stock/v1\"\n)\n\nfunc See() int { return reflect.TypeFor[" + name + "]().NumField() }\n"
	}
	const (
		comment = "// Place."
		ran     = "executed code generated from " + deskFile
		reads   = "a test file of its package reads the descriptor of " + deskFile
		names   = " without executing the code generated for it: executed " + seeFile + " See, which names "
		more    = ", generated for what changed or holds it"
	)
	helper := "package a\n\nimport deskv1 \"example.com/repo/gen/desk/v1\"\n\nfunc path() string { return deskv1.File_desk_v1_desk_proto.Path() }\n"
	for _, c := range []struct {
		name, desk, see, tests string
		changed                map[string]fileEdit
		// want holds what the picks of TestSees and of TestApart say, which executed
		// See: the first executed code of the desk's file too.
		sees, apart []string
	}{
		{name: "the file after it", desk: shelf, see: "stockv1.Box", changed: map[string]fileEdit{stockFile: box}, sees: []string{ran + ", which changed too, and can meet what changed in " + stockFile + " (Box)" + names + "Box" + more}},
		{name: "the file before it", desk: shelf, see: "billingv1.Rate", changed: map[string]fileEdit{billingFile: rate}, sees: []string{ran + ", which changed too, and can meet what changed in " + billingFile + " (Rate)" + names + "Rate" + more}},
		{name: "a comment in its own", desk: deskEdit("// Place places one.", comment), see: "stockv1.Box", changed: map[string]fileEdit{stockFile: box}, sees: []string{ran + ", which changed too, and can meet what changed in " + stockFile + " (Box)" + names + "Box" + more}},
		{
			name: "a comment, and a helper that reads its descriptor", desk: deskEdit("// Place places one.", comment), see: "stockv1.Box", tests: helper, changed: map[string]fileEdit{stockFile: box},
			sees:  []string{ran + ", which changed too, and can meet what changed in " + stockFile + " (Box)" + names + "Box" + more},
			apart: []string{reads + ", which changed too, and can meet what changed in " + stockFile + " (Box)" + names + "Box" + more},
		},
		{
			name: "its own, beside a helper that reads the descriptor of the file before it", desk: shelf, see: "deskv1.Shelf", tests: strings.ReplaceAll(helper, "desk", "billing"),
			changed: map[string]fileEdit{billingFile: {billingProto, billingProto + "// None.\n"}},
			sees:    []string{ran + ", which changed in Shelf, and can meet that" + names + "Shelf" + more},
			apart:   []string{"a test file of its package reads the descriptor of " + billingFile + ", which changed too, and can meet what changed in " + deskFile + " (Shelf)" + names + "Shelf" + more},
		},
		{name: "comments in both", desk: deskEdit("// Place places one.", comment), see: "stockv1.Box", changed: map[string]fileEdit{stockFile: {stock, stock + "// None.\n"}}},
		{name: "all of its own", desk: deskEdit("package desk.v1;", "package desk.v2;"), see: "stockv1.Box", changed: map[string]fileEdit{stockFile: box}, sees: []string{"executed gen/desk/v1/desk.pb.go Rest.ProtoReflect, generated from " + deskFile + ", which changed"}},
		// As ever: nothing that it executed was generated from the file.
		{name: "the other alone", see: "stockv1.Box", changed: map[string]fileEdit{stockFile: box}},
	} {
		more := map[string]string{seeFile: sees(c.see)}
		if c.tests != "" {
			more["e2e/a/a_test.go"] = c.tests
		}
		_, _, plan := deskCase{desk: c.desk, more: more, changed: c.changed}.plan(t)
		says := map[string][]string{}
		for _, pick := range plan.Picks {
			for _, at := range pick.All {
				says[pick.Name] = append(says[pick.Name], plan.PickReasons[at])
			}
		}
		if !slices.Equal(says["TestSees"], c.sees) || !slices.Equal(says["TestApart"], c.apart) {
			t.Errorf("%s: TestSees is picked for %q, want %q, and TestApart for %q, want %q", c.name, says["TestSees"], c.sees, says["TestApart"], c.apart)
		}
		for file := range c.changed {
			if met := strings.Contains(strings.Join(c.sees, ""), "what changed in "+file); slices.Contains(plan.Unreached, file) == met {
				t.Errorf("%s: %s reaches a test: %t, and the plan leaves %q unreached", c.name, file, met, plan.Unreached)
			}
		}
	}
}

// What a record holds beside the code can show that a test met what changed.
func TestARecordThatMayHoldWhatChangedKeepsItsTest(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, opened, lost, executed string
		how                          string
	}{
		{name: "nothing"},
		{name: "a file of the tree", opened: seeFile},
		{name: "a go.mod, as the go command does", opened: "e2e/go.mod", how: "as the go command does"},
		{name: "a directory of generated code", opened: deskGen + "/", how: "where code generated from " + deskFile + " stands"},
		{name: "a file of no tree", opened: "gen/docs/desk.json", how: "which the tree does not hold and may be generated"},
		{name: "a function of the generated code that went", lost: deskGen, how: "executed a function of " + deskGen + " that the tree no longer has under that name"},
		{name: "one of a package under it", lost: deskGen + "/deskv1connect", how: "executed a function of " + deskGen + "/deskv1connect that the tree no longer has"},
		{name: "one of another package", lost: "libs/names"},
		{name: "code of a generator nobody knows", executed: "gen/docs/docs.go#Page.Text", how: "generated code the tree does not hold, which may list what a descriptor holds"},
	} {
		_, reasons, _ := deskCase{desk: shelf, change: func(in *testimpact.Input) {
			at := slices.IndexFunc(in.Map.Tests, func(test testimpact.Test) bool { return test.Name == "TestIdle" })
			test := &in.Map.Tests[at]
			if c.opened != "" {
				test.Read = []string{c.opened}
			}
			if c.lost != "" {
				test.Lost = []string{c.lost}
			}
			if c.executed != "" {
				in.Map.Funcs = append(in.Map.Funcs, c.executed)
				test.Executed = append(test.Executed, len(in.Map.Funcs)-1)
			}
		}}.plan(t)
		if reason := reasons["e2e/a TestIdle"]; (reason != "") != (c.how != "") || !strings.Contains(reason, c.how) {
			t.Errorf("%s: picked for %q, want %q", c.name, reason, c.how)
		}
	}
}

// Code that landed since the map's commit was executed by no recording: where
// it can meet what changed, no record says which test does, at the level that
// trusts a record older than its code too.
func TestCodeThatLandedAndCanMeetWhatChangedKeepsEveryTest(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, desk, landed string
		why                string
	}{
		{"it lists the messages", response, seeing("file.Messages().Get(0)"), "asks more than its name of what it is led to (Messages)"},
		{"it names the type of what changed", response, seeing("fmt.Sprint(deskv1.PlaceResponse{})"), "names PlaceResponse, which changed or holds what did"},
		{"it names the type of what holds it", card, seeing("fmt.Sprint(deskv1.Order{})"), "names Order, which changed or holds what did"},
		{"it names the type of an enum", renumbered, seeing("var way deskv1.Way; fmt.Sprint(way)"), "names Way, which changed or holds what did"},
		{"it names a value that has another number", renumbered, seeing("fmt.Sprint(deskv1.Way_WAY_SEA)"), "names Way_WAY_SEA of the generated code, which may stand for something else now"},
		{"it names one that has the same", renumbered, seeing("fmt.Sprint(deskv1.Way_WAY_UNSPECIFIED)"), ""},
		{"it names the type of another message", response, seeing("fmt.Sprint(deskv1.PlaceRequest{})"), ""},
		{"it calls an rpc that returns it", response, seeing("client.Place(ctx, nil)"), "names Place, an rpc that takes or returns what changed"},
		{"it does no more than that", response, "package see\n\nfunc See() { client.Place(ctx, nil) }\n", "names Place, an rpc that takes or returns what changed"},
		{"it does nothing of the kind", response, seeing("fmt.Sprint(1)"), ""},
		{"it does not parse", response, "package see\n\nfunc See() { file.Messages()\n", seeFile + ", which landed since the map's commit, does not parse"},
	} {
		got, reasons, _ := deskCase{desk: c.desk, levels: testimpact.Levels{Stale: "came"}, landed: map[string]fileEdit{seeFile: {"package see\n\nfunc See() {}\n", c.landed}}}.plan(t)
		picked := slices.Contains(got, "TestIdle")
		if picked != (c.why != "") || !strings.Contains(reasons["e2e/a TestIdle"], c.why) {
			t.Errorf("%s: TestIdle is picked = %v for %q, want %q", c.name, picked, reasons["e2e/a TestIdle"], c.why)
		}
	}
}

// What landed may import a package that its own did not at the map's commit, and
// use a descriptor that one keeps.
func TestCodeThatLandedCanMeetWhatChangedThroughAPackageItImportsNow(t *testing.T) {
	t.Parallel()
	const reflects = "\"google.golang.org/protobuf/reflect/protoreflect\"\n"
	for _, c := range []struct{ name, desk, landed, why string }{
		{"a value of an enum that has another number", renumbered, "package see\n\nimport (\n\t\"fmt\"\n\n\tdeskv1 \"example.com/repo/gen/desk/v1\"\n)\n\nfunc See() { fmt.Sprint(deskv1.Way_WAY_SEA) }\n", "names Way_WAY_SEA of the generated code"},
		{"a variable of it", shelf, "package see\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/repo/libs/names\"\n)\n\nfunc See() { fmt.Sprint(names.Schema) }\n", "hands a descriptor to fmt"},
		{"a field of a type of it", shelf, "package see\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/repo/libs/names\"\n)\n\nfunc See(one names.Page) { fmt.Sprint(one.Of) }\n", "hands a descriptor to fmt"},
		{"a name it keeps to itself", shelf, "package see\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/repo/libs/names\"\n)\n\nfunc See(one names.Page) { fmt.Sprint(one.text) }\n", ""},
	} {
		_, reasons, _ := deskCase{desk: c.desk, levels: testimpact.Levels{Stale: "came"}, landed: map[string]fileEdit{seeFile: {"package see\n\nfunc See() {}\n", c.landed}}, more: map[string]string{
			"libs/names/names.go": "package names\n\nimport " + reflects + "\nvar Schema protoreflect.FileDescriptor\n\ntype Page struct{ Of, text protoreflect.FileDescriptor }\n",
		}, change: func(in *testimpact.Input) {
			in.Map.Packages["libs/see"], in.Map.Packages["e2e/a"] = testimpact.Package{}, testimpact.Package{Imports: []string{"libs/see"}}
		}}.plan(t)
		if reason := reasons["e2e/a TestIdle"]; (reason != "") != (c.why != "") || !strings.Contains(reason, c.why) {
			t.Errorf("%s: TestIdle is picked for %q, want %q", c.name, reason, c.why)
		}
	}
}

// A proto file in the planned module whose change reaches nobody is no test
// data of the package above it, which is what a file nobody opened there is.
func TestAProtoFileInTheModuleReachesNobodyByItsPlace(t *testing.T) {
	t.Parallel()
	const inside = "e2e/a/api/api.proto"
	text := "syntax = \"proto3\";\npackage api.v1;\noption go_package = \"example.com/repo/gen/api/v1;apiv1\";\nmessage Call {}\nmessage Free {}\n"
	for _, c := range []struct {
		name, executed string
		want           []string
	}{
		{"a test executed code generated from it", "gen/api/v1/api.pb.go#Call.ProtoReflect", nil},
		{"none did, and no rule says who uses it", "", slices.Sorted(maps.Keys(deskTests))},
	} {
		got, reasons, _ := deskCase{changed: map[string]fileEdit{inside: {text, edited(text, "message Free {}", "message Free { string id = 1; }")}}, change: func(in *testimpact.Input) {
			in.Config.Generated.Proto.Root = ""
			if c.executed != "" {
				in.Map.Funcs = append(in.Map.Funcs, c.executed)
				in.Map.Tests[0].Executed = append(in.Map.Tests[0].Executed, len(in.Map.Funcs)-1)
			}
		}}.plan(t)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: picked %q, want %q (reasons %q)", c.name, got, c.want, reasons)
		}
	}
}
