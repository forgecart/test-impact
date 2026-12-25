// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package protofile_test

import (
	"strings"
	"testing"

	"github.com/forgecart/test-impact/internal/protofile"
)

// Only what stands within a message or an enum may differ where the Go code
// generated from a file surely imports what it did.
func TestTheGeneratedCodeKeepsItsImportsWhereOnlyMessagesDiffer(t *testing.T) {
	t.Parallel()
	const enums = "syntax = \"proto3\";\nenum Status { STATUS_UNSPECIFIED = 0; }\n"
	edit := func(old, updated string) string {
		if strings.Count(ordersFile, old) != 1 {
			t.Fatalf("the file does not hold %q once", old)
		}
		return strings.Replace(ordersFile, old, updated, 1)
	}
	for _, c := range []struct {
		name, old, updated string
		keeps              bool
	}{
		{"nothing", ordersFile, ordersFile, true},
		{"a comment", ordersFile, edit("// Orders takes orders.\n", ""), true},
		{"a field that came", ordersFile, edit("reserved 9;", "reserved 9; string note = 4;"), true},
		{"a message that came", ordersFile, ordersFile + "message Part {}\n", true},
		{"a value of an enum", ordersFile, edit("STATUS_OPEN = 1;", "STATUS_OPEN = 1; STATUS_SHUT = 2;"), true},
		{"a default that is a number", ordersFile, edit("string id = 1;", "optional float id = 1 [default = 1.5];"), true},

		{"an import that came", ordersFile, edit("import \"money/v1/money.proto\";", "import \"money/v1/money.proto\";\nimport \"rates.proto\";"), false},
		{"an import that went", ordersFile, edit("import \"money/v1/money.proto\";", ""), false},
		{"another go_package", ordersFile, edit("gen/orders/v1;ordersv1", "gen/orders/v2;ordersv2"), false},
		{"another edition", ordersFile, edit("syntax = \"proto3\";", "edition = \"2024\";"), false},
		{"an rpc that came", ordersFile, edit("rpc Place(", "rpc List(PlaceRequest) returns (PlaceResponse);\n  rpc Place("), false},
		{"an rpc that takes another message", ordersFile, edit("rpc Place(PlaceRequest)", "rpc Place(money.v1.Money)"), false},
		{"an extension that came", ordersFile, ordersFile + "extend PlaceRequest { string more = 100; }\n", false},
		{"an extension within a message", ordersFile, edit("message PlaceResponse {}", "message PlaceResponse { extend PlaceRequest { string more = 100; } }"), false},
		{"a default that is none", ordersFile, edit("string id = 1;", "optional float id = 1 [default = -inf];"), false},
		{"a message for which other code is chosen", ordersFile, edit("message PlaceResponse {}", "message PlaceResponse { option features.(pb.go).api_level = API_OPAQUE; }"), false},
		{"the first message", enums, enums + "message Part {}\n", false},
		{"the last message", enums + "message Part {}\n", enums, false},
		{"no message at all", enums, enums + "enum Kind { KIND_UNSPECIFIED = 0; }\n", false},
	} {
		was, had := protofile.Parse([]byte(c.old))
		is, has := protofile.Parse([]byte(c.updated))
		if !had || !has {
			t.Fatalf("%s: the file cannot be read", c.name)
		}
		if keeps := protofile.KeepsImports(was, is); keeps != c.keeps {
			t.Errorf("%s: the imports stay: %v, want %v", c.name, keeps, c.keeps)
		}
	}
	for text, public := range map[string]bool{"import public \"rates.proto\";": true, "import \"public.proto\";": false, "import weak \"rates.proto\";": false} {
		if f, ok := protofile.Parse([]byte(text)); !ok || f.Public() != public {
			t.Errorf("%s hands on what the other file declares: %v, want %v", text, f.Public(), public)
		}
	}
}
