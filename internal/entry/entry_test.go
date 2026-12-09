// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package entry_test

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

func TestRunExitCodes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		err        error
		wantCode   int
		wantStderr string
	}{
		{"success", nil, entry.ExitOK, ""},
		{"usage", fail.New(entry.CodeUsage, "unknown mode"), entry.ExitUsage, "demo: entry.usage: unknown mode\n"},
		{"not built", fail.New(entry.CodeNotBuilt, "no body"), entry.ExitNotBuilt, "demo: entry.not_built: no body\n"},
		{
			"wrapped usage keeps its exit code",
			fail.Wrap(fail.New(entry.CodeUsage, "bad flag"), "demo.start", "parse"),
			entry.ExitUsage,
			"demo: demo.start: parse: entry.usage: bad flag\n",
		},
		{"other failure", fail.New("demo.broken", "disk full"), entry.ExitFailure, "demo: demo.broken: disk full\n"},
		{"foreign error", context.Canceled, entry.ExitFailure, "demo: context canceled\n"},
		{"reported usage", fail.Wrap(fail.New(entry.CodeUsage, "bad flag"), entry.CodeReported, ""), entry.ExitUsage, ""},
		{"reported not built", fail.Wrap(fail.New(entry.CodeNotBuilt, "no body"), entry.CodeReported, ""), entry.ExitNotBuilt, ""},
		{"reported failure", fail.New(entry.CodeReported, "written"), entry.ExitFailure, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr bytes.Buffer
			body := func(context.Context, []string, io.Writer, io.Writer) error { return tc.err }

			got := entry.Run(t.Context(), "demo", body, nil, &stdout, &stderr)

			if got != tc.wantCode {
				t.Errorf("exit code = %d, want %d", got, tc.wantCode)
			}
			if stderr.String() != tc.wantStderr {
				t.Errorf("stderr = %q, want %q", stderr.String(), tc.wantStderr)
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want empty", stdout.String())
			}
		})
	}
}

func TestRunPassesArgumentsAndContext(t *testing.T) {
	t.Parallel()

	type ctxKey struct{}
	ctx := context.WithValue(t.Context(), ctxKey{}, "marker")
	var gotArgs []string
	var gotMarker any
	body := func(ctx context.Context, args []string, stdout, _ io.Writer) error {
		gotArgs = args
		gotMarker = ctx.Value(ctxKey{})
		_, err := io.WriteString(stdout, "done\n")
		return err
	}
	var stdout, stderr bytes.Buffer

	code := entry.Run(ctx, "demo", body, []string{"ctrl", "--dry"}, &stdout, &stderr)

	if code != entry.ExitOK {
		t.Fatalf("exit code = %d, want %d (stderr %q)", code, entry.ExitOK, stderr.String())
	}
	if strings.Join(gotArgs, " ") != "ctrl --dry" {
		t.Errorf("args = %q, want [ctrl --dry]", gotArgs)
	}
	if gotMarker != "marker" {
		t.Errorf("context value = %v, want the caller's context", gotMarker)
	}
	if stdout.String() != "done\n" {
		t.Errorf("stdout = %q, want %q", stdout.String(), "done\n")
	}
}

func TestRunAnswersVersionWithoutCallingBody(t *testing.T) {
	t.Parallel()

	called := false
	body := func(context.Context, []string, io.Writer, io.Writer) error {
		called = true
		return nil
	}
	var stdout, stderr bytes.Buffer

	code := entry.Run(t.Context(), "demo", body, []string{"version"}, &stdout, &stderr)

	if code != entry.ExitOK {
		t.Errorf("exit code = %d, want %d", code, entry.ExitOK)
	}
	if called {
		t.Errorf("body was called for \"version\"")
	}
	if want := "demo " + entry.Revision() + "\n"; stdout.String() != want {
		t.Errorf("stdout = %q, want %q", stdout.String(), want)
	}
}

func TestRevisionIsNeverEmpty(t *testing.T) {
	t.Parallel()

	// A test binary records no VCS revision, so the documented fallback applies.
	if got := entry.Revision(); got != "unknown" {
		t.Errorf("Revision() = %q, want \"unknown\" in a test binary", got)
	}
}
