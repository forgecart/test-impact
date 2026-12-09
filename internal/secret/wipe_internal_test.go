// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package secret

import (
	"bytes"
	"testing"
)

// TestWipeOverwritesTheHeldBytes looks at the bytes the Value held before
// Wipe: they are zeros afterwards, not merely dropped.
func TestWipeOverwritesTheHeldBytes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// make takes the subtest's t: a failure there must end the
		// subtest's goroutine, not call the parent's FailNow.
		make func(t *testing.T) Value
	}{
		{"New", func(*testing.T) Value { return New([]byte("fixture")) }},
		{"FromString", func(*testing.T) Value { return FromString("fixture") }},
		{"UnmarshalJSON", func(t *testing.T) Value {
			t.Helper()
			var v Value
			if err := v.UnmarshalJSON([]byte(`"fixture"`)); err != nil {
				t.Fatalf("UnmarshalJSON: %v", err)
			}
			return v
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			v := test.make(t)
			held := v.held().content
			if got, want := string(held), "fixture"; got != want {
				t.Fatalf("held before Wipe: got %q, want %q", got, want)
			}
			v.Wipe()
			if got, want := held, make([]byte, len("fixture")); !bytes.Equal(got, want) {
				t.Errorf("held after Wipe: got %v, want %v", got, want)
			}
			if got := v.held().content; got != nil {
				t.Errorf("content after Wipe: got %v, want nil", got)
			}
		})
	}
}

// TestRevealIsNotTheHeldSlice checks that Reveal's copy does not share
// storage with what the Value holds.
func TestRevealIsNotTheHeldSlice(t *testing.T) {
	t.Parallel()
	v := New([]byte("fixture"))
	revealed := v.Reveal()
	if got, want := &revealed[0] == &v.held().content[0], false; got != want {
		t.Errorf("Reveal shares the held storage: got %t, want %t", got, want)
	}
}
