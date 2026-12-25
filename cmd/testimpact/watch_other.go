// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package main

import "github.com/forgecart/test-impact/internal/fail"

// watcher watches nothing off Linux: a recording learns which files each
// test opened from the kernel's notices of opens (inotify, watch_linux.go),
// which only Linux has, so record refuses before it starts any test.
type watcher struct{}

// newWatcher refuses: without the notices no test's record could say which
// files the test opened.
func newWatcher(_ string, _, _ []string) (*watcher, error) {
	return nil, fail.New(codeWatch, "record runs on Linux only: it learns which files each test opens from inotify, which only Linux has")
}

// drain has nothing to read.
func (*watcher) drain(_ func(file string), _ func()) {}

// close has nothing to close.
func (*watcher) close() {}
