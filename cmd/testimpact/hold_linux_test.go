// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/forgecart/test-impact/internal/clock"
	"github.com/forgecart/test-impact/internal/entry"
)

// The tests below start real processes: this test binary stands for this
// command where a holder is started through its launcher (the recorder
// starts /proc/self/exe as "launch ..."), and for a test kit's binary where
// the variable kitRole names what it does (fakeKit).
const (
	// kitRole names the role this binary plays as a kit's binary: holds,
	// stays, sleeps or recorder (fakeKit); kitChild, set to true, makes a
	// holder start a process of its own first.
	kitRole  = "TESTIMPACT_TEST_KIT_ROLE"
	kitChild = "TESTIMPACT_TEST_KIT_CHILD"
	// kitMark names the file a holder writes once its input has ended.
	kitMark = "TESTIMPACT_TEST_KIT_MARK"
	// kitScratch names the scratch directory of a recorder (fakeKit).
	kitScratch = "TESTIMPACT_TEST_KIT_SCRATCH"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "launch" {
		os.Exit(entry.Main("testimpact", func(ctx context.Context, args []string, _, stderr io.Writer) error {
			return launch(ctx, args[1:], stderr)
		}))
	}
	if role := os.Getenv(kitRole); role != "" {
		os.Exit(fakeKit(role))
	}
	os.Exit(m.Run())
}

// fakeKit is this binary as a test kit's binary, by its role, and returns
// its exit code:
//
//   - holds: as a holder, it writes the line "fixture held <handover>",
//     the handover being "pid=<its id> parent=<its launcher's id>
//     told=<its value of holdVar> args=<its arguments>", waits until its
//     input ends, writes the file kitMark names and ends with success;
//     with kitChild true it first starts a process of its own (sleeps), whose
//     id the handover names as child=<id>, and which it leaves running;
//   - stays: as holds, but once it wrote its line it waits for ever,
//     whether its input ends or not;
//   - sleeps: waits for ever;
//   - recorder: starts a holder that stays and has a child, as the
//     recorder starts one, writes each line the holder writes, and waits
//     for ever;
//   - parent: starts a holder that holds and has a child through the
//     launcher, in a session of its own as the recorder does, but without
//     the word of its own end (Pdeathsig), passes the holder's output on
//     and waits for ever: killed, it ends the holder's input, the holder
//     ends on its own, and the launcher has outlived its parent untold;
//   - ending: as parent, but once its own input ends it stays, as every
//     process that ends is for a moment, for as long as it is left to: its
//     first thread ends, by which the kernel says that a process is ending,
//     the holder's input is closed after that, and the launcher keeps its
//     parent, since other threads of it go on.
func fakeKit(role string) int {
	switch role {
	case "holds", "stays":
		handover := fmt.Sprintf("pid=%d parent=%d told=%s args=%s", os.Getpid(), os.Getppid(), os.Getenv(holdVar), strings.Join(os.Args[1:], ","))
		if os.Getenv(kitChild) == "true" {
			self, err := os.Executable()
			if err != nil {
				return 2
			}
			child := exec.Command(self)
			child.Env = append(os.Environ(), kitRole+"=sleeps")
			if err := child.Start(); err != nil {
				return 2
			}
			handover += fmt.Sprintf(" child=%d", child.Process.Pid)
		}
		fmt.Println("testing: warning: no tests to run")
		fmt.Println(holdPrefix + handover)
		if role == "stays" {
			waitForEver()
		}
		_, _ = io.Copy(io.Discard, os.Stdin)
		if err := os.WriteFile(os.Getenv(kitMark), []byte("input ended\n"), 0o600); err != nil {
			return 2
		}
		return 0
	case "sleeps":
		waitForEver()
	case "recorder":
		self, err := os.Executable()
		if err != nil {
			return 2
		}
		s := &system{clock: clock.System()}
		scratch := os.Getenv(kitScratch)
		_, err = s.startHolder(testCall{
			dir: scratch, binary: self, args: []string{"-test.run", noTest},
			env: []string{kitRole + "=stays", kitChild + "=true", holdVar + "=hold", kitMark + "=" + filepath.Join(scratch, "mark")}, scratch: scratch,
		}, func(line string) { fmt.Println(line) })
		if err != nil {
			fmt.Println("no holder:", err)
			return 2
		}
		waitForEver()
	case "parent", "ending":
		self, err := os.Executable()
		if err != nil {
			return 2
		}
		scratch := os.Getenv(kitScratch)
		launcher := exec.Command(self, launchArgs(filepath.Join(scratch, launchedFileName), self, []string{"-test.run", noTest})...)
		launcher.Env = append(os.Environ(), kitRole+"=holds", kitChild+"=true", holdVar+"=hold", kitMark+"="+filepath.Join(scratch, "mark"))
		launcher.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		launcher.Stdout, launcher.Stderr = os.Stdout, os.Stderr
		// The holder's input is a pipe only this process writes to: it ends
		// when this process does.
		input, err := launcher.StdinPipe()
		if err != nil {
			return 2
		}
		if err := launcher.Start(); err != nil {
			fmt.Println("no launcher:", err)
			return 2
		}
		if role == "ending" {
			_, _ = io.Copy(io.Discard, os.Stdin)
			go func() {
				waitUntil(time.Minute, func() bool { return !alive(os.Getpid()) })
				_ = input.Close()
			}()
			endFirstThread()
		}
		waitForEver()
	}
	return 3
}

// The goroutine that runs TestMain stays on the process's first thread where
// the role ends that thread: what an init function locks, main runs on.
func init() {
	if os.Getenv(kitRole) == "ending" {
		runtime.LockOSThread()
	}
}

// endFirstThread ends the thread it runs on, which is the process's first
// (init), and leaves the others running: exit(2) as the kernel has it, not
// exit_group(2), which os.Exit calls.
func endFirstThread() {
	_, _, _ = syscall.Syscall(syscall.SYS_EXIT, 0, 0, 0)
}

// waitForEver waits for ever, on a timer: a process whose every goroutine
// waits on a channel alone would end as deadlocked.
func waitForEver() {
	for {
		<-clock.System().NewTimer(time.Hour).C()
	}
}

// handoverOf reads the fields of a handover fakeKit wrote.
func handoverOf(t *testing.T, line string) map[string]string {
	t.Helper()
	rest, ok := strings.CutPrefix(line, holdPrefix)
	if !ok {
		t.Fatalf("the line %q is no handover", line)
	}
	fields := map[string]string{}
	for field := range strings.FieldsSeq(rest) {
		key, value, _ := strings.Cut(field, "=")
		fields[key] = value
	}
	return fields
}

// pidOf reads a process's id from a handover's field.
func pidOf(t *testing.T, fields map[string]string, key string) int {
	t.Helper()
	pid, err := strconv.Atoi(fields[key])
	if err != nil || pid <= 0 {
		t.Fatalf("the handover %q names no process as %s", fields, key)
	}
	return pid
}

// alive reports whether the process runs: it is there and neither a
// zombie nor dead.
func alive(pid int) bool {
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	at := strings.LastIndexByte(string(stat), ')')
	if at < 0 || at+2 >= len(stat) {
		return false
	}
	state := stat[at+2]
	return state != 'Z' && state != 'X'
}

// waitUntil waits until done reports true, at most d of real time.
func waitUntil(d time.Duration, done func() bool) bool {
	ticker, err := clock.System().NewTicker(20 * time.Millisecond)
	if err != nil {
		return done()
	}
	defer ticker.Stop()
	deadline := clock.System().NewTimer(d)
	defer deadline.Stop()
	for !done() {
		select {
		case <-ticker.C():
		case <-deadline.C():
			return done()
		}
	}
	return true
}

// realHolder starts this binary as a holder of the role, through the
// launcher, with a child of its own where child is set, and returns it with
// the handover's fields and the file it marks once its input has ended.
func realHolder(t *testing.T, role string, child bool) (holderProcess, map[string]string, string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("find the test binary: %v", err)
	}
	dir := t.TempDir()
	mark := filepath.Join(dir, "mark")
	lines := make(chan string, 64)
	s := &system{clock: clock.System()}
	h, err := s.startHolder(testCall{
		dir: dir, binary: self, args: []string{"-test.run", noTest},
		env: []string{kitRole + "=" + role, kitChild + "=" + strconv.FormatBool(child), holdVar + "=hold", kitMark + "=" + mark}, scratch: dir,
	}, func(line string) { lines <- line })
	if err != nil {
		t.Fatalf("start the holder: %v", err)
	}
	t.Cleanup(func() {
		h.stop()
		<-h.ended()
	})
	deadline := clock.System().NewTimer(time.Minute)
	defer deadline.Stop()
	for {
		select {
		case line := <-lines:
			if strings.HasPrefix(line, holdPrefix) {
				return h, handoverOf(t, line), mark
			}
		case <-h.ended():
			t.Fatalf("the holder ended without its line: %s", h.end().printed)
		case <-deadline.C():
			t.Fatalf("the holder wrote no line within a minute")
		}
	}
}

// A real holder, started through the launcher, is told to hold and runs no
// test; its line reaches the recorder while it runs, and its input is the
// recorder's: when the recorder closes it, the holder sees its end and
// ends with success, and what it left running is ended with it.
func TestARealHolderEndsWhenItsInputClosesAndLeavesNothingRunning(t *testing.T) {
	t.Parallel()
	h, fields, mark := realHolder(t, "holds", true)
	if fields["told"] != "hold" || fields["args"] != "-test.run,^$" {
		t.Errorf("the holder was told %q with the arguments %q, want hold and -test.run ^$", fields["told"], fields["args"])
	}
	holder, launcher, child := pidOf(t, fields, "pid"), pidOf(t, fields, "parent"), pidOf(t, fields, "child")
	if !alive(holder) || !alive(child) {
		t.Fatalf("the holder (%d) and its child (%d) run: %v and %v, want both running while the hold lasts", holder, child, alive(holder), alive(child))
	}
	// A holder whose input were not the recorder's pipe would see its end
	// at once, and end: it holds on until the recorder closes it.
	if waitUntil(500*time.Millisecond, func() bool { return !alive(holder) }) {
		t.Fatalf("the holder ended before its input was closed: %s", h.end().printed)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Fatalf("the holder saw its input end before the recorder closed it")
	}
	h.closeInput()
	if !waitUntil(time.Minute, func() bool {
		select {
		case <-h.ended():
			return true
		default:
			return false
		}
	}) {
		t.Fatalf("the holder did not end within a minute of its input's end")
	}
	end := h.end()
	if end.err != nil || end.killed || end.left != 1 {
		t.Errorf("the holder ended with %v (killed %v), %d processes left running ended; want success, and its one child ended", end.err, end.killed, end.left)
	}
	if got, err := os.ReadFile(mark); err != nil || string(got) != "input ended\n" {
		t.Errorf("the holder's mark = %q (%v), want that it saw its input end", got, err)
	}
	for name, pid := range map[string]int{"holder": holder, "launcher": launcher, "child": child} {
		if !waitUntil(10*time.Second, func() bool { return !alive(pid) }) {
			t.Errorf("the %s (%d) still runs after the hold ended", name, pid)
		}
	}
}

// A real holder that does not end when its input closes is stopped as a
// test past its limit is: it prints every goroutine, and ends.
func TestARealHolderThatStaysIsStopped(t *testing.T) {
	t.Parallel()
	h, fields, _ := realHolder(t, "stays", false)
	holder := pidOf(t, fields, "pid")
	h.closeInput()
	h.stop()
	if !waitUntil(time.Minute, func() bool { return !alive(holder) }) {
		t.Fatalf("the holder (%d) still runs a minute after it was stopped", holder)
	}
	end := h.end()
	if end.err == nil || !strings.Contains(string(end.printed), "SIGQUIT") {
		t.Errorf("the stopped holder ended with %v, printing %q; want a failure, with its goroutines printed", end.err, end.printed)
	}
}

// A recorder that is killed leaves no holder running, even one that would
// not end at the end of its input: the kernel tells the launcher to end,
// which passes that on to the holder and ends what the holder left running
// in its session.
func TestNoRealHolderOutlivesItsRecorder(t *testing.T) {
	t.Parallel()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("find the test binary: %v", err)
	}
	recorder := exec.Command(self)
	recorder.Env = append(os.Environ(), kitRole+"=recorder", kitScratch+"="+t.TempDir())
	out, err := recorder.StdoutPipe()
	if err != nil {
		t.Fatalf("pipe the recorder's output: %v", err)
	}
	if err := recorder.Start(); err != nil {
		t.Fatalf("start the recorder: %v", err)
	}
	t.Cleanup(func() {
		_ = recorder.Process.Kill()
		_ = recorder.Wait()
	})
	lines := bufio.NewScanner(out)
	var fields map[string]string
	for fields == nil && lines.Scan() {
		if strings.HasPrefix(lines.Text(), holdPrefix) {
			fields = handoverOf(t, lines.Text())
		}
	}
	if fields == nil {
		t.Fatalf("the recorder's holder wrote no line: %v", lines.Err())
	}
	holder, launcher, child := pidOf(t, fields, "pid"), pidOf(t, fields, "parent"), pidOf(t, fields, "child")
	if !alive(holder) || !alive(launcher) || !alive(child) {
		t.Fatalf("holder %d, launcher %d, child %d running: %v, %v, %v; want all three while the recorder runs", holder, launcher, child, alive(holder), alive(launcher), alive(child))
	}
	if err := recorder.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatalf("kill the recorder: %v", err)
	}
	_ = recorder.Wait()
	for name, pid := range map[string]int{"holder": holder, "launcher": launcher, "child": child} {
		if !waitUntil(30*time.Second, func() bool { return !alive(pid) }) {
			t.Errorf("the %s (%d) still runs 30 s after its recorder was killed", name, pid)
		}
	}
}

// A launcher that outlives its recorder ends what the holder left running
// even where the word of the recorder's end has not reached it by the time
// the holder ended: here it never does, and the holder ends on its own, as
// it does when the recorder's end ends its input.
func TestALauncherThatOutlivesItsRecorderUntoldLeavesNothingRunning(t *testing.T) {
	t.Parallel()
	untoldLauncher(t, "parent", func(parent *exec.Cmd, _ io.Closer) {
		if err := parent.Process.Signal(syscall.SIGKILL); err != nil {
			t.Fatalf("kill the parent: %v", err)
		}
		_ = parent.Wait()
	})
}

// The kernel closes the files of a process that ends before it hands its
// children to a new parent: a holder may have ended by its input's end while
// its launcher still is the recorder's. That lasts a moment for a recorder,
// or longer on a busy machine, and for ever here.
func TestALauncherWhoseRecorderIsStillEndingLeavesNothingRunning(t *testing.T) {
	t.Parallel()
	untoldLauncher(t, "ending", func(parent *exec.Cmd, input io.Closer) {
		_ = input.Close()
		if !waitUntil(30*time.Second, func() bool { return !alive(parent.Process.Pid) }) {
			t.Fatalf("the parent's first thread still runs")
		}
	})
}

// untoldLauncher starts this binary as a parent of the role, which starts a
// holder with a child through a launcher that is not told of its end, has
// the parent end, and wants nothing of the three left running.
func untoldLauncher(t *testing.T, role string, end func(parent *exec.Cmd, input io.Closer)) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("find the test binary: %v", err)
	}
	scratch := t.TempDir()
	parent := exec.Command(self)
	parent.Env = append(os.Environ(), kitRole+"="+role, kitScratch+"="+scratch)
	input, err := parent.StdinPipe()
	if err != nil {
		t.Fatalf("pipe the parent's input: %v", err)
	}
	out, err := parent.StdoutPipe()
	if err != nil {
		t.Fatalf("pipe the parent's output: %v", err)
	}
	if err := parent.Start(); err != nil {
		t.Fatalf("start the parent: %v", err)
	}
	t.Cleanup(func() {
		_ = parent.Process.Kill()
		_ = parent.Wait()
	})
	lines := bufio.NewScanner(out)
	var fields map[string]string
	for fields == nil && lines.Scan() {
		if strings.HasPrefix(lines.Text(), holdPrefix) {
			fields = handoverOf(t, lines.Text())
		}
	}
	if fields == nil {
		t.Fatalf("the parent's holder wrote no line: %v", lines.Err())
	}
	holder, launcher, child := pidOf(t, fields, "pid"), pidOf(t, fields, "parent"), pidOf(t, fields, "child")
	t.Cleanup(func() {
		// What this test finds running of the launcher's session at its end
		// is its own to end.
		for _, pid := range []int{child, holder, launcher} {
			if alive(pid) && inSession(pid, launcher) {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	if !alive(holder) || !alive(launcher) || !alive(child) {
		t.Fatalf("holder %d, launcher %d, child %d running: %v, %v, %v; want all three while the parent runs", holder, launcher, child, alive(holder), alive(launcher), alive(child))
	}
	end(parent, input)
	for name, pid := range map[string]int{"holder": holder, "launcher": launcher, "child": child} {
		if !waitUntil(30*time.Second, func() bool { return !alive(pid) }) {
			t.Errorf("the %s (%d) still runs 30 s after its parent's end", name, pid)
		}
	}
	if got, err := os.ReadFile(filepath.Join(scratch, "mark")); err != nil || string(got) != "input ended\n" {
		t.Errorf("the holder's mark = %q (%v), want that it saw its input end and ended on its own", got, err)
	}
}
