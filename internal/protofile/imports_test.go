// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package protofile_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/forgecart/test-impact/internal/protofile"
)

// What the Go code generated from a file imports follows from its import lines
// and its services, and only where nothing else differs that decides it.
func TestWhatTheGeneratedCodeImportsFollowsFromTheLinesAndTheServices(t *testing.T) {
	t.Parallel()
	const enums = "syntax = \"proto3\";\nenum Status { STATUS_UNSPECIFIED = 0; }\n"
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
	const (
		line  = "import \"money/v1/money.proto\";"
		same  = "came [], went [], calls false, serves true, own true"
		calls = "came [], went [], calls true, serves true, own true"
		// nothing is what is said where it does not follow.
		nothing = ""
	)
	service := ordersFile[strings.Index(ordersFile, "service Orders"):strings.Index(ordersFile, "message PlaceRequest")]
	for _, c := range []struct{ name, old, updated, want string }{
		{"nothing", ordersFile, ordersFile, same},
		{"a comment", ordersFile, edit("// Orders takes orders.\n", ""), same},
		{"a field that came", ordersFile, edit("reserved 9;", "reserved 9; string note = 4;"), same},
		{"a message that came", ordersFile, ordersFile + "message Part {}\n", same},
		{"a value of an enum", ordersFile, edit("STATUS_OPEN = 1;", "STATUS_OPEN = 1; STATUS_SHUT = 2;"), same},
		{"a default that is a number", ordersFile, edit("string id = 1;", "optional float id = 1 [default = 1.5];"), same},
		{"a file without a service", edit(service, ""), edit(service, "", "reserved 9;", ""), "came [], went [], calls false, serves false, own false"},

		{"a line that came", ordersFile, edit(line, line+"\nimport \"rates.proto\";"), "came [rates.proto], went [], calls false, serves true, own true"},
		{"a line that went", ordersFile, edit(line, ""), "came [], went [money/v1/money.proto], calls false, serves true, own true"},
		{"one for another", ordersFile, edit(line, "import \"money/v2/money.proto\";"), "came [money/v2/money.proto], went [money/v1/money.proto], calls false, serves true, own true"},
		{"lines in another order", edit(line, line+"\nimport \"rates.proto\";"), edit(line, "import \"rates.proto\";\n"+line), same},
		{"an rpc that came", ordersFile, edit("rpc Place(", "rpc List(PlaceRequest) returns (PlaceResponse);\n  rpc Place("), calls},
		{"an rpc that takes another message", ordersFile, edit("rpc Place(PlaceRequest)", "rpc Place(money.v1.Money)"), calls},
		{"an rpc that takes one by its full name", edit(service, "service Orders { rpc Place(.orders.v1.PlaceRequest) returns (money.v1.Money); }\n"), edit(service, "service Orders { rpc Place(money.v1.Money) returns (stream orders.v1.PlaceRequest.Line); }\n"), calls},
		{"no rpc takes or returns one of the file any more", ordersFile, edit(service, "service Orders { rpc Place(money.v1.Money) returns (stream money.v1.PlaceRequest); }\n"), "came [], went [], calls true, serves true, own false"},
		{"the message that the one rpc takes went", edit(service, "service Orders { rpc Drop(Gone) returns (money.v1.Money); }\nmessage Gone {}\n"), edit(service, "service Orders { rpc Drop(Gone) returns (money.v1.Money); }\n"), "came [], went [], calls true, serves true, own false"},

		{"the first service", edit(service, ""), ordersFile, nothing},
		{"the last service", ordersFile, edit(service, ""), nothing},
		{"another go_package", ordersFile, edit("gen/orders/v1;ordersv1", "gen/orders/v2;ordersv2"), nothing},
		{"another edition", ordersFile, edit("syntax = \"proto3\";", "edition = \"2024\";"), nothing},
		{"a line that hands on what it imports", ordersFile, edit(line, line+"\nimport public \"rates.proto\";"), nothing},
		{"one that did so alone", edit(line, "import option \"money/v1/money.proto\";"), ordersFile, nothing},
		{"one for options alone that went", edit(line, line+"\nimport option \"rates.proto\";"), ordersFile, nothing},
		{"an extension that came", ordersFile, ordersFile + "extend PlaceRequest { string more = 100; }\n", nothing},
		{"an extension within a message", ordersFile, edit("message PlaceResponse {}", "message PlaceResponse { extend PlaceRequest { string more = 100; } }"), nothing},
		{"a default that is none", ordersFile, edit("string id = 1;", "optional float id = 1 [default = -inf];"), nothing},
		{"a message for which other code is chosen", ordersFile, edit("message PlaceResponse {}", "message PlaceResponse { option features.(pb.go).api_level = API_OPAQUE; }"), nothing},
		{"the first message", enums, enums + "message Part {}\n", nothing},
		{"the last message", enums + "message Part {}\n", enums, nothing},
		{"no message at all", enums, enums + "enum Kind { KIND_UNSPECIFIED = 0; }\n", nothing},
	} {
		was, had := protofile.Parse([]byte(c.old))
		is, has := protofile.Parse([]byte(c.updated))
		if !had || !has {
			t.Fatalf("%s: the file cannot be read", c.name)
		}
		got := nothing
		if moved, ok := protofile.ImportsMoved(was, is); ok {
			got = fmt.Sprintf("came %s, went %s, calls %v, serves %v, own %v", moved.Came, moved.Went, moved.Calls, moved.Serves, moved.Own)
			if moved.None() != strings.HasPrefix(got, "came [], went [], calls false") {
				t.Errorf("%s: nothing moved: %v, and %s", c.name, moved.None(), got)
			}
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	for text, public := range map[string]bool{"import public \"rates.proto\";": true, "import \"public.proto\";": false, "import weak \"rates.proto\";": false} {
		if f, ok := protofile.Parse([]byte(text)); !ok || f.Public() != public {
			t.Errorf("%s hands on what the other file declares: %v, want %v", text, f.Public(), public)
		}
	}
}
