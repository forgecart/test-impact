// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package protofile_test

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact/internal/protofile"
)

// sorted joins the names of a set.
func sorted(names map[string]bool) string {
	return strings.Join(slices.Sorted(maps.Keys(names)), " ")
}

func TestWhatDiffersBetweenTwoVersionsIsNamed(t *testing.T) {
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
	const placed = "message PlaceResponse {}\n"
	for _, c := range []struct {
		name, updated string
		want          string // what changed, or why all of it did
	}{
		{"nothing", ordersFile, ""},
		{"comments and spacing", strings.ReplaceAll(edit("// Orders takes orders.", "/* Orders. */"), "  ", "\t"), ""},

		{"a field that came", edit("reserved 9;", "reserved 9; string note = 4;"), "PlaceRequest, members note"},
		{"a field's number", edit("string id = 1;", "string id = 2;"), "CancelRequest, lost, members id"},
		{"a field's type", edit("string id = 1;", "bytes id = 1;"), "CancelRequest, lost, members id"},
		{"a field's name", edit("string id = 1;", "string key = 1;"), "CancelRequest, lost, members id key"},
		{"a field's presence", edit("string id = 1;", "optional string id = 1;"), "CancelRequest, lost, members id"},
		{"a field's option", edit("string id = 1;", "string id = 1 [json_name = \"key\"];"), "CancelRequest, lost, members id"},
		{"a field that went", edit("string id = 1;", ""), "CancelRequest, lost, members id"},
		{"a field of a oneof", edit("string code = 3;", "bytes code = 3;"), "PlaceRequest, lost, members price code"},
		{"a oneof that went", edit("oneof price { money.v1.Money money = 2; string code = 3; }", ""), "PlaceRequest, lost, members price money code"},
		{"a reserved number", edit("reserved 9;", "reserved 9, 10;"), "PlaceRequest"},
		{"an option of a message, which may hold for what stands in it", edit("reserved 9;", "reserved 9; option deprecated = true;"), "PlaceRequest PlaceRequest.Line PlaceRequest.Way"},
		{"two fields that changed places", edit("string sku = 1;\n  bool has_stock = 7;", "bool has_stock = 7;\n  string sku = 1;"), "PlaceRequest"},

		// What stands in a message is a declaration of its own.
		{"a field of a message within one", edit("message Line { string sku = 1; }", "message Line { string sku = 1; int64 many = 2; }"), "PlaceRequest.Line, members many"},
		{"a value of an enum within one", edit("WAY_UNSPECIFIED = 0;", "WAY_UNSPECIFIED = 0; WAY_AIR = 1;"), "PlaceRequest.Way, members WAY_AIR"},
		{"a message that came within one", edit("reserved 9;", "reserved 9; message Part { message Bit {} }"), "PlaceRequest.Part PlaceRequest.Part.Bit, moved"},
		{"a message that went from one", edit("message Line { string sku = 1; }", ""), "PlaceRequest.Line, moved, lost, members sku"},

		{"a value that came", edit("STATUS_OPEN = 1;", "STATUS_OPEN = 1; STATUS_SHUT = 2;"), "Status, members STATUS_SHUT"},
		{"a value's number", edit("STATUS_OPEN = 1;", "STATUS_OPEN = 2;"), "Status, lost, members STATUS_OPEN"},
		{"a value that went", edit("STATUS_OPEN = 1;", ""), "Status, lost, members STATUS_OPEN"},

		{"a message and an enum that came", ordersFile + "message Parcel {}\nenum Kind { KIND_UNSPECIFIED = 0; }\n", "Kind Parcel, moved, members KIND_UNSPECIFIED"},
		{"a message that went", edit(placed, ""), "PlaceResponse, moved, lost"},
		{"a message's name", edit("message CancelResponse {}", "message CancelAnswer {}"), "CancelAnswer CancelResponse, moved, lost"},
		{"a message that became an enum", edit("message PlaceResponse {}", "enum PlaceResponse { PLACE_RESPONSE_UNSPECIFIED = 0; }"), "PlaceResponse, moved, lost, members PLACE_RESPONSE_UNSPECIFIED"},
		{"a message that an edition exports", edit("message CancelResponse {}", "export message CancelResponse {}"), "CancelResponse"},
		{"a message that an edition keeps to its file", edit("message CancelResponse {}", "local message CancelResponse {}"), "CancelResponse"},

		{"an rpc that came", edit("IDEMPOTENT; }\n", "IDEMPOTENT; }\n  rpc Track(PlaceRequest) returns (PlaceResponse);\n"), "Orders, lost, rpcs Orders.Track"},
		{"an rpc that went", edit("  rpc Place(PlaceRequest) returns (PlaceResponse);\n", ""), "Orders, lost, rpcs Orders.Place"},
		{"an rpc's request", edit("rpc Place(PlaceRequest)", "rpc Place(CancelRequest)"), "Orders, lost, rpcs Orders.Place"},
		{"an rpc's option", edit("= IDEMPOTENT;", "= NO_SIDE_EFFECTS;"), "Orders, rpcs Orders.Cancel"},
		{"an option of a service", edit("option deprecated = false;", "option deprecated = true;"), "Orders, rpcs Orders.Cancel Orders.Place"},
		{"a service that came", ordersFile + "service Refunds { rpc Pay(PlaceRequest) returns (PlaceResponse); }\n", "Refunds, moved, rpcs Refunds.Pay"},

		// What is said of the whole file.
		{"the syntax", edit("proto3", "proto2"), `whole: "syntax = "proto3"" changed, or something came before it`},
		{"the package", edit("package orders.v1;", "package orders.v2;"), `whole: "package orders . v1" changed, or something came before it`},
		{"an import that came", edit("package orders.v1;", "package orders.v1;\nimport \"tax/v1/tax.proto\";"), `whole: "import "money/v1/money.proto"" changed, or something came before it`},
		{"an import that went", edit("import \"money/v1/money.proto\";\n", ""), `whole: "import "money/v1/money.proto"" changed, or something came before it`},
		{"an option of the file", ordersFile + "option java_package = \"a\";\n", `whole: "option java_package = "a"" came`},
		{"an option of the file that went", edit("option go_package = \"example.com/repo/gen/orders/v1;ordersv1\";\n", ""), `whole: "option go_package = "example.com/repo/gen/orders/v1;ordersv1"" went`},
		{"an extension", ordersFile + "extend google.protobuf.FieldOptions { bool secret = 51101; }\n", `whole: "extend google . protobuf" came`},
		{"an extension within a message", edit("reserved 9;", "reserved 9; extend google.protobuf.FieldOptions { bool secret = 51101; }"), `whole: "extend google . protobuf" came`},
		{"a group", edit("reserved 9;", "reserved 9; optional group Part = 4 { string note = 5; }"), "whole: it holds a group"},
		{"a group of a oneof", edit("string code = 3;", "string code = 3; group Part = 4 { string note = 5; }"), "whole: it holds a group"},
		{"a name declared twice", edit("message CancelResponse {}", "message CancelResponse {} message CancelResponse { string id = 1; }"), "whole: it declares CancelResponse twice"},
		{"messages in another order", edit(placed, "", "message CancelResponse {}\n", "message CancelResponse {}\n"+placed), "whole: its declarations stand in another order"},
		{"a message that came before another within one", edit("message Line { string sku = 1; }", "message Tail {} message Line { string sku = 1; }"), "PlaceRequest.Tail, moved"},
	} {
		got := protofile.Compare(parse(t, ordersFile), parse(t, c.updated))
		if text := told(got); text != c.want {
			t.Errorf("%s: %q, want %q", c.name, text, c.want)
		}
		if got.Same() != (c.want == "") {
			t.Errorf("%s: the same = %v", c.name, got.Same())
		}
	}
}

func TestAFileIsComparedDeclarationByDeclaration(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ old, updated, want string }{
		// Declarations of one kind have an order.
		{"service A {} service B {}", "service B {} service A {}", "whole: its declarations stand in another order"},
		{"message A { message B {} message C {} }", "message A { message C {} message B {} }", "A"},
		{"enum A { B = 0; } message C {}", "message C {} enum A { B = 0; }", ""},
		// A type may be named as a keyword is.
		{"message A { rpc b = 1; }", "message A { rpc b = 2; }", "A, lost, members b"},
		{"message A { extend b = 1; }", "message A { extend b = 2; }", "A, lost, members b"},
		{"message A { group b = 1; }", "message A { group b = 2; }", "A, lost, members b"},
		{"message A { option (group) = { b: 1 }; string c = 1; }", "message A { option (group) = { b: 1 }; string c = 2; }", "A, lost, members c"},
		// Each oneof is held against itself, and an extension may stand deep.
		{"message A { oneof b { string c = 1; } oneof d { string e = 2; string f = 3; } }", "message A { oneof b { string c = 1; } oneof d { string e = 4; string f = 3; } }", "A, lost, members d e"},
		// No compiler takes a oneof without a name, nor any of these where it
		// stands: they say something of what they stand in.
		{"message A { oneof { string b = 1; } }", "message A { oneof { string b = 2; } }", "A"},
		{"message A { rpc B(C) returns (D); }", "message A { rpc B(D) returns (D); }", "A"},
		{"message A { service B { rpc C(D) returns (E); } }", "message A { service B { rpc C(E) returns (E); } }", "A"},
		{"service A { message B {} }", "service A { message B { string c = 1; } }", "A"},
		{"message A { message B { extend C { string d = 100; } } }", "message A { message B {} }", `whole: "extend C" went`},
		{"enum A { option allow_alias = true; B = 0; C = 0; }", "enum A { option allow_alias = false; B = 0; C = 0; }", "A"},
	} {
		if got := told(protofile.Compare(parse(t, c.old), parse(t, c.updated))); got != c.want {
			t.Errorf("%s: %q, want %q", c.updated, got, c.want)
		}
	}
}

// What differs from two versions is what differs from either.
func TestComparisonsAddUp(t *testing.T) {
	t.Parallel()
	const now = "message A { string b = 1; } message C {} service S { rpc Do(A) returns (C); }"
	for _, c := range []struct{ one, other, want string }{
		{now, now, ""},
		{"message A { string b = 2; } service S { rpc Do(A) returns (C); }", "message A { string c = 1; } message C {} service S {}", "A C S, moved, lost, rpcs S.Do, members b b c"},
		{now + " message D {}", "message A { string b = 1; } service S { rpc Do(A) returns (C); }", "C D, moved, lost"},
		{"package p; " + now, now, "whole: \"package p\" went"},
	} {
		for _, versions := range [][]string{{c.one, c.other}, {c.other, c.one}} {
			sum := protofile.NewComparison()
			for _, version := range versions {
				sum.Add(protofile.Compare(parse(t, version), parse(t, now)))
			}
			for name, members := range sum.Members {
				slices.Sort(members)
				sum.Members[name] = members
			}
			if got, want := told(sum), c.want; got != want {
				t.Errorf("%q: %q, want %q", versions, got, want)
			}
		}
	}
}

// told is a comparison in words.
func told(c protofile.Comparison) string {
	if c.Whole != "" {
		return "whole: " + c.Whole
	}
	text := sorted(c.Changed)
	if c.Moved {
		text += ", moved"
	}
	if c.Lost {
		text += ", lost"
	}
	if len(c.RPCs) > 0 {
		text += ", rpcs " + sorted(c.RPCs)
	}
	for _, at := range slices.Sorted(maps.Keys(c.Members)) {
		if len(c.Members[at]) > 0 {
			text += ", members " + strings.Join(c.Members[at], " ")
		}
	}
	return text
}

func TestWhatHoldsAMessageIsFoundToTheEnd(t *testing.T) {
	t.Parallel()
	const importer = `syntax = "proto3";
package billing.v1;
import "orders/v1/orders.proto";
message Invoice { map<string, orders.v1.PlaceRequest> orders = 1; }
message Page { message Row { oneof of { Invoice invoice = 1; string note = 2; } } }
message Rate { string id = 1; }
service Billing {
  rpc Bill(Rate) returns (stream Page);
  rpc Ask(Rate) returns (Rate);
}
`
	files := func(orders, billing string) map[string][]protofile.File {
		return map[string][]protofile.File{"orders": {parse(t, orders)}, "billing": {parse(t, billing)}}
	}
	for _, c := range []struct {
		name  string
		files map[string][]protofile.File
		of    []string
		want  string
	}{
		{"nothing holds it", files(ordersFile, importer), []string{"CancelResponse"}, "orders: CancelResponse Orders.Cancel"},
		{"a map, a oneof, the message one stands in, and an rpc", files(ordersFile, importer), []string{"PlaceRequest"}, "orders: Orders.Place PlaceRequest; billing: Billing.Bill Invoice Page Page.Row"},
		{"what stands within one is no holder of it", files(ordersFile, importer), []string{"Way"}, "orders: Orders.Place PlaceRequest PlaceRequest.Way; billing: Billing.Bill Invoice Page Page.Row"},
		{"a message held in the version before", map[string][]protofile.File{"orders": {parse(t, ordersFile), parse(t, strings.Replace(ordersFile, "message CancelRequest { string id = 1; }", "message CancelRequest { Status status = 1; }", 1))}}, []string{"Status"}, "orders: CancelRequest Orders.Cancel Status"},
	} {
		names := map[string]bool{}
		for _, name := range c.of {
			names[name] = true
		}
		held := protofile.Holders(c.files, names)
		var got []string
		for _, file := range []string{"orders", "billing"} {
			if len(held[file]) > 0 {
				got = append(got, file+": "+sorted(held[file]))
			}
		}
		if text := strings.Join(got, "; "); text != c.want {
			t.Errorf("%s: %q, want %q", c.name, text, c.want)
		}
	}
}

// The text of an option names what it asks for, and no word of the file does.
func TestTheTextOfAnOptionNamesAMessage(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, value string
		// holds is whether what it stands in holds Way, and says whether the
		// texts of the file have the name shop.v1.Way, or may have.
		holds, says bool
	}{
		{"an expression", `"this != shop.v1.Way.WAY_SEA"`, true, true},
		{"one in the other quotes", `'this != shop.v1.Way.WAY_SEA'`, true, true},
		{"a text of two strings", `"this != shop.v1." 'Way.WAY_SEA'`, true, true},
		{"a name of two strings", `"this != shop.v1.W" "ay.WAY_SEA"`, true, true},
		{"two texts", `{ id: "shop.v1.W" text: "ay" }`, false, false},
		{"the second of two texts", `{ id: "way" text: "shop.v1.Way" }`, true, true},
		{"a name behind a new line", `"this !=\nWay.WAY_SEA"`, true, false},
		{"a name in quotes", `"{\"type\": \"Way\"}"`, true, false},
		{"a word of a sentence", `"The Way it goes."`, true, false},
		{"a longer word", `"shop.v1.Ways"`, false, true},
		{"a letter by its number", `"shop.v1.W\x61y"`, true, true},
		{"one by its number in eights", `"\127ay"`, true, true},
		{"a pattern", `"^\\w+\\.[0-9]\\u$"`, false, false},
		{"other signs", `"\a\b\f\r\t\v\'\"\?ä"`, false, false},
		{"a letter of another alphabet", `"ŁWay"`, true, false},
		{"no text", "WAY_SEA", false, false},
	} {
		file := parse(t, "message Rule { int32 of = 1 [(rule) = "+c.value+"]; }")
		if got := protofile.Holders(map[string][]protofile.File{"a": {file}}, map[string]bool{"Way": true})["a"]["Rule"]; got != c.holds {
			t.Errorf("%s: its message holds Way = %v, want %v", c.name, got, c.holds)
		}
		if texts := file.Texts(); (strings.Contains(texts, "shop.v1.Way") || strings.Contains(texts, `\`)) != c.says {
			t.Errorf("%s: the texts of its file are %q, want the full name in them = %v", c.name, texts, c.says)
		}
	}
}

func TestWhatAFileSaysOfItsNamesIsRead(t *testing.T) {
	t.Parallel()
	file := parse(t, ordersFile+`
extend google.protobuf.FieldOptions { PlaceRequest.Line secret = 51101; }
import public "tax/v1/" "tax.proto";
import weak "old/v1/old.proto";
`)
	if got, want := strings.Join(file.Registers(), " "), "orders.v1.Orders orders.v1.PlaceRequest orders.v1.PlaceResponse orders.v1.CancelRequest orders.v1.CancelResponse orders.v1.Status orders.v1.STATUS_UNSPECIFIED orders.v1.STATUS_OPEN orders.v1.secret"; got != want {
		t.Errorf("registers %q, want %q", got, want)
	}
	for name, want := range map[string]bool{"Line": true, "FieldOptions": true, "secret": true, "PlaceResponse": false} {
		if got := file.Extends(map[string]bool{name: true}); got != want {
			t.Errorf("an extension holds %s = %v, want %v", name, got, want)
		}
	}
	for name, want := range map[string]bool{"tax/v1/tax.proto": true, "old/v1/old.proto": false, "money/v1/money.proto": false} {
		if got := file.PassesOn(name); got != want {
			t.Errorf("passes %s on = %v, want %v", name, got, want)
		}
	}
	var ends []string
	for _, d := range parse(t, strings.Replace(ordersFile, "rpc Place(PlaceRequest)", "rpc Place(stream .orders.v1.PlaceRequest)", 1)).Declared() {
		if d.Kind == "rpc" {
			for _, name := range []string{"PlaceRequest", "PlaceResponse", "CancelRequest", "IDEMPOTENT"} {
				one := map[string]bool{name: true}
				ends = append(ends, fmt.Sprint(d.Takes(one), d.Returns(one)))
			}
		}
	}
	if got, want := strings.Join(ends, ", "), "true false, false true, false false, false false, false false, false false, true false, true true"; got != want {
		t.Errorf("takes and returns %q, want %q", got, want)
	}
	if got := parse(t, "message A { string b = 1; } enum C { option allow_alias = true; reserved 2; D = 0; }").Registers(); !slices.Equal(got, []string{"A", "C", "D"}) {
		t.Errorf("a file of no package registers %q", got)
	}
}

// A file that no compiler takes is compared as any other: nothing crashes, what
// differs is the same seen from either version, and nothing does from itself.
// The files are ordersFile and some with its words changed at random, from a
// fixed seed.
func TestADamagedFileIsComparedToo(t *testing.T) {
	t.Parallel()
	random := rand.New(rand.NewPCG(1, 2))
	was := parse(t, ordersFile+"extend google.protobuf.FieldOptions { PlaceRequest.Line secret = 51101; }\nexport message Part { optional group Bit = 1 {} }\n")
	words := regexp.MustCompile(`"[^"]*"|\w+|[^\w\s]`).FindAllString(strings.Replace(ordersFile, "// Orders takes orders.", "", 1), -1)
	extra := []string{"{", "}", ";", "(", ")", "=", ".", "rpc", "extend", "message", "enum", "service", "oneof", "option", "group", "export", "import", "public"}
	parsed := 0
	for range 10_000 {
		damaged := slices.Clone(words)
		for range 1 + random.IntN(4) {
			switch at := random.IntN(len(damaged)); random.IntN(3) {
			case 0:
				damaged[at] = extra[random.IntN(len(extra))]
			case 1:
				damaged = slices.Delete(damaged, at, at+1)
			case 2:
				damaged = slices.Insert(damaged, at, extra[random.IntN(len(extra))])
			}
		}
		text := strings.Join(damaged, " ")
		is, ok := protofile.Parse([]byte(text))
		if !ok {
			continue
		}
		parsed++
		there, back, itself := protofile.Compare(was, is), protofile.Compare(is, was), protofile.Compare(is, is)
		if itself.Whole == "" && !itself.Same() {
			t.Fatalf("it differs from itself by %s:\n%s", told(itself), text)
		}
		if (there.Whole == "") != (back.Whole == "") || there.Whole == "" && (!maps.Equal(there.Changed, back.Changed) || !maps.Equal(there.RPCs, back.RPCs) || there.Moved != back.Moved) {
			t.Fatalf("%s one way, %s the other:\n%s", told(there), told(back), text)
		}
		names := maps.Clone(there.Changed)
		protofile.Holders(map[string][]protofile.File{"a": {was, is}}, names)
		is.Registers()
		is.Extends(names)
		is.PassesOn(is.Package())
		for _, d := range is.Declared() {
			if d.Members(); d.Kind == "rpc" {
				d.Takes(names)
				d.Returns(names)
			}
			if at := len(d.Path); d.Kind == "rpc" && at != 2 || d.Kind == "service" && at != 1 {
				t.Fatalf("the %s %s stands where none may:\n%s", d.Kind, d.Name(), text)
			}
		}
	}
	if parsed < 3_000 {
		t.Errorf("%d of the files were read, want more", parsed)
	}
}

func TestWhoServesAServiceHasToBeWrittenAnewWhereItsCallsChanged(t *testing.T) {
	t.Parallel()
	const place, cancel = "rpc Place(PlaceRequest) returns (PlaceResponse);", "rpc Cancel(CancelRequest) returns (CancelResponse) { option idempotency_level = IDEMPOTENT; }"
	for _, c := range []struct {
		name, updated string
		want          bool
	}{
		{"nothing", ordersFile, false},
		{"an rpc came", replaced(t, place, place+" rpc Track(CancelRequest) returns (CancelResponse);"), true},
		{"one went", replaced(t, place, ""), true},
		{"one has another name", replaced(t, "rpc Place(", "rpc Put("), true},
		{"one takes another message", replaced(t, "Cancel(CancelRequest)", "Cancel(PlaceRequest)"), true},
		{"one returns another", replaced(t, "returns (CancelResponse)", "returns (PlaceResponse)"), true},
		{"one returns many", replaced(t, "returns (CancelResponse)", "returns (stream CancelResponse)"), true},
		{"the service has another name", replaced(t, "service Orders {", "service Desk {"), true},
		{"the service went", replaced(t, "service Orders {\n  option deprecated = false;\n  "+place+"\n  "+cancel+"\n}\n", ""), true},
		{"the rpcs changed places", replaced(t, place+"\n  "+cancel, cancel+"\n  "+place), false},
		{"an rpc has another option", replaced(t, "IDEMPOTENT", "NO_SIDE_EFFECTS"), false},
		{"the service has another option", replaced(t, "deprecated = false", "deprecated = true"), false},
		{"another service came", ordersFile + "service Returns { rpc Return(CancelRequest) returns (CancelResponse); }\n", false},
		{"a message changed", replaced(t, "string id = 1;", "string key = 1;"), false},
	} {
		if got := protofile.Unserved(parse(t, ordersFile), parse(t, c.updated)); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// replaced is the file with one place changed, which it holds once.
func replaced(t *testing.T, was, is string) string {
	t.Helper()
	if strings.Count(ordersFile, was) != 1 {
		t.Fatalf("the file does not hold %q once", was)
	}
	return strings.Replace(ordersFile, was, is, 1)
}

// What a file declares is told apart from what it imports, and a new file from one
// that declares nothing.
func TestAFileIsComparedWithoutItsImportsAndWithoutItsDeclarations(t *testing.T) {
	t.Parallel()
	const imported = "import \"money/v1/money.proto\";"
	was, is := parse(t, ordersFile), parse(t, replaced(t, imported, imported+"\nimport \"desk/v1/desk.proto\";"))
	if c := protofile.Compare(was, is); c.Whole == "" {
		t.Errorf("a file that came to import another is told by its declarations")
	}
	if c := protofile.Compare(was.WithoutImports(), is.WithoutImports()); !c.Same() {
		t.Errorf("without its imports the file changed: %q %q", c.Whole, sorted(c.Changed))
	}
	if was.WithoutImports(); len(was.Imports) != 1 || len(is.Imports) != 2 {
		t.Errorf("the files themselves lost their imports: %q, %q", was.Imports, is.Imports)
	}
	c := protofile.Compare(is.Undeclared().WithoutImports(), is.WithoutImports())
	if got, want := sorted(c.Changed), "CancelRequest CancelResponse Orders PlaceRequest PlaceRequest.Line PlaceRequest.Way PlaceResponse Status"; c.Whole != "" || got != want {
		t.Errorf("of a new file %q changed (%q), want %q", got, c.Whole, want)
	}
	// What a file says of itself is no declaration.
	if c := protofile.Compare(is.Undeclared(), is); c.Whole != "" {
		t.Errorf("a new file is another as a whole: %q", c.Whole)
	}
}

func TestTheExtensionsOfAFileAreNamedWithWhatTheyStandIn(t *testing.T) {
	t.Parallel()
	f := parse(t, "syntax = \"proto2\";\npackage desk.v1;\nextend Card { optional string scope = 100; repeated group Line = 101 { optional string id = 1; } }\nmessage Shelf { optional string extend = 1; message Row { extend Card { optional Shelf deep_shelf = 102; } } }\nservice Desk { rpc extend(Card) returns (Shelf); }\n")
	var got []string
	for _, at := range f.Extensions() {
		got = append(got, strings.Join(at, "."))
	}
	if want := []string{"scope", "Line", "Shelf.Row.deep_shelf"}; !slices.Equal(got, want) {
		t.Errorf("the extensions are %q, want %q", got, want)
	}
}
