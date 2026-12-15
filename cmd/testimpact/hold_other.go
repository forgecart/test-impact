// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package main

import "github.com/forgecart/test-impact/internal/fail"

// startHolder starts no holder off Linux: record refuses before it starts
// any process of a test (watch_other.go), and a holder is started through
// the launcher a test's binary is started through (hold_linux.go).
func (*system) startHolder(call testCall, _ func(string)) (holderProcess, error) {
	return nil, fail.New(codeProgram, "record runs on Linux only: the holder in "+call.dir+" was not started")
}
