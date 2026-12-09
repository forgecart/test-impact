// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package main

import (
	"context"

	"github.com/forgecart/test-impact/internal/fail"
)

// runTest starts no test off Linux. A recording runs each test's binary in
// a session of its own that ends with the recorder (Pdeathsig), and ends
// what the test left running through handles of its processes (pidfd) after
// waiting for the binary without reaping it (waitid): system_linux.go. Off
// Linux, record refuses before it starts any test (watch_other.go).
func (*system) runTest(_ context.Context, call testCall) testEnd {
	return testEnd{err: fail.New(codeProgram, "record runs on Linux only: the test in "+call.dir+" was not started")}
}
