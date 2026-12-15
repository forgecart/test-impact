// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"

	"github.com/forgecart/test-impact/internal/fail"
)

// launchedHolder is a holder's process, started through a launcher as a
// test's binary is (launch.go, system.runTest): in a session of its own,
// so that what it starts can be told from every other process and ended
// with it, and told to end when the recorder ends however that ends. The
// launcher passes the signal on to the holder and ends what is left of its
// session (launch); the holder's input, a pipe only the recorder writes to,
// ends then too.
type launchedHolder struct {
	// done is closed once the launcher has been reaped; result says how
	// the holder ended.
	done   chan struct{}
	result testEnd
	// input is the holder's standard input; cancel stops the launcher.
	input  io.WriteCloser
	cancel context.CancelFunc
	// errors keeps the last of the holder's error output.
	errors outputTail
}

func (s *system) startHolder(call testCall, line func(string)) (holderProcess, error) {
	self, err := ownProgram()
	if err != nil {
		return nil, fail.Wrap(err, codeProgram, "find this command's own file, which launches the holder")
	}
	h := &launchedHolder{done: make(chan struct{})}
	started := make(chan error, 1)
	go h.run(self, call, &lineWriter{line: line}, started)
	if err := <-started; err != nil {
		return nil, err
	}
	return h, nil
}

// run starts the launcher, says on started whether it runs, and waits for
// it. The kernel tells the launcher to end when the thread that started it
// ends (Pdeathsig), so this goroutine keeps its thread until the launcher
// has been reaped: the whole hold long.
func (h *launchedHolder) run(self string, call testCall, out io.Writer, started chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(h.done)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	report := filepath.Join(call.scratch, launchedFileName)
	_ = os.Remove(report)
	command := exec.CommandContext(ctx, self, launchArgs(report, call.binary, call.args)...)
	command.Dir = call.dir
	command.Env = append(os.Environ(), call.env...)
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Pdeathsig: syscall.SIGTERM}
	// Stopped as a test past its limit is: the launcher passes SIGQUIT on,
	// a Go binary prints every goroutine, and programWaitDelay later the
	// launcher is killed, and the holder with it.
	command.Cancel = func() error { return command.Process.Signal(syscall.SIGQUIT) }
	command.WaitDelay = programWaitDelay
	command.Stdout, command.Stderr = out, &h.errors
	input, err := command.StdinPipe()
	if err == nil {
		err = command.Start()
	}
	if err != nil {
		h.result = testEnd{err: err}
		started <- fail.Wrap(err, codeProgram, "start the holder "+call.binary)
		return
	}
	h.input, h.cancel = input, cancel
	started <- nil
	// What the holder left running when it ended is ended before the
	// launcher is reaped, as for a test (system.runTest): until then the
	// session's id is no other session's.
	pid := command.Process.Pid
	left := 0
	if exited(pid) {
		left = endSession(pid)
	}
	err = command.Wait()
	h.result = testEnd{printed: h.errors.kept, err: err, left: left}
	if said, ok := readLaunched(report); ok {
		h.result.killed = said.Killed
	} else if state := command.ProcessState; state != nil {
		if status, ok := state.Sys().(syscall.WaitStatus); ok {
			h.result.killed = status.Signaled() && status.Signal() == syscall.SIGKILL
		}
	}
}

func (h *launchedHolder) ended() <-chan struct{} { return h.done }

func (h *launchedHolder) closeInput() { _ = h.input.Close() }

func (h *launchedHolder) stop() { h.cancel() }

func (h *launchedHolder) end() testEnd {
	<-h.done
	return h.result
}
