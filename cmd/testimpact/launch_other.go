// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package main

import (
	"context"
	"io"

	"github.com/forgecart/test-impact/internal/fail"
)

// launch starts no binary off Linux: the launcher is a recording's own
// (system.runTest), and it measures and ends its binary through what only
// Linux offers here (launch_linux.go).
func launch(_ context.Context, _ []string, _ io.Writer) error {
	return fail.New(codeProgram, "launch runs on Linux only: a recording starts it, and record runs on Linux only")
}
