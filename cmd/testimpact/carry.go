// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"errors"
	"io"
	"os"
	"sync"
	"time"

	"github.com/forgecart/test-impact/internal/clock"
	"github.com/forgecart/test-impact/internal/fail"
)

// A test binary writes its coverage profile one line at a time, each line a
// write of its own (testing hands the profile's file to its formatter as it
// is): tens of thousands of writes for the profile of a test of a large
// workspace. Several binaries writing such files at once can cost the
// kernel many times the tests' own work on some file systems; a pipe takes
// each write for next to nothing whatever the file system, and the same
// bytes.
//
// So the recorder has the binary write into a named pipe of the test's
// own, and carries what comes out of it to the profile's file in large
// writes. Nothing a binary wrote is lost on the way: a pipe holds what was
// written until it is read, and the carrying ends only when every process
// that could write has ended and the pipe is read empty.

// profileFlag starts the argument that tells a test binary where its
// coverage profile goes.
const profileFlag = "-test.coverprofile="

// pipeFileName is the named pipe in a test's lane directory.
const pipeFileName = "profile.pipe"

// The pipe is made as large as a process without rights may make one
// (/proc/sys/fs/pipe-max-size, 1 MiB where nobody changed it; where the
// kernel refuses, it stays at its 64 KiB and works the same, with more
// reads). After a read that found the pipe less than half full the reading
// pauses for carryNap and lets the binary write on: a reader that waits in
// a read is woken by every line the binary writes, and the two then take
// turns line by line, which cost a test more than the file had.
const (
	pipeSize = 1 << 20
	carryNap = 2 * time.Millisecond
	// setPipeSize and getPipeSize are fcntl's F_SETPIPE_SZ and
	// F_GETPIPE_SZ.
	setPipeSize = 1031
	getPipeSize = 1032
)

// carrying is one test's coverage profile on its way from the binary,
// through a named pipe, to its file.
type carrying struct {
	// pipe is the named pipe's path.
	pipe string
	// read is the end the profile is read from; write an end of the
	// recorder's own, held open so that the reading does not see the end
	// of the profile before the binary has opened the pipe.
	read, write *os.File
	// copying ends when the profile has been carried: done is closed, and
	// err says what went wrong.
	copying sync.WaitGroup
	done    chan struct{}
	err     error
}

// end is called when every process of the test has ended: what they wrote
// is in the pipe or carried already. It closes the recorder's own writing
// end, after which the reading meets the end of the profile once the pipe
// is empty, waits for that, and reports what went wrong on the way. A
// process that outlived its test and still holds the pipe open would keep
// the end from coming: after wait the reading is closed under it, and the
// profile counts as cut short.
func (c *carrying) end(clk clock.Clock, wait time.Duration) error {
	_ = c.write.Close()
	timer := clk.NewTimer(wait)
	select {
	case <-c.done:
	case <-timer.C():
		_ = c.read.Close()
	}
	timer.Stop()
	c.copying.Wait()
	_ = c.read.Close()
	_ = os.Remove(c.pipe)
	return c.err
}

// carryProfile copies what is read from a pipe that holds at most holds
// bytes to the file to, until the pipe's end. It makes the file only when
// something was written: a binary that wrote no profile leaves none, as it
// does without the pipe. It reads on after a failed write, so that the
// binary does not wait on a full pipe. After a read of less than half of
// what the pipe holds it calls pause, which lets the binary write on
// before the next read.
func carryProfile(from io.Reader, to string, holds int, pause func()) error {
	var file *os.File
	var out *bufio.Writer
	var failed error
	buf := make([]byte, max(holds, 4<<10))
	for {
		n, err := from.Read(buf)
		if n > 0 && failed == nil {
			if file == nil {
				if file, failed = os.Create(to); failed == nil {
					out = bufio.NewWriterSize(file, 1<<20)
				}
			}
			if failed == nil {
				_, failed = out.Write(buf[:n])
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) && failed == nil {
				failed = err
			}
			break
		}
		if n < holds/2 {
			pause()
		}
	}
	if file != nil {
		if err := out.Flush(); err != nil && failed == nil {
			failed = err
		}
		if err := file.Close(); err != nil && failed == nil {
			failed = err
		}
	}
	if failed != nil {
		return fail.Wrap(failed, codeProgram, "carry the coverage profile to "+to)
	}
	return nil
}
