// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package protofile_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact/internal/protofile"
)

// ordersFile is the version of a file the cases of this file change.
const ordersFile = `syntax = "proto3";
package orders.v1;
import "money/v1/money.proto";
option go_package = "example.com/repo/gen/orders/v1;ordersv1";

// Orders takes orders.
service Orders {
  option deprecated = false;
  rpc Place(PlaceRequest) returns (PlaceResponse);
  rpc Cancel(CancelRequest) returns (CancelResponse) { option idempotency_level = IDEMPOTENT; }
}

message PlaceRequest {
  reserved 9;
  string sku = 1;
  bool has_stock = 7;
  oneof price { money.v1.Money money = 2; string code = 3; }
  message Line { string sku = 1; }
  enum Way { WAY_UNSPECIFIED = 0; }
}
message PlaceResponse {}
message CancelRequest { string id = 1; }
message CancelResponse {}
enum Status { STATUS_UNSPECIFIED = 0; STATUS_OPEN = 1; }
`

func TestWhatCameToAProtoFileIsToldFromEveryOtherChange(t *testing.T) {
	t.Parallel()
	edit := func(pairs ...string) string {
		out := ordersFile
		for i := 0; i < len(pairs); i += 2 {
			if strings.Count(out, pairs[i]) != 1 {
				t.Fatalf("the file does not hold %q once", pairs[i])
			}
			out = strings.Replace(out, pairs[i], pairs[i+1], 1)
		}
		return out
	}
	cases := []struct {
		name, updated string
		want          string // the additions, or why there is more
	}{
		{"nothing", ordersFile, ""},
		{"comments and spacing", strings.ReplaceAll(edit("// Orders takes orders.", "/* Orders. */"), "  ", "\t"), ""},
		{
			"an rpc with its messages",
			edit("rpc Cancel(", "rpc Track(TrackRequest) returns (stream TrackResponse) { option idempotency_level = NO_SIDE_EFFECTS; }\n  rpc Cancel(") +
				"message TrackRequest { string id = 1; }\nmessage TrackResponse {}\n",
			"rpc Orders.Track, message TrackRequest, message TrackResponse",
		},
		{"an rpc at the end of its service", edit("IDEMPOTENT; }\n", "IDEMPOTENT; }\n  rpc Track(PlaceRequest) returns (PlaceResponse);\n"), "rpc Orders.Track"},
		{"a service", ordersFile + "service Refunds { rpc Pay(PlaceRequest) returns (PlaceResponse); }\n", "service Refunds"},
		{"an enum before the others", edit("enum Status", "enum Kind { KIND_UNSPECIFIED = 0; }\nenum Status"), "enum Kind"},
		{
			"fields of every form",
			edit("reserved 9;", "reserved 9; optional string note = 4; repeated .money.v1.Money more = 5; map<string, int32> line_counts = 6;"),
			"field PlaceRequest.note, field PlaceRequest.more, field PlaceRequest.line_counts, message PlaceRequest.LineCountsEntry",
		},
		{"a field of a message within one", edit("message Line { string sku = 1; }", "message Line { string sku = 1; int64 many = 2; }"), "field PlaceRequest.Line.many"},
		{"a message and an enum within one", edit("reserved 9;", "message Part {} enum Kind { KIND_UNSPECIFIED = 0; } reserved 9;"), "message PlaceRequest.Part, enum PlaceRequest.Kind"},
		{"an enum named as a field of no oneof", edit("reserved 9;", "enum Sku { SKU_UNSPECIFIED = 0; } reserved 9;"), "enum PlaceRequest.Sku"},

		{"an rpc that went", edit("  rpc Place(PlaceRequest) returns (PlaceResponse);\n", ""), `"rpc Place ( PlaceRequest" went, moved or changed`},
		{"an rpc whose request changed", edit("rpc Place(PlaceRequest)", "rpc Place(CancelRequest)"), `"rpc Place ( PlaceRequest" went, moved or changed`},
		{"an rpc whose option changed", edit("= IDEMPOTENT;", "= NO_SIDE_EFFECTS;"), `"rpc Cancel ( CancelRequest" went, moved or changed`},
		{"two rpcs that changed places", edit("  rpc Place(PlaceRequest) returns (PlaceResponse);\n", "", "IDEMPOTENT; }\n", "IDEMPOTENT; }\n  rpc Place(PlaceRequest) returns (PlaceResponse);\n"), `"rpc Cancel ( CancelRequest" went, moved or changed`},
		{"a field's number", edit("string id = 1;", "string id = 2;"), `"string id = 1" went, moved or changed`},
		{"a field's type", edit("string id = 1;", "bytes id = 1;"), `"string id = 1" went, moved or changed`},
		{"a field's name", edit("string id = 1;", "string key = 1;"), `"string id = 1" went, moved or changed`},
		{"a field of a oneof", edit("string code = 3;", "string code = 3; string token = 4;"), `"oneof price" came or changed`},
		{"a oneof", edit("reserved 9;", "reserved 9; oneof more { string note = 4; }"), `"oneof more" came or changed`},
		{"a value of an enum", edit("STATUS_OPEN = 1;", "STATUS_OPEN = 1; STATUS_SHUT = 2;"), `"enum Status" went, moved or changed`},
		{"a reserved number", edit("reserved 9;", "reserved 9; reserved 10;"), `"reserved 10" came or changed`},
		{"a required field", edit("reserved 9;", "reserved 9; required string note = 4;"), `"required string note =" came or changed`},
		{"a field with an option", edit("reserved 9;", "reserved 9; string note = 4 [(rules.v1.needed) = true];"), `"string note = 4" came or changed`},
		{"a field one of whose methods is named as another", edit("reserved 9;", "reserved 9; int32 stock = 4;"), "the field stock came beside has_stock, which the generated code may name otherwise by now"},
		{"a field with the Go name of a oneof", edit("reserved 9;", "reserved 9; string Price = 4;"), "the field Price came beside price, which the generated code may name otherwise by now"},
		{"a message named as a field of a oneof", edit("reserved 9;", "reserved 9; message Code {}"), "the message Code came beside code, which the generated code may name otherwise by now"},
		{"a field named as a method of another, in a message within one", edit("message Line { string sku = 1; }", "message Line { string sku = 1; string get_sku = 2; }"), "the field get_sku came beside sku, which the generated code may name otherwise by now"},
		{"a message's name", edit("message CancelResponse {}", "message CancelAnswer {}"), `"message CancelResponse" went, moved or changed`},
		{"a group", edit("reserved 9;", "reserved 9; optional group Part = 4 { string note = 5; }"), `"optional group Part =" came or changed`},
		{"an option of a message", edit("reserved 9;", "reserved 9; option deprecated = true;"), `"option deprecated = true" came or changed`},
		{"an option of a service", edit("option deprecated = false;", "option deprecated = false; option (x) = 1;"), `"option ( x )" came or changed`},
		{"an import", edit("package orders.v1;", "package orders.v1;\nimport \"tax/v1/tax.proto\";"), `"import "tax/v1/tax.proto"" came or changed`},
		{"an option of the file", ordersFile + "option java_package = \"a\";\n", `"option java_package = "a"" came or changed`},
		{"an extension", ordersFile + "extend google.protobuf.FieldOptions { bool secret = 51101; }\n", `"extend google . protobuf" came or changed`},
		{"the syntax", edit("proto3", "proto2"), `"syntax = "proto2"" came or changed`},
		{"the go_package", edit(";ordersv1", ";orders"), `"option go_package = "example.com/repo/gen/orders/v1;orders"" came or changed`},
		{"the package", edit("package orders.v1;", "package orders.v2;"), `"package orders . v2" came or changed`},
		{"a message that went", edit("message CancelResponse {}\n", ""), `"message CancelResponse" went, moved or changed`},
		{"a message that became an enum", edit("message PlaceResponse {}", "enum PlaceResponse { PLACE_RESPONSE_UNSPECIFIED = 0; }"), `"message PlaceResponse" went, moved or changed`},
	}
	for _, method := range []string{"get", "set", "has", "clear", "which"} {
		cases = append(cases, struct{ name, updated, want string }{
			"a field named as a method of another: " + method,
			edit("reserved 9;", "reserved 9; string "+method+"_sku = 4;"),
			"the field " + method + "_sku came beside sku, which the generated code may name otherwise by now",
		})
	}
	for _, c := range cases {
		added, why := protofile.Added(parse(t, ordersFile), parse(t, c.updated))
		var names []string
		for _, a := range added {
			names = append(names, a.Kind+" "+strings.Join(append(a.In, a.Name), "."))
		}
		if got := strings.Join(names, ", ") + why; got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if why != "" && added != nil {
			t.Errorf("%s: additions %q beside a reason for more", c.name, names)
		}
	}
	for _, name := range []string{"_sku", "get_x_sku"} {
		const old = `syntax = "proto3"; message A { string x_sku = 1; }`
		if added, why := protofile.Added(parse(t, old), parse(t, strings.Replace(old, "{ ", "{ string "+name+" = 2; ", 1))); added != nil || !strings.Contains(why, "the field "+name+" came beside x_sku") {
			t.Errorf("a field %s beside x_sku: %v, %q", name, added, why)
		}
	}
	const required = `edition = "2023"; option features.field_presence = LEGACY_REQUIRED; message A { string x = 1; }`
	if added, why := protofile.Added(parse(t, required), parse(t, strings.Replace(required, "x = 1;", "x = 1; string y = 2;", 1))); added != nil || !strings.Contains(why, "LEGACY_REQUIRED") {
		t.Errorf("a field of a file whose fields are required: %v, %q", added, why)
	}
}

func parse(t *testing.T, src string) protofile.File {
	t.Helper()
	file, ok := protofile.Parse([]byte(src))
	if !ok {
		t.Fatalf("the file was not read:\n%s", src)
	}
	return file
}

func TestAProtoFileMentionsTheWordsOfItsStatements(t *testing.T) {
	t.Parallel()
	file, ok := protofile.Parse([]byte(ordersFile))
	if !ok {
		t.Fatal("the file was not read")
	}
	for name, want := range map[string]bool{"Money": true, "Way": true, "Place": true, "sku": true, "Track": false, "takes": false, "Ord": false} {
		if got := file.Mentions(name); got != want {
			t.Errorf("Mentions(%q) = %v, want %v", name, got, want)
		}
	}
}

// What came is told by the names alone, whatever else changed.
func TestWhatCameToAProtoFileIsToldBesideEveryOtherChange(t *testing.T) {
	t.Parallel()
	edit := func(old, updated string) string {
		if strings.Count(ordersFile, old) != 1 {
			t.Fatalf("the file does not hold %q once", old)
		}
		return strings.Replace(ordersFile, old, updated, 1)
	}
	for _, c := range []struct{ name, updated, want string }{
		{"nothing", ordersFile, ""},
		{"an rpc beside an import", edit("import \"money/v1/money.proto\";", "import \"money/v1/money.proto\"; import \"tax/v1/tax.proto\";") + "service More { rpc A(B) returns (B); }", "service More"},
		{"an rpc, and one that changed", edit("rpc Place(PlaceRequest)", "rpc Track(PlaceRequest) returns (PlaceResponse);\n  rpc Place(CancelRequest)"), "rpc Orders.Track"},
		{"a field with an option", edit("reserved 9;", "string note = 4 [(rules.v1.needed) = true];"), "field PlaceRequest.note"},
		{"a required field", edit("reserved 9;", "required string note = 4;"), "field PlaceRequest.note"},
		{"a field of a oneof", edit("string code = 3;", "string code = 3; string token = 4;"), "field PlaceRequest.token"},
		{"a oneof", edit("reserved 9;", "oneof more { string note = 4; }"), "field PlaceRequest.note"},
		{"a field of a message within one, that moved", edit("message Line { string sku = 1; }", "message Line { int64 many = 2; string sku = 1; }"), "field PlaceRequest.Line.many"},
		{"a map", edit("reserved 9;", "map<string, int32> counts = 4;"), "field PlaceRequest.counts, message PlaceRequest.CountsEntry"},
		{"a message with a new name", edit("message CancelResponse {}", "message CancelAnswer {}"), "message CancelAnswer"},
		{"a message that became an enum", edit("message PlaceResponse {}", "enum PlaceResponse { NONE = 0; }"), "enum PlaceResponse"},
		{"a message other files may name", ordersFile + "export message Shown {}", "message Shown"},
		{"a message that others may name by now", edit("message CancelResponse {}", "export message CancelResponse {}"), ""},
		{"what is no declaration", edit("reserved 9;", "reserved 9, 10; option deprecated = true; extensions 100 to 200;") + "extend google.protobuf.FieldOptions { bool secret = 51101; } option java_package = \"a\";", ""},
		{"a value of an enum", edit("STATUS_OPEN = 1;", "STATUS_OPEN = 1; STATUS_SHUT = 2;"), ""},
		{"a declaration that went", edit("message CancelResponse {}\n", ""), ""},
	} {
		if got := named(protofile.Came(parse(t, ordersFile), parse(t, c.updated))); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	const want = "service Orders, message PlaceRequest, message PlaceResponse, message CancelRequest, message CancelResponse, enum Status"
	if got := named(protofile.Came(protofile.File{}, parse(t, ordersFile))); got != want {
		t.Errorf("a new file: %q, want %q", got, want)
	}
	if added, why := protofile.Added(parse(t, ordersFile), parse(t, ordersFile+"export message Shown {}")); added != nil || why != `"export message Shown" came or changed` {
		t.Errorf("a message other files may name is no addition alone: %v, %q", added, why)
	}
}

// named are declarations by their kinds and names.
func named(came []protofile.Addition) string {
	var names []string
	for _, a := range came {
		names = append(names, a.Kind+" "+strings.Join(append(slices.Clone(a.In), a.Name), "."))
	}
	return strings.Join(names, ", ")
}
