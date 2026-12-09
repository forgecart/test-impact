// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/forgecart/test-impact/internal/fail"
)

// oomScoreOfATest is what the kernel is told of a test's processes: where
// it must kill for memory and kills one process, it takes one of them
// first (launch_linux.go says why).
const oomScoreOfATest = "1000"

// runTest runs the test's binary through a launcher (launch.go): this
// command itself, started in a session of its own, which starts the binary
// and reports what the kernel says it used.
func (s *system) runTest(ctx context.Context, call testCall) testEnd {
	self, err := ownProgram()
	if err != nil {
		return testEnd{err: fail.Wrap(err, codeProgram, "find this command's own file, which launches each test")}
	}
	// The launcher is told to end when the recorder does, however the
	// recorder ends (Pdeathsig): in a session of its own no hangup of the
	// recorder's terminal reaches it. The kernel sends that word when the
	// thread that started the launcher ends, so the thread stays this
	// goroutine's until the launcher has been waited for.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	report := filepath.Join(call.scratch, launchedFileName)
	_ = os.Remove(report)
	// The binary writes its coverage profile into a pipe, from which the
	// recorder carries it to the profile's file (carry.go).
	args := call.args
	var profile *carrying
	if at := slices.IndexFunc(args, func(arg string) bool { return strings.HasPrefix(arg, profileFlag) }); at >= 0 {
		if carried, ok := startCarrying(call.scratch, strings.TrimPrefix(args[at], profileFlag), s.pause); ok {
			profile = carried
			args = slices.Clone(args)
			args[at] = profileFlag + carried.pipe
		}
	}
	command := exec.CommandContext(ctx, self, launchArgs(report, call.binary, args)...)
	command.Dir = call.dir
	command.Env = append(os.Environ(), call.env...)
	// The launcher leads a session of its own: the test and whatever it
	// starts stay in that session, so its processes can be told from every
	// other test's (sessions) and ended with it.
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Pdeathsig: syscall.SIGTERM}
	// As output does: a binary whose context ends prints every goroutine;
	// the launcher passes the signal on.
	command.Cancel = func() error { return command.Process.Signal(syscall.SIGQUIT) }
	command.WaitDelay = programWaitDelay
	var printed bytes.Buffer
	command.Stdout, command.Stderr = &printed, &printed
	if err := command.Start(); err != nil {
		if profile != nil {
			_ = profile.end(s.clock, 0)
		}
		return testEnd{err: err}
	}
	pid := command.Process.Pid
	if call.started != nil {
		call.started(pid)
	}
	// What the test leaves running when its binary has ended (servers a
	// binary started that was killed or stopped at its limit, each in a
	// process group of its own; the binary itself, where
	// the launcher was killed) would hold memory beside the tests after it
	// and open files that are no test's: it is ended here, before the
	// launcher is reaped. Until then the kernel keeps the launcher's id,
	// and with it the session's, from any other process, so the signal
	// reaches no process of another test.
	left := 0
	if exited(pid) {
		left = endSession(pid)
	}
	err = command.Wait()
	end := testEnd{printed: printed.Bytes(), err: err, left: left}
	if profile != nil {
		// A profile that did not arrive whole is no profile of a test that
		// passed: the test counts as failed, and is recorded again alone or
		// held as failed and always selected.
		if carried := profile.end(s.clock, programWaitDelay); carried != nil {
			end.cut = true
			if end.err == nil {
				end.err = carried
			}
		}
	}
	if said, ok := readLaunched(report); ok {
		end.peakKiB, end.cpuMillis, end.killed = said.PeakKiB, said.CPUMillis, said.Killed
		return end
	}
	// No report: the launcher was killed, or could not start the binary.
	// The processor time is the launcher's with what it waited for; the
	// peak memory the kernel says of the launcher is the recorder's own
	// (launch.go) and is left out.
	if state := command.ProcessState; state != nil {
		if used, ok := state.SysUsage().(*syscall.Rusage); ok {
			end.cpuMillis = (used.Utime.Nano() + used.Stime.Nano()) / int64(time.Millisecond)
		}
		if status, ok := state.Sys().(syscall.WaitStatus); ok {
			end.killed = status.Signaled() && status.Signal() == syscall.SIGKILL
		}
	}
	return end
}

// ownProgram is the file this command runs from: the one the kernel holds
// for the running process, whatever has become of the path it was started
// by since (a build that replaced it), and where the kernel shows none, the
// path it was started by.
func ownProgram() (string, error) {
	const running = "/proc/self/exe"
	if _, err := os.Stat(running); err == nil {
		return running, nil
	}
	return os.Executable()
}

// The numbers of pidfd_open(2) and pidfd_send_signal(2), the same on every
// architecture since Linux has them (5.3 and 5.1).
const (
	sysPidfdOpen       = 434
	sysPidfdSendSignal = 424
)

// endOfSession kills a process, if it still is one of the session. The
// session's id is safe from reuse while its leader lives or is not reaped,
// a member's own id is not: the member may have ended since it was listed,
// and its id may be another process's by now. So the process is taken hold
// of first (a handle that names the process, not its id), then asked what
// session the id's process is of, and only then killed through the handle:
// a process of another session is never killed, whatever became of the id
// in between.
//
// Where no handle is to be had (a kernel from before it had them, a sandbox
// whose rules refuse the call), the process is asked for its session and
// then killed by its id: what the test left running is ended there too,
// with the moment between the question and the kill as it was before
// handles.
func endOfSession(pid, session int) bool {
	handle, _, errno := syscall.Syscall(sysPidfdOpen, uintptr(pid), 0, 0)
	switch {
	case errno == syscall.ESRCH:
		// Ended since it was listed.
		return false
	case errno != 0:
		return inSession(pid, session) && syscall.Kill(pid, syscall.SIGKILL) == nil
	}
	defer func() { _ = syscall.Close(int(handle)) }()
	if !inSession(pid, session) {
		return false
	}
	_, _, errno = syscall.Syscall6(sysPidfdSendSignal, handle, uintptr(syscall.SIGKILL), 0, 0, 0, 0)
	return errno == 0
}

// inSession reports whether the process with this id is of the session.
func inSession(pid, session int) bool {
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	of, ok := sessionOf(string(stat))
	return ok && of == session
}

// endSession kills every process of a session but its leader, and says how
// many: what a test left running when its binary ended.
func endSession(leader int) int {
	ended := 0
	for _, other := range sessions(os.DirFS("/"), map[int]bool{leader: true})[leader] {
		if other != leader && endOfSession(other, leader) {
			ended++
		}
	}
	return ended
}

// The arguments of waitid(2): wait for the process of an id (P_PID) to
// have exited (WEXITED) and leave it to be reaped later (WNOWAIT).
const (
	waitForPid    = 1
	waitExited    = 0x4
	waitLeaveItBe = 0x1000000
)

// exited waits until the process has ended and leaves it unreaped: its id
// stays its own until it is reaped. It reports false where the kernel would
// not wait for it.
func exited(pid int) bool {
	// The kernel writes what happened to the process here (siginfo_t, 128
	// bytes); nothing reads it.
	var info [128]byte
	for {
		_, _, errno := syscall.Syscall6(syscall.SYS_WAITID, waitForPid, uintptr(pid), uintptr(unsafe.Pointer(&info)), waitExited|waitLeaveItBe, 0, 0)
		if errno == syscall.EINTR {
			continue
		}
		return errno == 0
	}
}
