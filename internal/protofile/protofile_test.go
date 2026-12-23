// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package protofile_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact/internal/protofile"
)

// every holds each form of statement the language has at the top of a file.
const every = `/* A licence. */
syntax = "proto3"; // the third
package example.a.v1;

import "example/b/v1/b.proto";
import 'example/c/v1/c.proto'; import public "example/d/v1/d.proto";
import weak "example/"
  "e/v1/e.proto";
import option "example/f/v1/f.proto";
// import "example/none/v1/none.proto";

option java_package = "com.example.a";
option go_package = "example.com/repo/libs/a/gen;av1";
option (example.b.v1.file) = { name: "{", parts { size: 1; } list: [1, 2] };
option (example.b.v1.note) = "say \"{\"";

// Greeter says "import".
service Greeter {
  option deprecated = true;
  rpc Say(SayRequest) returns (stream SayResponse) { option (example.b.v1.rule) = {public: true}; }
  rpc Ask(SayRequest) returns (SayResponse);
}

message SayRequest {
  reserved 4, 6 to 9;
  map<string, .example.b.v1.B> parts = 1 [(example.b.v1.field) = {kind: "}"}, deprecated = true];
  oneof way { string one = 2; sint64 two = 3 [default = -1.5e+3]; };
  message Inner {}
  enum Kind { KIND_UNSPECIFIED = 0x0; }
}
enum Way { WAY_UNSPECIFIED = 0; }
extend google.protobuf.FieldOptions { bool secret = 51101; }
`

func TestAProtoFileIsReadWhole(t *testing.T) {
	t.Parallel()
	for _, src := range []string{every, "\ufeff" + every, strings.ReplaceAll(every, "\n", "\r\n"), every + "// the end"} {
		file, ok := protofile.Parse([]byte(src))
		if !ok {
			t.Fatalf("the file was not read:\n%s", src)
		}
		if want := []string{"example/b/v1/b.proto", "example/c/v1/c.proto", "example/d/v1/d.proto", "example/e/v1/e.proto", "example/f/v1/f.proto"}; !slices.Equal(file.Imports, want) {
			t.Errorf("imports = %q, want %q", file.Imports, want)
		}
		if want := "example.com/repo/libs/a/gen;av1"; file.GoPackage != want {
			t.Errorf("go_package = %q, want %q", file.GoPackage, want)
		}
		// The statements, each with those of its body in braces.
		var show func(s protofile.Statement) string
		show = func(s protofile.Statement) string {
			out := strings.Join(s.Tokens, " ")
			if !s.Block {
				return out
			}
			var body []string
			for _, inner := range s.Body {
				body = append(body, show(inner))
			}
			return out + " {" + strings.Join(body, "; ") + "}"
		}
		var got []string
		for _, s := range file.Statements {
			got = append(got, show(s))
		}
		want := []string{
			`syntax = "proto3"`,
			`package example . a . v1`,
			`import "example/b/v1/b.proto"`,
			`import 'example/c/v1/c.proto'`,
			`import public "example/d/v1/d.proto"`,
			`import weak "example/" "e/v1/e.proto"`,
			`import option "example/f/v1/f.proto"`,
			`option java_package = "com.example.a"`,
			`option go_package = "example.com/repo/libs/a/gen;av1"`,
			`option ( example . b . v1 . file ) = { name : "{" , parts { size : 1 ; } list : [ 1 , 2 ] }`,
			`option ( example . b . v1 . note ) = "say \"{\""`,
			`service Greeter {option deprecated = true; rpc Say ( SayRequest ) returns ( stream SayResponse ) {option ( example . b . v1 . rule ) = { public : true }}; rpc Ask ( SayRequest ) returns ( SayResponse )}`,
			`message SayRequest {reserved 4 , 6 to 9; map < string , . example . b . v1 . B > parts = 1 [ ( example . b . v1 . field ) = { kind : "}" } , deprecated = true ]; ` +
				`oneof way {string one = 2; sint64 two = 3 [ default = - 1 . 5e + 3 ]}; message Inner {}; enum Kind {KIND_UNSPECIFIED = 0x0}}`,
			`enum Way {WAY_UNSPECIFIED = 0}`,
			`extend google . protobuf . FieldOptions {bool secret = 51101}`,
		}
		if !slices.Equal(got, want) {
			t.Errorf("statements:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	if file, ok := protofile.Parse([]byte("syntax = \"proto2\";\nmessage Old { optional group Part = 1 [deprecated = true] { optional int32 size = 2; } }\n")); !ok || len(file.Statements[1].Body) != 1 || len(file.Statements[1].Body[0].Body) != 1 {
		t.Errorf("a group was read as %+v, %v", file, ok)
	}
	if file, ok := protofile.Parse([]byte("edition = \"2024\";\nexport message Open {}\nlocal enum Own { OWN_UNSPECIFIED = 0; }\n")); !ok || len(file.Statements) != 3 {
		t.Errorf("a file of an edition was read as %+v, %v", file, ok)
	}
	for _, src := range []string{"option go_package;", "option go_package.part = \"example.com/a\";"} {
		if file, ok := protofile.Parse([]byte(src)); !ok || file.GoPackage != "" {
			t.Errorf("%s was read as the go_package %q, %v; want none", src, file.GoPackage, ok)
		}
	}
}

// A file whose form is not known for certain is refused whole.
func TestAProtoFileThatIsNotKnownForCertainIsRefused(t *testing.T) {
	t.Parallel()
	for name, src := range map[string]string{
		"a comment that ends nowhere":           "syntax = \"proto3\"; /* import \"a.proto\";",
		"a string that ends nowhere":            "import \"a.proto;\n",
		"a string that goes over a line's end":  "import \"a\n.proto\";",
		"a string that ends with the file":      "import \"a.proto",
		"a string that ends with an escape":     "import \"a.proto\\",
		"a character that is none of its own":   "import \"a.proto\"; #comment\n",
		"such a character within a statement":   "option (a) = #1;",
		"a body that ends nowhere":              "message A { string b = 1;",
		"a body that ends twice":                "message A { string b = 1; } }",
		"a statement that ends nowhere":         "syntax = \"proto3\"",
		"brackets that do not match":            "message A { string b = 1 [(c) = {d: 1]}; }",
		"a statement that ends within brackets": "message A { string b = 1 [deprecated = true; }",
		"a semicolon within brackets":           "message A { string b = 1 [deprecated = true;]; }",
		"a closing bracket alone":               "message A { string b = 1 ]; }",
		"a body without a head":                 "{ string b = 1; }",
		"a statement of an unknown kind":        "module a;",
		"a message without a body":              "message A;",
		"an import with a body":                 "import \"a.proto\" {}",
		"an import of no file":                  "import;",
		"an import of an empty name":            "import \"\";",
		"an import of an unknown kind":          "import lazy \"a.proto\";",
		"an import with an escape":              "import \"a\\056proto\";",
		"a go_package that is no string":        "option go_package = a;",
		"a go_package with an escape":           "option go_package = \"example.com\\057a\";",
		"an empty go_package":                   "option go_package = \"\";",
		"a second go_package":                   "option go_package = \"example.com/a\"; option go_package = \"example.com/b\";",
	} {
		// No byte lies behind the file's last: reading on would panic.
		if file, ok := protofile.Parse(slices.Clip([]byte(src))); ok {
			t.Errorf("%s was read as %+v, want it refused", name, file)
		}
	}
}
