// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/forgecart/test-impact/internal/clock"
	"github.com/forgecart/test-impact/internal/fail"
)

// programs are the programs the command starts: git, go and the test
// binaries it builds. The command's tests pass their own, and start none.
type programs interface {
	// output runs a program in dir to its end and returns what it printed:
	// its standard output, with its error output in it when both is set.
	// The error of a program that failed holds its error output.
	output(ctx context.Context, dir string, both bool, name string, args ...string) ([]byte, error)
	// stream runs a program in dir to its end with its output passed on.
	stream(ctx context.Context, dir string, stdout, stderr io.Writer, name string, args ...string) error
	// blob returns a file of a commit of the clone at root, nil when the
	// commit has none. An error is git not answering: no answer about the
	// file at all, which is not the answer that there is none.
	blob(ctx context.Context, root, rev, file string) ([]byte, error)
}

// testProcesses start the test binaries of a recording, one process for
// each test. The command's tests pass their own, and start none.
type testProcesses interface {
	// runTest runs one test's process to its end.
	runTest(ctx context.Context, call testCall) testEnd
	// startHolder starts the process of a package's holder (hold.go): its
	// binary, run for no test, that holds the kit's fixture for the
	// package's tests until its standard input ends. Each whole line it
	// writes to its standard output is handed to line as it comes.
	startHolder(call testCall, line func(string)) (holderProcess, error)
}

// testCall is one test's process.
type testCall struct {
	// dir is the directory the binary runs in: its package's.
	dir, binary string
	args        []string
	// env is added to the recorder's own environment; of a variable both
	// name, the process gets this one.
	env []string
	// started, where set, is called with the process's id once it runs.
	started func(pid int)
	// scratch is a directory of the test's own, for what its process
	// leaves the recorder beside its output.
	scratch string
}

// testEnd is how a test's process ended.
type testEnd struct {
	// printed is its output, the error output in it.
	printed []byte
	// err is set for a process that failed or could not be started.
	err error
	// peakKiB is the most memory one process held, the binary or a process
	// it started and waited for, in KiB as the kernel counted it.
	peakKiB int64
	// cpuMillis is the processor time of the binary and of the processes
	// it started and waited for, user and system.
	cpuMillis int64
	// killed is set for a process ended by a kill signal: the kernel's for
	// memory, or the recorder's own after its limit.
	killed bool
	// left counts the processes the test had started that still ran when
	// its binary ended, and that were ended with it.
	left int
	// cut is set where the coverage profile did not arrive whole in its
	// file (carry.go).
	cut bool
}

// system starts the programs.
type system struct {
	// clock bounds the wait for a test's coverage profile (carry.go).
	clock clock.Clock
	// The one "git cat-file --batch" that serves every file of a clone.
	root   string
	batch  *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
}

// pause waits for carryNap on the system's clock.
func (s *system) pause() {
	timer := s.clock.NewTimer(carryNap)
	<-timer.C()
}

// programWaitDelay is how long a program has, once its context ends or once
// it exited, before it is killed and its output is closed. A test binary
// left behind by a test's own servers would otherwise hold that output open
// and output would never return.
const programWaitDelay = 30 * time.Second

func (s *system) output(ctx context.Context, dir string, both bool, name string, args ...string) ([]byte, error) {
	command := exec.CommandContext(ctx, name, args...)
	command.Dir = dir
	// A program whose context ends is asked first to quit: a Go program, a
	// test binary among them, then prints every goroutine.
	command.Cancel = func() error { return command.Process.Signal(syscall.SIGQUIT) }
	command.WaitDelay = programWaitDelay
	if both {
		out, err := command.CombinedOutput()
		return out, err
	}
	var stderr bytes.Buffer
	command.Stderr = &stderr
	out, err := command.Output()
	if err != nil {
		return out, fail.Wrap(err, codeProgram, name+": "+strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func (s *system) stream(ctx context.Context, dir string, stdout, stderr io.Writer, name string, args ...string) error {
	command := exec.CommandContext(ctx, name, args...)
	command.Dir = dir
	command.Stdout, command.Stderr = stdout, stderr
	return command.Run()
}

func (s *system) blob(ctx context.Context, root, rev, file string) ([]byte, error) {
	if s.batch != nil && s.root != root {
		s.close()
	}
	if s.batch == nil {
		// -z: a name ends at a NUL, so one with a newline in it comes whole.
		command := exec.CommandContext(ctx, "git", "cat-file", "--batch", "-z")
		command.Dir = root
		stdin, err := command.StdinPipe()
		if err != nil {
			return nil, err
		}
		stdout, err := command.StdoutPipe()
		if err != nil {
			return nil, err
		}
		if err := command.Start(); err != nil {
			return nil, err
		}
		s.root, s.batch, s.stdin, s.stdout = root, command, stdin, bufio.NewReader(stdout)
	}
	if _, err := io.WriteString(s.stdin, rev+":"+file+"\x00"); err != nil {
		return nil, err
	}
	header, err := s.stdout.ReadString('\n')
	// An answer that repeats the name holds the line ends of the name too.
	for left := strings.Count(file, "\n"); err == nil && left > 0 && strings.HasPrefix(header, rev+":"); left-- {
		var rest string
		rest, err = s.stdout.ReadString('\n')
		header += rest
	}
	if err != nil {
		return nil, fail.Wrap(err, codeGit, "git cat-file --batch -z gave no answer for "+rev+":"+file)
	}
	// "<object> <type> <size>", or "<name> missing". A submodule is no file
	// either: git answers "<object> submodule", and an older one "missing".
	if strings.HasSuffix(header, " missing\n") || strings.HasSuffix(header, " submodule\n") {
		return nil, nil
	}
	fields := strings.Fields(header)
	if len(fields) != 3 {
		return nil, fail.New(codeGit, "git cat-file --batch -z answered "+strconv.Quote(header)+" for "+rev+":"+file)
	}
	size, err := strconv.Atoi(fields[2])
	if err != nil {
		return nil, err
	}
	data := make([]byte, size+1)
	if _, err := io.ReadFull(s.stdout, data); err != nil {
		return nil, err
	}
	if fields[1] != "blob" {
		// A tree or another object is no file.
		return nil, nil
	}
	return data[:size], nil
}

func (s *system) close() {
	if s.batch != nil {
		_ = s.stdin.Close()
		_ = s.batch.Wait()
		s.batch = nil
	}
}
