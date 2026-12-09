// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"os"

	"github.com/forgecart/test-impact/internal/fail"
)

// A recording starts each test's binary through a launcher: this command
// itself, as "testimpact launch <report> <binary> <arguments>", a process
// that only starts the binary, waits for it and writes what the kernel
// says the binary used.
//
// The launcher is there for the memory. The kernel counts into the peak
// memory of a process (ru_maxrss) the peak of the address space it had
// before it called exec (exec_mmap, setmax_mm_hiwater_rss), and a process
// Go starts shares its parent's address space until then (clone with
// CLONE_VM). Started by the recorder itself, every test's peak was the
// recorder's own, hundreds of MiB once it has folded the first profiles,
// where the test held far less. Started by the launcher, a process of a few
// MiB, a test's peak is its own from those few MiB up.

// launchedFileName is the launcher's report in a test's lane directory.
const launchedFileName = "launched.json"

// launched is what the launcher says of the binary it ran.
type launched struct {
	// PeakKiB is the most memory one process held, the binary or a process
	// it started and waited for; CPUMillis the processor time of them all,
	// user and system.
	PeakKiB   int64 `json:"peakKiB"`
	CPUMillis int64 `json:"cpuMillis"`
	// Failed is set for a binary that did not end with success; Killed for
	// one a kill signal ended.
	Failed bool `json:"failed,omitempty"`
	Killed bool `json:"killed,omitempty"`
}

// launchArgs are the arguments that make this command the launcher of a
// test's binary.
func launchArgs(report, binary string, args []string) []string {
	return append([]string{"launch", report, binary}, args...)
}

// readLaunched reads a launcher's report. ok is false where the launcher
// left none whole: it was killed, or the binary could not be started.
func readLaunched(file string) (report launched, ok bool) {
	data, err := os.ReadFile(file)
	if err != nil {
		return launched{}, false
	}
	if err := json.Unmarshal(data, &report); err != nil {
		return launched{}, false
	}
	return report, true
}

// writeLaunched writes a launcher's report.
func writeLaunched(file string, report launched) error {
	data, err := json.Marshal(report)
	if err != nil {
		return fail.Wrap(err, codeProgram, "write the launcher's report")
	}
	// Written beside its place and renamed into it: a report that is there
	// is whole.
	part := file + ".part"
	if err := os.WriteFile(part, data, 0o600); err != nil {
		return fail.Wrap(err, codeProgram, "write the launcher's report")
	}
	if err := os.Rename(part, file); err != nil {
		return fail.Wrap(err, codeProgram, "write the launcher's report")
	}
	return nil
}
