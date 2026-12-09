// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"os"
	"path/filepath"
	"syscall"
)

// startCarrying makes a named pipe in scratch and starts carrying what is
// written into it to the file to; pause is how the reading waits for
// carryNap. ok is false where no pipe can be made: the binary then writes
// its profile's file itself.
func startCarrying(scratch, to string, pause func()) (c *carrying, ok bool) {
	if scratch == "" {
		return nil, false
	}
	pipe := filepath.Join(scratch, pipeFileName)
	_ = os.Remove(pipe)
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		return nil, false
	}
	// The reading end first, without waiting for a writer; then a writing
	// end of the recorder's own, which the pipe needs before a read of it
	// waits for what comes instead of seeing the end.
	read, err := os.OpenFile(pipe, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		_ = os.Remove(pipe)
		return nil, false
	}
	write, err := os.OpenFile(pipe, os.O_WRONLY, 0)
	if err != nil {
		_ = read.Close()
		_ = os.Remove(pipe)
		return nil, false
	}
	// holds is what the pipe holds at most: what the kernel says after it
	// was asked for pipeSize, and its own 64 KiB where it says nothing.
	holds := 64 << 10
	if raw, err := read.SyscallConn(); err == nil {
		_ = raw.Control(func(fd uintptr) {
			_, _, _ = syscall.Syscall(syscall.SYS_FCNTL, fd, setPipeSize, pipeSize)
			if size, _, errno := syscall.Syscall(syscall.SYS_FCNTL, fd, getPipeSize, 0); errno == 0 && size > 0 {
				holds = int(size)
			}
		})
	}
	c = &carrying{pipe: pipe, read: read, write: write, done: make(chan struct{})}
	c.copying.Go(func() {
		defer close(c.done)
		c.err = carryProfile(read, to, holds, pause)
	})
	return c, true
}
