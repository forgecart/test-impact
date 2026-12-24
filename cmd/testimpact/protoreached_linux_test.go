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

func FileOf(raw string) FileDescriptor { return FileDescriptor{raw} }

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
