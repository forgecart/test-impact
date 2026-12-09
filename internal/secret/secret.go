// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

// Package secret holds secret bytes, such as a token, a password or a
// private key, so that they do not reach a log line, an error text or any
// other output by accident.
//
// A Value shows the fixed text [redacted] however it is printed: String,
// GoString, every fmt verb, encoding/json, encoding/xml and every other
// encoder that uses encoding.TextMarshaler, and log/slog; encoding/gob
// refuses it. When fmt refuses the verb (%w outside Errorf, %p of a Value),
// it prints the fields by reflection, which show no content. That holds as well
// when the Value sits inside a struct, a slice or a map that is printed, and
// when it sits in an unexported field, where fmt cannot call its methods and
// walks its fields by reflection instead: the content is held behind a
// function value, which fmt prints as a code address only. (Held behind a
// pointer it would leak: for a verb that does not fit a pointer, such as %s,
// fmt prints what the pointer points to.)
//
// Reveal is the one way to get the content out. What Reveal returns must
// not flow straight into a log call, an fmt formatting call, a fail message
// or an error text, and a field, parameter or variable whose name says it
// holds a secret has this type rather than string or []byte.
//
// Values are not comparable with ==; Equal compares in constant time.
package secret

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"sync"

	"github.com/forgecart/test-impact/internal/fail"
)

// Placeholder is the text a Value shows wherever it is printed, marshalled or
// logged, whatever it holds.
const Placeholder = "[redacted]"

const (
	// CodeNotAString is returned by UnmarshalJSON for JSON that is not a
	// string, or is not valid JSON.
	CodeNotAString fail.Code = "secret.not_a_string"
	// CodePlaceholder is returned by UnmarshalJSON for the string
	// [redacted]: that is what a marshalled Value shows, so the JSON came
	// from printing a secret, not from the secret itself.
	CodePlaceholder fail.Code = "secret.placeholder"
)

// box holds the content of a Value and every copy of it.
type box struct {
	mu      sync.Mutex
	content []byte
}

// Value holds secret bytes. The zero Value holds nothing. A copy of a Value
// shares its content with the original: Wipe on either empties both. A Value
// is safe for use by several goroutines.
type Value struct {
	// held returns the content's box. A function value, unlike a pointer,
	// is never followed by fmt or by reflection-based printers.
	held func() *box
}

// hold returns a Value that holds content itself, not a copy.
func hold(content []byte) Value {
	b := &box{content: content}
	return Value{held: func() *box { return b }}
}

// New returns a Value that holds a copy of content. The caller may clear its
// own slice afterwards.
func New(content []byte) Value {
	return hold(bytes.Clone(content))
}

// FromString returns a Value that holds a copy of content. A Go string cannot
// be wiped, so content stays in memory until the garbage collector reuses
// it; prefer New when the secret arrives as bytes.
func FromString(content string) Value {
	return hold([]byte(content))
}

// Reveal returns a copy of the content, or nil when the Value holds nothing.
// It is the only way to read the content. The copy is the caller's: clear it
// when done, since Wipe does not reach it.
func (v Value) Reveal() []byte {
	if v.held == nil {
		return nil
	}
	b := v.held()
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.content) == 0 {
		return nil
	}
	return bytes.Clone(b.content)
}

// Wipe overwrites the content with zeros and empties the Value and every copy
// of it. Copies that Reveal handed out are not reached. Wipe on a Value that
// holds nothing does nothing.
func (v Value) Wipe() {
	if v.held == nil {
		return
	}
	b := v.held()
	b.mu.Lock()
	defer b.mu.Unlock()
	clear(b.content)
	b.content = nil
}

// IsEmpty reports whether the Value holds no bytes: the zero Value, a Value
// made from empty content, and a wiped Value.
func (v Value) IsEmpty() bool {
	content := v.Reveal()
	defer clear(content)
	return len(content) == 0
}

// Equal reports whether v and other hold the same bytes. Its running time
// depends on the lengths of the two contents, never on the bytes themselves.
func (v Value) Equal(other Value) bool {
	mine, theirs := v.Reveal(), other.Reveal()
	defer clear(mine)
	defer clear(theirs)
	return subtle.ConstantTimeCompare(mine, theirs) == 1
}

// String returns Placeholder.
func (Value) String() string { return Placeholder }

// GoString returns Placeholder, so %#v does not show the content either.
func (Value) GoString() string { return Placeholder }

// Format writes Placeholder for every verb and ignores width, precision and
// flags, so no verb (%x, %d, %q, %#v and the rest) shows the content.
func (Value) Format(f fmt.State, _ rune) {
	_, _ = io.WriteString(f, Placeholder)
}

// MarshalJSON returns Placeholder as a JSON string.
func (Value) MarshalJSON() ([]byte, error) {
	return []byte(`"` + Placeholder + `"`), nil
}

// MarshalText returns Placeholder, for encoding/xml and every other encoder
// that uses encoding.TextMarshaler. (encoding/gob does not use it: it refuses
// a Value, which has no exported fields.)
func (Value) MarshalText() ([]byte, error) {
	return []byte(Placeholder), nil
}

// LogValue returns Placeholder as the value log/slog records.
func (Value) LogValue() slog.Value {
	return slog.StringValue(Placeholder)
}

// UnmarshalJSON sets v to the content of a JSON string, so that a secret in a
// response body (an installation token, say) is decoded straight into a
// Value. JSON null leaves v unchanged, as encoding/json does for other types.
// Any other JSON is refused with CodeNotAString, and the string [redacted]
// with CodePlaceholder. An error never repeats the input. The decoder may
// leave copies of the input that cannot be wiped.
func (v *Value) UnmarshalJSON(data []byte) error {
	if string(bytes.Trim(data, " \t\r\n")) == "null" {
		return nil
	}
	var content jsonText
	if err := json.Unmarshal(data, &content); err != nil {
		// The decoder's own error can quote a character of the input,
		// so it is not wrapped.
		return fail.New(CodeNotAString, "a secret in JSON must be a JSON string; the input is not repeated here")
	}
	if string(content) == Placeholder {
		return fail.New(CodePlaceholder, "the JSON string is "+Placeholder+", which is what a marshalled secret shows, not a secret")
	}
	*v = hold(content)
	return nil
}

// jsonText receives the unquoted bytes of a JSON string from encoding/json,
// without making a Go string of them.
type jsonText []byte

// UnmarshalText keeps a copy of text: encoding/json may pass a slice of its
// own input.
func (t *jsonText) UnmarshalText(text []byte) error {
	*t = bytes.Clone(text)
	return nil
}
