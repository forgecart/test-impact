// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/binary"
	"io/fs"
	"maps"
	"path"
	"path/filepath"
	"syscall"

	"github.com/forgecart/test-impact/internal/fail"
)

// watcher notes which files of the repository are opened: the kernel
// queues a notice for every open in a watched directory (inotify), whoever
// opens it, at the moment of the open and before the open returns. So what
// a process opened is in the queue once the process has ended, and drain
// reads it without waiting.
//
// A notice names the file and not the process that opened it, and an
// unprivileged process is told the opener by no other interface of the
// kernel either (fanotify hands it no process id of another process). The
// recorder therefore cannot say which of several test processes opened a
// file: it counts an open for every test that runs when its notice is read
// (ledger.go).
type watcher struct {
	fd      int
	dirs    map[int32]string
	tracked map[string]bool
	// generated are those of dirs that hold generated code and no tracked
	// file.
	generated map[string]bool
}

// overflow is the notice the kernel leaves when its queue was full and
// notices were dropped (IN_Q_OVERFLOW).
const overflow = 0x4000

// newWatcher watches every directory under root that holds a tracked file, and
// where one of the names of generated stands in such a one, a directory of
// generated code (generated.dirs), that and all below it.
func newWatcher(root string, tracked, generated []string) (*watcher, error) {
	fd, err := syscall.InotifyInit1(syscall.IN_NONBLOCK | syscall.IN_CLOEXEC)
	if err != nil {
		return nil, fail.Wrap(err, codeWatch, "start watching the repository's files (inotify)")
	}
	w := &watcher{fd: fd, dirs: map[int32]string{}, tracked: map[string]bool{}, generated: map[string]bool{}}
	dirs := map[string]bool{}
	for _, file := range tracked {
		w.tracked[file] = true
		for dir := path.Dir(file); dir != "." && !dirs[dir]; dir = path.Dir(dir) {
			dirs[dir] = true
		}
	}
	dirs["."] = true
	for dir := range dirs {
		for _, name := range generated {
			// What is not there, or cannot be read, holds nothing to watch.
			_ = filepath.WalkDir(filepath.Join(root, filepath.FromSlash(dir), name), func(at string, entry fs.DirEntry, err error) error {
				if below, _ := filepath.Rel(root, at); err == nil && entry.IsDir() && !dirs[filepath.ToSlash(below)] {
					w.generated[filepath.ToSlash(below)] = true
				}
				return nil
			})
		}
	}
	maps.Copy(dirs, w.generated)
	for dir := range dirs {
		wd, err := syscall.InotifyAddWatch(fd, filepath.Join(root, filepath.FromSlash(dir)), syscall.IN_OPEN)
		if err != nil {
			_ = syscall.Close(fd)
			return nil, fail.Wrap(err, codeWatch, "watch the directory "+dir+" (fs.inotify.max_user_watches may be too low)")
		}
		w.dirs[int32(wd)] = dir
	}
	return w, nil
}

// drain reads the kernel's queue to its end, in the order the kernel
// queued the notices: opened is called for each tracked file and each
// directory (with a closing slash) that was opened since the last call, and
// for the directory of each file of generated code that was, which one of its
// files stands for; lost when the kernel says it dropped notices. The kernel folds an opening
// into the one before it when both are of one file and the first is unread.
func (w *watcher) drain(opened func(file string), lost func()) {
	buf := make([]byte, 1<<16)
	for {
		n, err := syscall.Read(w.fd, buf)
		if err == syscall.EINTR {
			// A signal cut the read short; the queue is not at its end.
			continue
		}
		if n <= 0 || err != nil {
			return
		}
		for at := 0; at+syscall.SizeofInotifyEvent <= n; {
			wd := int32(binary.NativeEndian.Uint32(buf[at:]))
			mask := binary.NativeEndian.Uint32(buf[at+4:])
			length := int(binary.NativeEndian.Uint32(buf[at+12:]))
			name := string(bytes.TrimRight(buf[at+syscall.SizeofInotifyEvent:at+syscall.SizeofInotifyEvent+length], "\x00"))
			at += syscall.SizeofInotifyEvent + length
			if mask&overflow != 0 {
				lost()
				continue
			}
			dir, ok := w.dirs[wd]
			if !ok {
				continue
			}
			file := path.Join(dir, name)
			switch {
			case mask&syscall.IN_ISDIR != 0:
				if file != "." {
					opened(file + "/")
				}
			case w.tracked[file]:
				opened(file)
			case w.generated[dir]:
				opened(dir + "/")
			}
		}
	}
}

func (w *watcher) close() { _ = syscall.Close(w.fd) }
