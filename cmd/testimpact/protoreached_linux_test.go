// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"fmt"
	"maps"
	"strings"
	"testing"
)

// deskMessage is a message of the proto file of the test below, and its
// fields, each "<name> <number>".
type deskMessage struct {
	name   string
	fields []string
}

// deskFiles are the proto file of some messages and the Go code generated
// from it, which git ignores. The code has the form that protobuf's generator
// gives it: a type for each message, whose methods read its descriptor, and the
// raw descriptor of the whole file, which a variable is made of as the process
// starts. An rpc takes and returns the messages named after it.
func deskFiles(comment string, rpcs []string, messages ...deskMessage) map[string]string {
	proto := "syntax = \"proto3\";\npackage desk.v1;\noption go_package = \"" + fixturePrefix + "libs/gen/desk/v1;deskv1\";\n// " + comment + "\nservice DeskService {\n"
	raw := ""
	for _, rpc := range rpcs {
		proto += fmt.Sprintf("  rpc %s(%sRequest) returns (%sResponse);\n", rpc, rpc, rpc)
		raw += fmt.Sprintf("rpc %s %sRequest %sResponse\n", rpc, rpc, rpc)
	}
	proto += "}\n"
	code := ""
	for _, m := range messages {
		proto += "message " + m.name + " {\n"
		raw += "message " + m.name + " " + strings.Join(m.fields, ", ") + "\n"
		code += "type " + m.name + " struct{ Values map[string]string }\n\nfunc (x *" + m.name + ") ProtoReflect() protoreflect.Message {\n\treturn protoreflect.MessageOf(File_desk_v1_desk_proto.Messages().ByName(\"" + m.name + "\"), x.Values)\n}\n\n" +
			"func (x *" + m.name + ") String() string { return x.ProtoReflect().Text() }\n\n"
		for _, field := range m.fields {
			name, number, _ := strings.Cut(field, " ")
			proto += "  string " + name + " = " + number + ";\n"
		}
		proto += "}\n"
	}
	return map[string]string{
		"proto/desk/v1/desk.proto": proto,
		"libs/gen/desk/v1/desk.pb.go": "// Code generated. DO NOT EDIT.\n\n// " + comment + "\npackage deskv1\n\nimport \"google.golang.org/protobuf/reflect/protoreflect\"\n\n" + code +
			"var File_desk_v1_desk_proto protoreflect.FileDescriptor\n\nconst file_desk_v1_desk_proto_rawDesc = `" + raw + "`\n\nfunc init() { file_desk_v1_desk_proto_init() }\n\nfunc file_desk_v1_desk_proto_init() {\n\tFile_desk_v1_desk_proto = protoreflect.FileOf(file_desk_v1_desk_proto_rawDesc)\n}\n",
	}
}

// protobufModule stands in for protobuf's module: descriptors that are read
// from the raw one, and the text of a message.
var protobufModule = map[string]string{
	"protobuf/go.mod": "module google.golang.org/protobuf\n\ngo 1.27\n",
	"protobuf/reflect/protoreflect/protoreflect.go": `package protoreflect

import (
	"slices"
	"strings"
)

type Name string

type FullName string

type FileDescriptor struct{ raw string }

// Files are the ones that generated code has made.
var Files []FileDescriptor

func FileOf(raw string) FileDescriptor {
	Files = append(Files, FileDescriptor{raw})
	return FileDescriptor{raw}
}

type MessageDescriptors struct{ all []MessageDescriptor }

type MessageDescriptor struct{ name, fields string }

type MethodDescriptor struct {
	of   FileDescriptor
	line []string
}

func (d FileDescriptor) Messages() (list MessageDescriptors) {
	for line := range strings.Lines(d.raw) {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "message "); ok {
			name, fields, _ := strings.Cut(rest, " ")
			list.all = append(list.all, MessageDescriptor{name, fields})
		}
	}
	return list
}

func (d FileDescriptor) Methods() (all []MethodDescriptor) {
	for line := range strings.Lines(d.raw) {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "rpc "); ok {
			all = append(all, MethodDescriptor{d, strings.Fields(rest)})
		}
	}
	return all
}

func (l MessageDescriptors) Len() int { return len(l.all) }

func (l MessageDescriptors) Get(i int) MessageDescriptor { return l.all[i] }

func (l MessageDescriptors) ByName(name Name) MessageDescriptor {
	return l.all[slices.IndexFunc(l.all, func(d MessageDescriptor) bool { return d.name == string(name) })]
}

func (d MessageDescriptor) FullName() FullName { return FullName("desk.v1." + d.name) }

func (d MessageDescriptor) Fields() string { return d.fields }

func (d MethodDescriptor) Name() Name { return Name(d.line[0]) }

func (d MethodDescriptor) Input() MessageDescriptor { return d.of.Messages().ByName(Name(d.line[1])) }

func (d MethodDescriptor) Output() MessageDescriptor { return d.of.Messages().ByName(Name(d.line[2])) }

// Message is a message, whose text names each value by its field's number.
type Message struct {
	of     MessageDescriptor
	values map[string]string
}

func MessageOf(of MessageDescriptor, values map[string]string) Message { return Message{of, values} }

func (m Message) Text() string {
	var out []string
	for _, field := range strings.Split(m.of.fields, ", ") {
		name, number, _ := strings.Cut(field, " ")
		if value, ok := m.values[name]; ok {
			out = append(out, number+":"+value)
		}
	}
	return strings.Join(out, " ")
}
`,
}

// A test may meet what a proto file declares and execute none of the code that is
// generated from it: by the registry, by the variable of the file's descriptor, by
// a file that a build wrote, by a program that it has the go command build, or by a
// type written by hand that serves the file's service. A change of the file breaks
// these too, and they are picked.
func TestAChangedProtoFilePicksTheTestsThatExecutedNoneOfItsCode(t *testing.T) {
	t.Parallel()
	const gen = fixturePrefix + "libs/gen/desk/v1"
	files := reachedModule("generated:\n  dirs: [gen]\n  proto: {root: proto}\n")
	maps.Copy(files, protobufModule)
	maps.Copy(files, map[string]string{
		".gitignore":  "gen/\n",
		"libs/go.mod": files["libs/go.mod"] + "\nrequire google.golang.org/protobuf v1.36.0\n\nreplace google.golang.org/protobuf => ../protobuf\n",
		"protobuf/reflect/protoregistry/protoregistry.go": `package protoregistry

import "google.golang.org/protobuf/reflect/protoreflect"

type Files struct{}

var GlobalFiles Files

func (Files) RangeFiles(yield func(protoreflect.FileDescriptor) bool) {
	for _, file := range protoreflect.Files {
		if !yield(file) {
			return
		}
	}
}
`,
		"libs/site/site.go": `package site

import (
	"strings"

	deskv1 "` + gen + `"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

func Title() string { return "the desk" }

func Calls() (names []string) {
	protoregistry.GlobalFiles.RangeFiles(func(file protoreflect.FileDescriptor) bool {
		for _, method := range file.Methods() {
			names = append(names, string(method.Name()))
		}
		return true
	})
	return names
}

func Page() string {
	var page []string
	messages := deskv1.File_desk_v1_desk_proto.Messages()
	for i := range messages.Len() {
		page = append(page, messages.Get(i).Fields())
	}
	return strings.Join(page, "; ")
}
`,
		"libs/calls/main.go": "package main\n\nimport (\n\t\"fmt\"\n\n\tdeskv1 \"" + gen + "\"\n)\n\nfunc main() { fmt.Println(len(deskv1.File_desk_v1_desk_proto.Methods())) }\n",
		"libs/site/site_test.go": `package site

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func same(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestTitle(t *testing.T) { same(t, Title(), "the desk") }

func TestCalls(t *testing.T) { same(t, strings.Join(Calls(), " "), "Place") }

func TestPage(t *testing.T) { same(t, Page(), "sku 1; id 1") }

func TestPublished(t *testing.T) {
	calls, err := os.ReadFile("../gen/api.txt")
	if err != nil {
		t.Fatal(err)
	}
	same(t, string(calls), "Takes orders. Place")
}

func TestListed(t *testing.T) {
	files, err := os.ReadDir("../gen/desk/v1")
	if err != nil || len(files) != 2 {
		t.Fatal(files, err)
	}
}

func TestProgram(t *testing.T) {
	calls, err := exec.Command("go", "run", "` + fixturePrefix + `libs/calls").CombinedOutput()
	if err != nil {
		t.Fatal(string(calls), err)
	}
	same(t, string(calls), "1\n")
}
`,
		"libs/till/till.go": "package till\n\nfunc Sell() int { return 1 }\n",
		"libs/till/till_test.go": `package till

import (
	"testing"

	deskv1 "` + gen + `"
	"` + gen + `/deskv1connect"
)

type desk struct{}

func (desk) Place(*deskv1.PlaceRequest) *deskv1.PlaceResponse { return nil }

var _ deskv1connect.DeskServiceHandler = desk{}

func TestSell(t *testing.T) {
	if Sell() != 1 {
		t.Fatal(Sell())
	}
}
`,
	})
	// generated is the proto file with what a build makes of it: the code of its
	// messages, the interface of its service, and the names of its rpcs.
	generated := func(comment string, rpcs []string, messages ...deskMessage) map[string]string {
		out := deskFiles(comment, rpcs, messages...)
		served := "package deskv1connect\n\nimport deskv1 \"" + gen + "\"\n\ntype DeskServiceHandler interface {\n"
		for _, rpc := range rpcs {
			served += fmt.Sprintf("\t%s(*deskv1.%sRequest) *deskv1.%sResponse\n", rpc, rpc, rpc)
		}
		out["libs/gen/desk/v1/deskv1connect/desk.connect.go"] = served + "}\n"
		out["libs/gen/api.txt"] = comment + " " + strings.Join(rpcs, " ")
		return out
	}
	place, placed := deskMessage{"PlaceRequest", []string{"sku 1"}}, deskMessage{"PlaceResponse", []string{"id 1"}}
	maps.Copy(files, generated("Takes orders.", []string{"Place"}, place, placed))
	w := newRealWorkspace(t, files)
	base := w.git("rev-parse", "HEAD")
	recorded, before := w.record(), w.results()
	if before["libs/till TestSell"] != "pass" {
		t.Fatalf("the tests end as %q before any change", before)
	}
	w.holds("a comment", generated("Takes an order.", []string{"Place"}, place, placed), before, recorded, base,
		[]string{"libs/site TestPublished"}, []string{"libs/site TestProgram", "libs/site TestPublished"})
	w.holds("a field that came", generated("Takes orders.", []string{"Place"}, place, deskMessage{"PlaceResponse", []string{"id 1", "note 2"}}), before, recorded, base,
		[]string{"libs/site TestPage"}, []string{"libs/site TestPage", "libs/site TestProgram", "libs/site TestPublished"})
	// The tests of libs/till are not built with this one, and none of them fails:
	// that one of them is picked shows it.
	came := generated("Takes orders.", []string{"Place", "Cancel"}, place, placed, deskMessage{"CancelRequest", []string{"id 1"}}, deskMessage{"CancelResponse", nil})
	w.holds("an rpc that came", came, before, recorded, base,
		[]string{"libs/site TestCalls", "libs/site TestPage", "libs/site TestProgram", "libs/site TestPublished"},
		// A message came too, for which a generator may write a file.
		[]string{"libs/site TestCalls", "libs/site TestListed", "libs/site TestPage", "libs/site TestProgram", "libs/site TestPublished", "libs/till TestSell"})
	if ended := w.results()["libs/till TestSell"]; ended != "" {
		t.Errorf("beside the code of the rpc that came the test of libs/till ends as %q, want it not built", ended)
	}
}

// A change of one message of a proto file breaks tests that ran its code, or
// that read its descriptor without it. Those are picked, and of the others that
// ran code of the file none is, and none breaks. But one whose record is older
// than the code it runs may have come to the message since, and is picked.
func TestAChangedMessagePicksTheTestsItBreaks(t *testing.T) {
	t.Parallel()
	files := reachedModule("generated:\n  dirs: [gen]\n  proto: {root: proto}\n")
	maps.Copy(files, protobufModule)
	files["libs/go.mod"] += "\nrequire google.golang.org/protobuf v1.36.0\n\nreplace google.golang.org/protobuf => ../protobuf\n"
	files[".gitignore"] = "gen/\n"
	files["libs/desk/desk.go"] = `package desk

import (
	deskv1 "` + fixturePrefix + `libs/gen/desk/v1"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func Shelf() string { return (&deskv1.Shelf{Values: map[string]string{"name": "oak"}}).String() }

func Card() string { return (&deskv1.Card{Values: map[string]string{"number": "7"}}).String() }

func Placed() string { return (&deskv1.PlaceResponse{Values: map[string]string{"id": "1"}}).String() }

// Answers names what each rpc returns, and Answer says what the first does.
func Answers() (names []string) {
	for _, method := range deskv1.File_desk_v1_desk_proto.Methods() {
		names = append(names, nameOf(method.Output()))
	}
	return names
}

func nameOf(message protoreflect.MessageDescriptor) string { return string(message.FullName()) }

func Answer() string { return deskv1.File_desk_v1_desk_proto.Methods()[0].Output().Fields() }

func All() (all []string) {
	messages := deskv1.File_desk_v1_desk_proto.Messages()
	for i := range messages.Len() {
		all = append(all, messages.Get(i).Fields())
	}
	return all
}

func Many() int { return deskv1.File_desk_v1_desk_proto.Messages().Len() }

func Oak() string { return Shelf() }

func Sold() string { return Card() }
`
	files["libs/desk/desk_test.go"] = `package desk

import (
	"strings"
	"testing"

	deskv1 "` + fixturePrefix + `libs/gen/desk/v1"
)

func same(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestShelf(t *testing.T) { same(t, Shelf(), "1:oak") }

func TestCard(t *testing.T) { same(t, Card(), "1:7") }

func TestPlaced(t *testing.T) { same(t, Placed(), "1:1") }

func TestSold(t *testing.T) {
	if sold := Sold(); !strings.HasPrefix(sold, "1:") {
		t.Fatal(sold)
	}
}

// Each of the others makes a card too, and so runs code of the file.

func TestAnswers(t *testing.T) {
	Card()
	if names := Answers(); len(names) != 1 || !strings.HasSuffix(names[0], "Response") {
		t.Fatal(names)
	}
}

func TestAnswer(t *testing.T) { Card(); same(t, Answer(), "id 1") }

func TestAll(t *testing.T) { Card(); same(t, strings.Join(All(), "; "), "sku 1; id 1; name 1; number 1") }

func TestMany(t *testing.T) {
	Card()
	if Many() < 4 {
		t.Fatal(Many())
	}
}

func fieldsOf(name string) string {
	for i := range deskv1.File_desk_v1_desk_proto.Messages().Len() {
		if message := deskv1.File_desk_v1_desk_proto.Messages().Get(i); string(message.FullName()) == name {
			return message.Fields()
		}
	}
	return ""
}

func TestContract(t *testing.T) { Card(); same(t, fieldsOf("desk.v1.Shelf"), "name 1") }

func TestApart(t *testing.T) {}
`
	place, placed, shelf, card := deskMessage{"PlaceRequest", []string{"sku 1"}}, deskMessage{"PlaceResponse", []string{"id 1"}}, deskMessage{"Shelf", []string{"name 1"}}, deskMessage{"Card", []string{"number 1"}}
	maps.Copy(files, deskFiles("Takes orders.", []string{"Place"}, place, placed, shelf, card))
	w := newRealWorkspace(t, files)
	base := w.git("rev-parse", "HEAD")
	recorded, before := w.record(), w.results()
	tests := func(names ...string) (out []string) {
		for _, name := range names {
			out = append(out, "libs/desk "+name)
		}
		return out
	}
	// Each case writes the generated code anew, which a reset leaves.
	for _, c := range []struct {
		name          string
		change        map[string]string
		breaks, picks []string
	}{
		{"a comment", deskFiles("Takes an order.", []string{"Place"}, place, placed, shelf, card), nil, nil},
		{"a field's number", deskFiles("Takes orders.", []string{"Place"}, place, placed, deskMessage{"Shelf", []string{"name 2"}}, card), tests("TestAll", "TestContract", "TestShelf"), tests("TestAll", "TestContract", "TestShelf")},
		{"a field of what an rpc returns", deskFiles("Takes orders.", []string{"Place"}, place, deskMessage{"PlaceResponse", []string{"id 1", "note 2"}}, shelf, card), tests("TestAll", "TestAnswer"), tests("TestAll", "TestAnswer", "TestContract", "TestPlaced")},
		{"a message that came", deskFiles("Takes orders.", []string{"Place"}, place, placed, shelf, card, deskMessage{"Lamp", []string{"watt 1"}}), tests("TestAll"), tests("TestAll", "TestContract", "TestMany")},
		{"a message every test but one makes", deskFiles("Takes orders.", []string{"Place"}, place, placed, shelf, deskMessage{"Card", []string{"number 3"}}), tests("TestAll", "TestCard", "TestSold"), tests("TestAll", "TestAnswer", "TestAnswers", "TestCard", "TestContract", "TestMany", "TestSold")},
	} {
		w.holds(c.name, c.change, before, recorded, base, c.breaks, c.picks)
	}
	// A landing has Sold ask for a shelf, by a function that stood already.
	landed := deskFiles("Takes orders.", []string{"Place"}, place, placed, shelf, card)
	landed["libs/desk/desk.go"] = strings.Replace(files["libs/desk/desk.go"], "Sold() string { return Card() }", "Sold() string { return Oak() }", 1)
	base = w.commit(landed)
	w.holds("a message that a test came to since", deskFiles("Takes orders.", []string{"Place"}, place, placed, deskMessage{"Shelf", []string{"name 2"}}, card), w.results(), recorded, base,
		tests("TestAll", "TestContract", "TestShelf", "TestSold"), tests("TestAll", "TestContract", "TestShelf", "TestSold"))
}
