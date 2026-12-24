// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// leadsItsSession reports whether the process leads a session: a launcher
// that a recording started does (system.runTest), one started by hand in a
// terminal's session does not, and ends nothing but its own binary.
func leadsItsSession(pid int) bool {
	session, _, errno := syscall.RawSyscall(syscall.SYS_GETSID, 0, 0, 0)
	return errno == 0 && int(session) == pid
}

// exiting is the kernel's mark of a process that is ending (PF_EXITING),
// among the flags of its /proc/<pid>/stat. It is set before the process's
// files are closed, and stays until the process is reaped.
const exiting = 0x4

// ending reports whether the kernel is ending a process, or has ended it and
// nobody has reaped it yet. One that is not there, or of which the kernel
// shows nothing, is not said to be ending.
func ending(pid int) bool {
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	// "<pid> (<name>) <state> <parent> <group> <session> <terminal> <its
	// group> <flags> ...", counted from the name's end as in sessionOf.
	fields := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
	if len(fields) < 7 {
		return false
	}
	flags, err := strconv.ParseUint(fields[6], 10, 64)
	return err == nil && flags&exiting != 0
}

// launch is the launcher: it runs the binary with the launcher's own
// directory, environment and output, passes on the signals that ask a
// process to end (those that end any other subcommand are the binary's to
// answer here), and writes the report when the binary has ended. A binary
// that failed ends the launcher with a failure it does not print: what the
// binary printed is the message.
//
// A launcher that is told to end (the kernel tells it when the recorder
// ends, however that ends: system.runTest) has nobody left to end what its
// test leaves running, which the recorder does for a test that ends while
// it lives. So such a launcher starts no binary where none runs yet, and
// when its binary has ended it ends whatever else is left of its session,
// if it leads one. ctx ends when the launcher is told to end.
//
// Whether it was told is not read from ctx alone once the binary has
// ended: another goroutine cancels ctx a moment after the signal arrives,
// and a binary the launcher passed the signal on to may have ended before
// that moment, or one may have ended on its own as the recorder did (a
// holder, whose input ends with the recorder). A launcher that passed on a
// signal to end was told, and one whose recorder is ending or is no longer
// its parent has outlived it, told yet or not: the kernel marks a process
// that ends, then closes its files, which ends a holder's input, then hands
// its children to a new parent, and sends them the word last.
func launch(ctx context.Context, args []string, stderr io.Writer) error {
	if len(args) < 2 {
		return fail.New(entry.CodeUsage, "launch takes the file of its report and a binary with its arguments; a recording starts it, nobody else")
	}
	report, binary := args[0], args[1]
	// The process that started the launcher: the recorder, while it lives.
	recorder := os.Getppid()
	// Where the kernel must kill for memory and kills one process, it takes
	// a test first: a test that was killed is recorded again alone, the
	// tests' database server and the recorder, in the same container,
	// cannot be. Raising its own score needs no right, and what the
	// launcher starts inherits it.
	_ = os.WriteFile("/proc/self/oom_score_adj", []byte(oomScoreOfATest), 0o644)
	// The binary ends with the launcher, however the launcher ends: the
	// kernel kills it when the thread that started it does (Pdeathsig), so
	// that thread stays this goroutine's for good.
	runtime.LockOSThread()
	asked := make(chan os.Signal, 8)
	signal.Notify(asked, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGINT)
	if ctx.Err() != nil {
		// Told to end before the binary runs: whoever started the launcher
		// is gone, and nobody waits for the test.
		signal.Stop(asked)
		return fail.New(codeProgram, "told to end before "+binary+" was started")
	}
	// The binary reads what the launcher reads: nothing for a test, whose
	// launcher the recorder starts on the null device (system.runTest), and
	// for a package's holder the pipe whose end ends the hold (hold.go).
	process, err := os.StartProcess(binary, args[1:], &os.ProcAttr{
		Files: []*os.File{os.Stdin, os.Stdout, os.Stderr},
		Sys:   &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL},
	})
	if err != nil {
		signal.Stop(asked)
		return fail.Wrap(err, codeProgram, "start "+binary)
	}
	// told is set once a signal to end has been passed on; it is read once
	// the passing has stopped.
	told := false
	var passing sync.WaitGroup
	passing.Go(func() {
		done := ctx.Done()
		for {
			select {
			case sig, open := <-asked:
				if !open {
					return
				}
				told = told || sig != syscall.SIGQUIT
				_ = process.Signal(sig)
			case <-done:
				// ctx ends on the same signals: one that came before asked
				// listened reached ctx alone, and is passed on here, once.
				done = nil
				if !told {
					told = true
					_ = process.Signal(syscall.SIGTERM)
				}
			}
		}
	})
	state, err := process.Wait()
	signal.Stop(asked)
	close(asked)
	passing.Wait()
	// Whether the recorder is ending is asked before whether it is the parent
	// still: one that was gone when it was asked has handed the launcher on.
	if own := os.Getpid(); (told || ctx.Err() != nil || ending(recorder) || os.Getppid() != recorder) && leadsItsSession(own) {
		// Told to end, or the recorder is gone or going: what the binary left
		// running in the launcher's session is ended here, since the recorder
		// will not come to it. The launcher lives, so the session's id is no
		// other session's.
		endSession(own)
	}
	if err != nil {
		return fail.Wrap(err, codeProgram, "wait for "+binary)
	}
	said := launched{Failed: !state.Success()}
	if used, ok := state.SysUsage().(*syscall.Rusage); ok {
		said.PeakKiB = used.Maxrss
		said.CPUMillis = (used.Utime.Nano() + used.Stime.Nano()) / int64(time.Millisecond)
	}
	if status, ok := state.Sys().(syscall.WaitStatus); ok {
		said.Killed = status.Signaled() && status.Signal() == syscall.SIGKILL
	}
	if err := writeLaunched(report, said); err != nil {
		_, _ = io.WriteString(stderr, "testimpact launch: "+err.Error()+"\n")
	}
	if said.Failed {
		return fail.New(entry.CodeReported, binary+" failed")
	}
	return nil
}
