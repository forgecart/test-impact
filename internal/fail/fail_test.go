// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package fail_test

import (
	"context"
	"errors"
	"testing"

	"github.com/forgecart/test-impact/internal/fail"
)

const (
	codeOuter fail.Code = "test.outer"
	codeInner fail.Code = "test.inner"
)

func TestErrorText(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want string
	}{
		{"new", fail.New(codeOuter, "queue is closed"), "test.outer: queue is closed"},
		{"newf", fail.Newf(codeOuter, "task %d has no repository", 7), "test.outer: task 7 has no repository"},
		{
			"wrap",
			fail.Wrap(fail.New(codeInner, "row missing"), codeOuter, "load task"),
			"test.outer: load task: test.inner: row missing",
		},
		{"wrap nil cause", fail.Wrap(nil, codeOuter, "load task"), "test.outer: load task"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.err.Error(); got != tc.want {
				t.Errorf("Error() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCodeOf(t *testing.T) {
	t.Parallel()

	inner := fail.New(codeInner, "row missing")
	tests := []struct {
		name string
		err  error
		want fail.Code
	}{
		{"nil", nil, ""},
		{"foreign", context.Canceled, fail.Unknown},
		{"coded", inner, codeInner},
		{"outermost wins", fail.Wrap(inner, codeOuter, "load"), codeOuter},
		{"foreign wrapping coded", errors.Join(context.Canceled, inner), codeInner},
		{"coded wrapping foreign", fail.Wrap(context.Canceled, codeOuter, "wait"), codeOuter},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := fail.CodeOf(tc.err); got != tc.want {
				t.Errorf("CodeOf() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestHas(t *testing.T) {
	t.Parallel()

	inner := fail.New(codeInner, "row missing")
	outer := fail.Wrap(inner, codeOuter, "load")
	tests := []struct {
		name string
		err  error
		code fail.Code
		want bool
	}{
		{"nil", nil, codeOuter, false},
		{"own code", outer, codeOuter, true},
		{"cause code", outer, codeInner, true},
		{"absent code", inner, codeOuter, false},
		{"foreign", context.Canceled, codeOuter, false},
		{"foreign cause", fail.Wrap(context.Canceled, codeOuter, "wait"), codeInner, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := fail.Has(tc.err, tc.code); got != tc.want {
				t.Errorf("Has() = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestUnwrapKeepsCauseReachable(t *testing.T) {
	t.Parallel()

	err := fail.Wrap(context.DeadlineExceeded, codeOuter, "claim step")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("errors.Is(err, DeadlineExceeded) = false, want true")
	}
	if err.Code() != codeOuter {
		t.Errorf("Code() = %q, want %q", err.Code(), codeOuter)
	}
}
