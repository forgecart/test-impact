// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package secret_test

import (
	"bytes"
	"encoding/gob"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/forgecart/test-impact/internal/fail"
	"github.com/forgecart/test-impact/internal/secret"
)

// alpha and bravo are fixture contents of the same length, so that output
// that depends on the content, and only on it, differs between them.
const (
	alpha = "fixture-alpha-1"
	bravo = "fixture-bravo-2"
)

func TestRevealReturnsTheContent(t *testing.T) {
	t.Parallel()
	if got, want := string(secret.New([]byte(alpha)).Reveal()), alpha; got != want {
		t.Errorf("New: Reveal: got %q, want %q", got, want)
	}
	if got, want := string(secret.FromString(bravo).Reveal()), bravo; got != want {
		t.Errorf("FromString: Reveal: got %q, want %q", got, want)
	}
}

func TestNewKeepsItsOwnCopy(t *testing.T) {
	t.Parallel()
	source := []byte(alpha)
	v := secret.New(source)
	clear(source)
	if got, want := string(v.Reveal()), alpha; got != want {
		t.Errorf("Reveal after the caller cleared its slice: got %q, want %q", got, want)
	}
}

func TestRevealHandsOutACopy(t *testing.T) {
	t.Parallel()
	v := secret.New([]byte(alpha))
	first := v.Reveal()
	clear(first)
	if got, want := string(v.Reveal()), alpha; got != want {
		t.Errorf("Reveal after the caller cleared an earlier copy: got %q, want %q", got, want)
	}
}

func TestEmptyValuesHoldNothing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		value secret.Value
	}{
		{"zero Value", secret.Value{}},
		{"New of nil", secret.New(nil)},
		{"New of an empty slice", secret.New([]byte{})},
		{"FromString of the empty string", secret.FromString("")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := test.value.Reveal(); got != nil {
				t.Errorf("Reveal: got %v, want nil", got)
			}
			if got, want := test.value.IsEmpty(), true; got != want {
				t.Errorf("IsEmpty: got %t, want %t", got, want)
			}
			if got, want := fmt.Sprint(test.value), "[redacted]"; got != want {
				t.Errorf("Sprint: got %q, want %q", got, want)
			}
			test.value.Wipe()
			if got, want := test.value.IsEmpty(), true; got != want {
				t.Errorf("IsEmpty after Wipe: got %t, want %t", got, want)
			}
		})
	}
}

func TestNonEmptyValueIsNotEmpty(t *testing.T) {
	t.Parallel()
	if got, want := secret.New([]byte{0}).IsEmpty(), false; got != want {
		t.Errorf("IsEmpty of one zero byte: got %t, want %t", got, want)
	}
}

func TestWipeEmptiesTheValueAndEveryCopy(t *testing.T) {
	t.Parallel()
	original := secret.New([]byte(alpha))
	inStruct := struct{ held secret.Value }{held: original}
	copied := original
	copied.Wipe()
	for name, v := range map[string]secret.Value{"original": original, "copy": copied, "copy in a struct": inStruct.held} {
		if got := v.Reveal(); got != nil {
			t.Errorf("%s: Reveal after Wipe: got %q, want nil", name, got)
		}
		if got, want := v.Equal(secret.Value{}), true; got != want {
			t.Errorf("%s: equal to the zero Value after Wipe: got %t, want %t", name, got, want)
		}
	}
}

func TestWipeDoesNotReachAnotherValueWithTheSameContent(t *testing.T) {
	t.Parallel()
	first, second := secret.New([]byte(alpha)), secret.New([]byte(alpha))
	first.Wipe()
	if got, want := string(second.Reveal()), alpha; got != want {
		t.Errorf("Reveal of a separately made Value: got %q, want %q", got, want)
	}
}

func TestEqualComparesTheContent(t *testing.T) {
	t.Parallel()
	same := secret.New([]byte(alpha))
	tests := []struct {
		name string
		a, b secret.Value
		want bool
	}{
		{"same content", secret.New([]byte(alpha)), secret.FromString(alpha), true},
		{"content of the same length that differs", secret.New([]byte(alpha)), secret.New([]byte(bravo)), false},
		{"content that differs in the last byte only", secret.FromString("fixture-1"), secret.FromString("fixture-2"), false},
		{"a prefix of the other", secret.FromString("fixture"), secret.FromString("fixture-1"), false},
		{"the other is a prefix", secret.FromString("fixture-1"), secret.FromString("fixture"), false},
		{"content against nothing", secret.New([]byte(alpha)), secret.Value{}, false},
		{"zero byte against nothing", secret.New([]byte{0}), secret.Value{}, false},
		{"zero Value against an empty Value", secret.Value{}, secret.New([]byte{}), true},
		{"a Value against its copy", same, same, true},
		{"case differs", secret.FromString("Fixture"), secret.FromString("fixture"), false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := test.a.Equal(test.b); got != test.want {
				t.Errorf("a.Equal(b): got %t, want %t", got, test.want)
			}
			if got := test.b.Equal(test.a); got != test.want {
				t.Errorf("b.Equal(a): got %t, want %t", got, test.want)
			}
		})
	}
}

// TestEqualOfTwoCopiesDoesNotBlock compares two copies of one Value, which
// share their storage and its lock.
func TestEqualOfTwoCopiesDoesNotBlock(t *testing.T) {
	t.Parallel()
	v := secret.New([]byte(alpha))
	copied := v
	if got, want := v.Equal(copied), true; got != want {
		t.Errorf("v.Equal(copy of v): got %t, want %t", got, want)
	}
}

func TestStringAndGoStringShowOnlyThePlaceholder(t *testing.T) {
	t.Parallel()
	v := secret.New([]byte(alpha))
	if got, want := v.String(), "[redacted]"; got != want {
		t.Errorf("String: got %q, want %q", got, want)
	}
	if got, want := v.GoString(), "[redacted]"; got != want {
		t.Errorf("GoString: got %q, want %q", got, want)
	}
	if got, want := secret.Placeholder, "[redacted]"; got != want {
		t.Errorf("Placeholder: got %q, want %q", got, want)
	}
}

// verbs is every fmt verb that fmt hands to a Formatter, with and without
// flags, width and precision, and one verb fmt does not know.
var verbs = []string{
	"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "% x", "%#x", "%d", "%b", "%o", "%O",
	"%c", "%U", "%e", "%E", "%f", "%F", "%g", "%G", "%t", "%10s", "%-10v", "%.3s",
	"%+q", "%#q", "%08d", "%z", "%!",
}

// refusedVerbs are the formats fmt reports as wrong for a Value: %w outside
// Errorf, %p of a value that is not a pointer, a verb missing, an argument
// index out of range. For the first two fmt prints the Value by reflection,
// without calling Format.
var refusedVerbs = []string{"%w", "%p", "%", "%[3]v %v"}

func TestEveryVerbShowsOnlyThePlaceholder(t *testing.T) {
	t.Parallel()
	v := secret.New([]byte(alpha))
	for _, verb := range verbs {
		t.Run(verb, func(t *testing.T) {
			t.Parallel()
			if got, want := fmt.Sprintf(verb, v), "[redacted]"; got != want {
				t.Errorf("Sprintf(%q, v): got %q, want %q", verb, got, want)
			}
			if got, want := fmt.Sprintf(verb, &v), "[redacted]"; got != want {
				t.Errorf("Sprintf(%q, &v): got %q, want %q", verb, got, want)
			}
		})
	}
}

func TestTypeVerbShowsTheTypeName(t *testing.T) {
	t.Parallel()
	if got, want := fmt.Sprintf("%T", secret.New([]byte(alpha))), "secret.Value"; got != want {
		t.Errorf("Sprintf(%%T): got %q, want %q", got, want)
	}
}

// TestRefusedVerbsShowNoContent formats a Value with the formats fmt refuses,
// once holding alpha and once bravo. fmt then prints the Value's fields by
// reflection, which shows the code address of the function that holds the
// content: the two outputs must be the same and hold no content.
func TestRefusedVerbsShowNoContent(t *testing.T) {
	t.Parallel()
	tests := []struct {
		format string
		prefix string
	}{
		{"%w", "%!w(secret.Value="},
		{"%p", "%!p(secret.Value="},
		{"%", "%!(NOVERB)%!(EXTRA secret.Value=[redacted])"},
		{"%[3]v %v", "%!v(BADINDEX) [redacted]"},
	}
	if got, want := len(tests), len(refusedVerbs); got != want {
		t.Fatalf("cases: got %d, want one per refused verb, %d", got, want)
	}
	for _, test := range tests {
		t.Run(test.format, func(t *testing.T) {
			t.Parallel()
			first, second := fmt.Sprintf(test.format, secret.FromString(alpha)), fmt.Sprintf(test.format, secret.FromString(bravo))
			if first != second {
				t.Errorf("output depends on the content: got %q and %q, want the same", first, second)
			}
			if !strings.HasPrefix(first, test.prefix) {
				t.Errorf("got %q, want it to start with %q", first, test.prefix)
			}
			if strings.Contains(first, alpha) {
				t.Errorf("output %q holds the content", first)
			}
		})
	}
}

func TestContainersWithExportedValuesShowOnlyThePlaceholder(t *testing.T) {
	t.Parallel()
	v := secret.New([]byte(alpha))
	type login struct {
		User  string
		Token secret.Value
	}
	tests := []struct {
		name   string
		format string
		arg    any
		want   string
	}{
		{"struct with %v", "%v", login{"ci", v}, "{ci [redacted]}"},
		{"struct with %+v", "%+v", login{"ci", v}, "{User:ci Token:[redacted]}"},
		{"struct with %#v", "%#v", login{"ci", v}, `secret_test.login{User:"ci", Token:[redacted]}`},
		{"struct with %x", "%x", login{"ci", v}, "{6369 [redacted]}"},
		{"pointer to struct with %v", "%v", &login{"ci", v}, "&{ci [redacted]}"},
		{"pointer to struct with %d", "%d", &login{"ci", v}, "&{%!d(string=ci) [redacted]}"},
		{"slice", "%v", []secret.Value{v, v}, "[[redacted] [redacted]]"},
		{"slice with %q", "%q", []secret.Value{v}, "[[redacted]]"},
		{"array", "%s", [1]secret.Value{v}, "[[redacted]]"},
		{"map value", "%v", map[string]secret.Value{"k": v}, "map[k:[redacted]]"},
		{"pointer in a slice", "%v", []*secret.Value{&v}, "[[redacted]]"},
		{"interface", "%v", []any{v}, "[[redacted]]"},
		{"Sprint", "", v, "[redacted]"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got := fmt.Sprint(test.arg)
			if test.format != "" {
				got = fmt.Sprintf(test.format, test.arg)
			}
			if got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}

// unexported holds a Value where fmt cannot call its methods: fmt then walks
// the fields by reflection.
type unexported struct {
	name  string
	token secret.Value
}

// nested holds a Value two unexported fields deep. (Behind a pointer at that
// depth fmt would print the pointer's address and never reach the Value.)
type nested struct {
	inner unexported
}

// pointerHeld holds bytes behind a pointer, the way Value must not: the
// control that shows the test below can see a leak.
type pointerHeld struct {
	content *[]byte
}

// shapes put content where fmt reaches it only by reflection.
var shapes = map[string]func(content string) any{
	"unexported field":            func(c string) any { return unexported{"ci", secret.FromString(c)} },
	"pointer to unexported field": func(c string) any { return &unexported{"ci", secret.FromString(c)} },
	"unexported field two deep":   func(c string) any { return nested{unexported{"ci", secret.FromString(c)}} },
	"pointer to two deep":         func(c string) any { return &nested{unexported{"ci", secret.FromString(c)}} },
	"slice of structs":            func(c string) any { return []unexported{{"ci", secret.FromString(c)}} },
	"map of structs":              func(c string) any { return map[string]unexported{"k": {"ci", secret.FromString(c)}} },
}

// TestUnexportedFieldsShowNoContent formats Values that fmt can only walk by
// reflection with every verb, once holding alpha and once bravo: the two
// outputs must be the same, and neither may hold the content or its hex.
// %p is left out: it prints the address of the outer value, which differs
// between the two.
func TestUnexportedFieldsShowNoContent(t *testing.T) {
	t.Parallel()
	for name, shape := range shapes {
		for _, verb := range append(slices.Clone(verbs), "%w", "%!", "%[3]v %v") {
			t.Run(name+" "+verb, func(t *testing.T) {
				t.Parallel()
				first, second := fmt.Sprintf(verb, shape(alpha)), fmt.Sprintf(verb, shape(bravo))
				if first != second {
					t.Errorf("output depends on the content: got %q and %q, want the same", first, second)
				}
				for _, leaked := range []string{alpha, hex.EncodeToString([]byte(alpha)), strings.ToUpper(hex.EncodeToString([]byte(alpha)))} {
					if strings.Contains(first, leaked) {
						t.Errorf("output %q holds %q", first, leaked)
					}
				}
			})
		}
	}
}

// pointerRefusedVerbs are verbs fmt refuses for a pointer. go vet and
// staticcheck refuse them for a struct holding one, which is the point of
// the control below, so they reach Sprintf through this table.
var pointerRefusedVerbs = []string{"%s", "%q"}

// TestPointerHeldBytesLeakThroughRefusedVerbs is the control for the test
// above: bytes held behind a pointer in an unexported field are printed by a
// verb fmt refuses for a pointer, so the method of that test does see such
// a leak, and Value's function-held content is what keeps it out.
func TestPointerHeldBytesLeakThroughRefusedVerbs(t *testing.T) {
	t.Parallel()
	content := []byte("abc")
	for _, verb := range pointerRefusedVerbs {
		got := fmt.Sprintf(verb, struct{ held pointerHeld }{pointerHeld{&content}})
		if want := "[97 98 99]"; !strings.Contains(got, want) {
			t.Errorf("Sprintf(%q) of pointer-held bytes: got %q, want it to contain %q", verb, got, want)
		}
	}
}

func TestEncodersShowOnlyThePlaceholder(t *testing.T) {
	t.Parallel()
	type login struct {
		User  string       `json:"user" xml:"user"`
		Token secret.Value `json:"token" xml:"token"`
	}
	v := login{"ci", secret.New([]byte(alpha))}
	t.Run("json", func(t *testing.T) {
		t.Parallel()
		got, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}
		if want := `{"user":"ci","token":"[redacted]"}`; string(got) != want {
			t.Errorf("got %s, want %s", got, want)
		}
	})
	t.Run("json of the Value alone", func(t *testing.T) {
		t.Parallel()
		got, err := json.Marshal(v.Token)
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}
		if want := `"[redacted]"`; string(got) != want {
			t.Errorf("got %s, want %s", got, want)
		}
	})
	t.Run("text", func(t *testing.T) {
		t.Parallel()
		got, err := v.Token.MarshalText()
		if err != nil {
			t.Fatalf("MarshalText: %v", err)
		}
		if want := "[redacted]"; string(got) != want {
			t.Errorf("got %s, want %s", got, want)
		}
	})
	t.Run("xml", func(t *testing.T) {
		t.Parallel()
		got, err := xml.Marshal(v)
		if err != nil {
			t.Fatalf("Marshal: %v", err)
		}
		if want := `<login><user>ci</user><token>[redacted]</token></login>`; string(got) != want {
			t.Errorf("got %s, want %s", got, want)
		}
	})
	t.Run("gob refuses", func(t *testing.T) {
		t.Parallel()
		var buf bytes.Buffer
		err := gob.NewEncoder(&buf).Encode(v)
		if err == nil {
			t.Fatalf("Encode: got no error, want gob to refuse a Value")
		}
		if got, want := err.Error(), "gob: type secret.Value has no exported fields"; got != want {
			t.Errorf("Encode: got %q, want %q", got, want)
		}
		if got, want := bytes.Contains(buf.Bytes(), []byte(alpha)), false; got != want {
			t.Errorf("gob holds the content: got %t, want %t", got, want)
		}
	})
}

// logLine logs one record with attrs through a handler made by newHandler,
// without the time, and returns what it wrote.
func logLine(newHandler func(*bytes.Buffer, *slog.HandlerOptions) slog.Handler, attrs ...any) string {
	var buf bytes.Buffer
	options := &slog.HandlerOptions{ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
		if len(groups) == 0 && a.Key == slog.TimeKey {
			return slog.Attr{}
		}
		return a
	}}
	slog.New(newHandler(&buf, options)).Info("m", attrs...)
	return buf.String()
}

func textHandler(buf *bytes.Buffer, options *slog.HandlerOptions) slog.Handler {
	return slog.NewTextHandler(buf, options)
}

func jsonHandler(buf *bytes.Buffer, options *slog.HandlerOptions) slog.Handler {
	return slog.NewJSONHandler(buf, options)
}

func TestSlogRecordsOnlyThePlaceholder(t *testing.T) {
	t.Parallel()
	v := secret.New([]byte(alpha))
	tests := []struct {
		name    string
		handler func(*bytes.Buffer, *slog.HandlerOptions) slog.Handler
		attrs   []any
		want    string
	}{
		{"text handler", textHandler, []any{"token", v}, "level=INFO msg=m token=[redacted]\n"},
		{"json handler", jsonHandler, []any{"token", v}, `{"level":"INFO","msg":"m","token":"[redacted]"}` + "\n"},
		{"text handler, Any", textHandler, []any{slog.Any("token", v)}, "level=INFO msg=m token=[redacted]\n"},
		{"text handler, group", textHandler, []any{slog.Group("login", "token", v)}, "level=INFO msg=m login.token=[redacted]\n"},
		{"json handler, pointer", jsonHandler, []any{"token", &v}, `{"level":"INFO","msg":"m","token":"[redacted]"}` + "\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := logLine(test.handler, test.attrs...); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}

func TestSlogShowsNoContentOfAnUnexportedField(t *testing.T) {
	t.Parallel()
	for _, handler := range []func(*bytes.Buffer, *slog.HandlerOptions) slog.Handler{textHandler, jsonHandler} {
		first := logLine(handler, "login", unexported{"ci", secret.FromString(alpha)})
		second := logLine(handler, "login", unexported{"ci", secret.FromString(bravo)})
		if first != second {
			t.Errorf("output depends on the content: got %q and %q, want the same", first, second)
		}
		if strings.Contains(first, alpha) {
			t.Errorf("output %q holds the content", first)
		}
	}
}

func TestLogValueIsThePlaceholder(t *testing.T) {
	t.Parallel()
	got := secret.New([]byte(alpha)).LogValue()
	if got.Kind() != slog.KindString || got.String() != "[redacted]" {
		t.Errorf("LogValue: got %v %q, want String %q", got.Kind(), got.String(), "[redacted]")
	}
}

func TestErrorsMadeWithAValueShowOnlyThePlaceholder(t *testing.T) {
	t.Parallel()
	const code fail.Code = "test.login"
	v := secret.New([]byte(alpha))
	if got, want := fail.Newf(code, "login with %v failed", v).Error(), "test.login: login with [redacted] failed"; got != want {
		t.Errorf("fail.Newf: got %q, want %q", got, want)
	}
}

func TestUnmarshalJSONReadsAString(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		json string
		want string
	}{
		{"plain string", `"fixture-token"`, "fixture-token"},
		{"escapes", `"aA\n\"\\\/"`, "aA\n\"\\/"},
		{"empty string", `""`, ""},
		{"surrounding white space", " \t\r\n\"x\" \n", "x"},
		{"multi-byte", `"żółw"`, "żółw"},
		{"surrogate pair", `"😀"`, "\U0001F600"},
		{"placeholder inside a longer string", `"[redacted]x"`, "[redacted]x"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var v secret.Value
			if err := v.UnmarshalJSON([]byte(test.json)); err != nil {
				t.Fatalf("UnmarshalJSON(%s): %v", test.json, err)
			}
			if got := string(v.Reveal()); got != test.want {
				t.Errorf("UnmarshalJSON(%s): got %q, want %q", test.json, got, test.want)
			}
		})
	}
}

func TestUnmarshalJSONRefusesWhatIsNotAString(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		json string
		code fail.Code
	}{
		{"number", `42`, secret.CodeNotAString},
		{"true", `true`, secret.CodeNotAString},
		{"object", `{"token":"fixture-leak"}`, secret.CodeNotAString},
		{"array", `["fixture-leak"]`, secret.CodeNotAString},
		{"unterminated string", `"fixture-leak`, secret.CodeNotAString},
		{"bad escape", `"fixture-leak\q"`, secret.CodeNotAString},
		{"two values", `"fixture-leak" "x"`, secret.CodeNotAString},
		{"empty input", ``, secret.CodeNotAString},
		{"bare word", `fixture-leak`, secret.CodeNotAString},
		{"control character", "\"fixture-leak\x01\"", secret.CodeNotAString},
		{"the placeholder", `"[redacted]"`, secret.CodePlaceholder},
		{"the placeholder, escaped", `"[redacted]"`, secret.CodePlaceholder},
		{"the placeholder, partly escaped", `"[redacted]"`, secret.CodePlaceholder},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			v := secret.New([]byte(alpha))
			err := v.UnmarshalJSON([]byte(test.json))
			if got := fail.CodeOf(err); got != test.code {
				t.Fatalf("UnmarshalJSON(%s): code: got %q, want %q", test.json, got, test.code)
			}
			if strings.Contains(err.Error(), "fixture-leak") {
				t.Errorf("UnmarshalJSON(%s): error %q repeats the input", test.json, err)
			}
			if got, want := string(v.Reveal()), alpha; got != want {
				t.Errorf("Value after a refused input: got %q, want %q", got, want)
			}
		})
	}
}

func TestUnmarshalJSONOfNullLeavesTheValue(t *testing.T) {
	t.Parallel()
	for _, input := range []string{`null`, ` null `} {
		v := secret.New([]byte(alpha))
		if err := v.UnmarshalJSON([]byte(input)); err != nil {
			t.Fatalf("UnmarshalJSON(%q): %v", input, err)
		}
		if got, want := string(v.Reveal()), alpha; got != want {
			t.Errorf("UnmarshalJSON(%q): got %q, want %q", input, got, want)
		}
	}
}

func TestUnmarshalJSONKeepsItsOwnCopy(t *testing.T) {
	t.Parallel()
	input := []byte(`"fixture-token"`)
	var v secret.Value
	if err := v.UnmarshalJSON(input); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	clear(input)
	if got, want := string(v.Reveal()), "fixture-token"; got != want {
		t.Errorf("Reveal after the caller cleared its input: got %q, want %q", got, want)
	}
}

func TestJSONDecodesAStructField(t *testing.T) {
	t.Parallel()
	type response struct {
		Token   secret.Value `json:"token"`
		Expires string       `json:"expires_at"`
	}
	tests := []struct {
		name  string
		json  string
		token string
		code  fail.Code
	}{
		{"string", `{"token":"fixture-token","expires_at":"later"}`, "fixture-token", ""},
		{"null", `{"token":null,"expires_at":"later"}`, "", ""},
		{"missing", `{"expires_at":"later"}`, "", ""},
		{"number", `{"token":7,"expires_at":"later"}`, "", secret.CodeNotAString},
		{"marshalled secret", `{"token":"[redacted]","expires_at":"later"}`, "", secret.CodePlaceholder},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var got response
			err := json.Unmarshal([]byte(test.json), &got)
			if code := fail.CodeOf(err); code != test.code {
				t.Fatalf("Unmarshal: code: got %q, want %q (%v)", code, test.code, err)
			}
			if token := string(got.Token.Reveal()); token != test.token {
				t.Errorf("Token: got %q, want %q", token, test.token)
			}
		})
	}
}

func TestMarshalledValueDoesNotDecodeAsASecret(t *testing.T) {
	t.Parallel()
	encoded, err := json.Marshal(secret.New([]byte(alpha)))
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var decoded secret.Value
	if got, want := fail.CodeOf(decoded.UnmarshalJSON(encoded)), secret.CodePlaceholder; got != want {
		t.Errorf("UnmarshalJSON of a marshalled Value: code: got %q, want %q", got, want)
	}
}

// TestConcurrentUseSeesWholeContentOrNothing reads, compares and wipes one
// Value from several goroutines; run with -race. Every read sees either the
// whole content or nothing, and once all are done the Value is empty.
func TestConcurrentUseSeesWholeContentOrNothing(t *testing.T) {
	t.Parallel()
	v := secret.New([]byte(alpha))
	const readers = 8
	seen := make([]string, readers)
	var group sync.WaitGroup
	for i := range readers {
		group.Go(func() {
			seen[i] = string(v.Reveal())
			// Equal and IsEmpty run for the race detector; their answer
			// depends on whether Wipe ran first.
			_ = v.Equal(secret.FromString(alpha))
			_ = v.IsEmpty()
		})
	}
	group.Go(v.Wipe)
	group.Wait()
	for i := range readers {
		if seen[i] != alpha && seen[i] != "" {
			t.Errorf("reader %d: Reveal: got %q, want %q or nothing", i, seen[i], alpha)
		}
	}
	if got, want := v.IsEmpty(), true; got != want {
		t.Errorf("IsEmpty after Wipe: got %t, want %t", got, want)
	}
}
