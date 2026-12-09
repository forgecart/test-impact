// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"flag"
	"fmt"
	"io"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// uses compares what the tests of two recordings used of their databases
// (testimpact.DiffUse). Recording some packages twice and comparing the maps
// shows how far one recording of a test stands for the next.
func uses(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("testimpact uses", flag.ContinueOnError)
	flags.SetOutput(stderr)
	first := flags.String("a", "", "the map of the first recording")
	second := flags.String("b", "", "the map of the second recording")
	if err := flags.Parse(args); err != nil {
		return fail.Wrap(err, entry.CodeUsage, "parse flags")
	}
	a, problem := readMap(*first)
	if a == nil {
		return fail.New(codeRead, problem)
	}
	b, problem := readMap(*second)
	if b == nil {
		return fail.New(codeRead, problem)
	}
	lines, compared := testimpact.DiffUse(a, b)
	_, _ = fmt.Fprintf(stdout, "testimpact: %d tests hold a database in both recordings; %d used the same of it, %d differ\n", compared, compared-len(lines), len(lines))
	for _, line := range lines {
		_, _ = fmt.Fprintf(stdout, "  %s\n", line)
	}
	return nil
}
