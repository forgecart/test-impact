// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/clock"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// clone stands for a clone and the programs the command starts in it: a
// working tree in a temporary directory, and git, go and the test binaries
// answered from what the test says, without a process.
type clone struct {
	t    *testing.T
	root string
	// config is the config file the command runs by (withConfig), and cfg
	// what it says, read when the command last ran.
	config string
	cfg    *testimpact.Config
	// commits are the names git knows as commits; ancestors holds
	// "<old> <rev>" for each commit old that rev descends from.
	commits   []string
	ancestors []string
	// changed is what git diff --name-status -z answers; untracked what git
	// ls-files --others -z does; tracked what git ls-files -z does.
	changed, untracked, tracked string
	// diffs answers git diff for a range, by the commits after -z joined
	// with a space, where it holds one; changed answers the others.
	diffs map[string]string
	// log is what git log --first-parent answers: the trunk's commits,
	// newest first, each "<commit>\t<subject>".
	log string
	// history is the trunk's first-parent history, oldest first, by which
	// git rev-list --count --first-parent <from>..<to> is answered: the
	// commits after from up to to, HEAD read as the first of commits, and
	// none when to comes before from, as git counts them. A range from a
	// commit to itself counts 0 without it; any other range it does not
	// hold fails the test.
	history []string
	// blobs are the files of commits, by "<rev>:<file>"; broken makes git
	// give no answer about any.
	blobs  map[string]string
	broken bool
	// brokenFile is the one file git gives no answer about.
	brokenFile string
	// whole says that blobs hold every file of a commit: git ls-tree -r then
	// answers with those, and with tracked for any commit without it.
	// brokenTree is the git ls-tree -r git gives no answer to, by what
	// follows its flags.
	whole      bool
	brokenTree string
	// symlinks are the files that are symbolic links: the blob of one is the
	// path it leads to. git ls-tree -r -z lists every file with its mode, and
	// brokenTree names that listing with its -z.
	symlinks []string
	// brokenGrep makes git grep, which finds the Go files of a commit with a
	// //go:generate line, give no answer.
	brokenGrep bool
	// brokenDiff is the range git diff gives no answer to, as diffs names
	// it.
	brokenDiff string
	// uncounted makes git give no count of the trunk's commits (rev-list).
	uncounted bool
	// jobless are the modules without a job in the matrix, and targets those
	// whose one job is of a target of its own; remap changes the map of each
	// module before prune reads it (jobsKept).
	jobless, targets []string
	remap            func(m *testimpact.Map)
	// listed is what go list answers; binary what the test binary does,
	// by test.
	listed string
	// covdata are the directories each go tool covdata textfmt read, as whole
	// paths, and covdataFails makes it fail.
	covdata      [][]string
	covdataFails bool
	// work is what go list answers for the packages of the workspace, and graph
	// what go mod graph does; brokenGraph makes that one give no answer.
	work, graph string
	brokenGraph bool
	binary      map[string]testRun
	// links are the modules the command itself is built with.
	links []string
	// blind is set when the command cannot read what it is built with.
	blind bool
	// calls are the programs started, each "<name> <arguments>".
	calls []string
	now   time.Time
	// clock is the command's clock while do runs; stderr, when set, takes
	// what the command prints there.
	clock  *clock.Fake
	stderr io.Writer
	// budget is what the container the recording runs in may use; nil for
	// one processor and no memory limit, with which a recording runs its
	// tests one after another.
	budget *fakeBudget
	// mu guards what the tests' processes write: a recording may run them
	// side by side.
	mu sync.Mutex
	// runs are the tests' processes in the order they started, each with
	// the environment it was given beside the recorder's and the number of
	// other processes that ran when it started.
	runs []processRun
	// live counts the tests' processes that run; gates are closed when a
	// test's process has started ("started <test>") and when it has opened
	// its files ("opened <test>").
	live  int
	gates map[string]chan struct{}
	// kitRead is what the tests' processes read of the copy of db/, by
	// file; cancel stops the command.
	kitRead map[string]string
	cancel  context.CancelFunc
	// holders are the holders of the kit's hold, by package (hold_test.go);
	// nil for a test that gives none.
	holders *fakeHolders
	// env is the command's environment, by variable; nil for none.
	env map[string]string
}

// processRun is one process of a test, as the recorder started it.
type processRun struct {
	test   string
	env    []string
	beside int
}

// testRun is what a test of the test binary does: the files it opens, the
// coverage profile it leaves, what it prints and whether it fails.
type testRun struct {
	opens   []string
	profile string
	prints  string
	fails   bool
	// hangs makes the test run until the recorder stops its binary: the
	// command's clock is moved a day on, and the binary ends when its
	// context does, without a profile.
	hangs bool
	// with makes the process wait, before it opens anything, until the
	// process of each named test has started; until makes it stay, after
	// it opened its files, until each named test has opened its own. Two
	// tests that name each other in both run side by side for certain, and
	// each opens its files while the other runs.
	with, until []string
	// failsBeside makes the test fail when another test's process runs
	// once those it waits for have started.
	failsBeside bool
	// kit are the files the process reads of the copy of db/ its
	// environment names, as the tests' kit does; uses is what the kit
	// writes of the test's databases to the file its environment names.
	kit  []string
	uses string
	// catalogs are the catalogs the kit writes, by the kind of their
	// database: "" to the file of the catalog's variable, a kind to
	// "<kind>.json" in the directory of the catalogs' variable.
	catalogs map[string]string
	// peakKiB and cpuMillis are what the kernel says of the process when
	// it has ended; killed makes a failure of the test one by a kill.
	peakKiB, cpuMillis int64
	killed             bool
	// takes is the time that passes on the command's clock while the
	// process runs, once those it waits for have started; beats makes it
	// stay for that many of the recorder's beats (each a reading of the
	// container's use), which it brings about by moving the clock. measured
	// makes it stay until a beat has asked what its processes hold, which
	// only a beat does: no reading that admits another test ends its stay.
	takes    time.Duration
	beats    int
	measured bool
	// left is what the test's processes left in its coverage directory
	// (leave).
	left map[string]string
	// noProfile makes the process leave no coverage profile, as a binary
	// whose own TestMain leaves before the tests; stops makes it stop the
	// whole recording, as an interrupt does; cut says that its profile did
	// not arrive whole in its file, though what is there reads as one.
	noProfile, stops, cut bool
}

// fakeBudget is a container whose limits and use a test sets.
type fakeBudget struct {
	l    limits
	u    usage
	have bool
	// holdsKiB is the memory the processes of each running test are found
	// to hold together; zero for nothing readable.
	holdsKiB int64
	// read takes a word, where it has room for one, each time the use is
	// read: a test's process that waits for the recorder's beats reads it.
	read chan struct{}
	// mu guards asked, the ids of the tests' processes whose memory the
	// recorder has asked for.
	mu    sync.Mutex
	asked map[int]bool
}

func (b *fakeBudget) limits() limits { return b.l }

func (b *fakeBudget) usage() (usage, bool) {
	if b.read != nil {
		select {
		case b.read <- struct{}{}:
		default:
		}
	}
	return b.u, b.have
}

func (b *fakeBudget) heldBy(tests []int) map[int]int64 {
	b.mu.Lock()
	if b.asked == nil {
		b.asked = map[int]bool{}
	}
	for _, pid := range tests {
		b.asked[pid] = true
	}
	b.mu.Unlock()
	if b.holdsKiB == 0 {
		return nil
	}
	held := map[int]int64{}
	for _, pid := range tests {
		held[pid] = b.holdsKiB
	}
	return held
}

// wasAsked reports whether the recorder has asked what the processes of the
// test with this process id hold.
func (b *fakeBudget) wasAsked(pid int) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.asked[pid]
}

// roomy is a container of four processors and four gibibytes, three of them
// free, in which nothing waits: tests whose record says they are small run
// side by side in it.
func roomy() *fakeBudget {
	return &fakeBudget{
		l:    limits{Cores: 4, MemoryKiB: 4 << 20, Source: "a test's container: 4.00 CPUs, 4096 MiB"},
		u:    usage{Memory: true, FreeKiB: 3 << 20, MemStall: 0, CPUStall: 0},
		have: true,
	}
}

// theDay is the time of the command's clock in these tests.
var theDay = time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)

func newClone(t *testing.T) *clone {
	t.Helper()
	return &clone{t: t, root: t.TempDir(), blobs: map[string]string{}, now: theDay, config: fixtureConfigFile(t)}
}

func (c *clone) output(_ context.Context, dir string, _ bool, name string, args ...string) ([]byte, error) {
	line := name + " " + strings.Join(args, " ")
	c.calls = append(c.calls, line)
	refused := fail.New(codeGit, "refused: "+line)
	switch {
	case strings.HasPrefix(line, "git cat-file -e "):
		if slices.Contains(c.commits, strings.TrimSuffix(args[2], "^{commit}")) {
			return nil, nil
		}
		return nil, refused
	case strings.HasPrefix(line, "git merge-base --is-ancestor "):
		if slices.Contains(c.ancestors, args[2]+" "+args[3]) {
			return nil, nil
		}
		return nil, refused
	case strings.HasPrefix(line, "git diff --name-status --no-renames -z "):
		if c.brokenDiff != "" && c.brokenDiff == strings.Join(args[4:], " ") {
			return nil, refused
		}
		if answer, ok := c.diffs[strings.TrimPrefix(line, "git diff --name-status --no-renames -z ")]; ok {
			return []byte(answer), nil
		}
		return []byte(c.changed), nil
	case line == "git ls-files --others --exclude-standard -z":
		return []byte(c.untracked), nil
	case strings.HasPrefix(line, "git ls-tree -r --name-only -z "):
		if c.brokenTree != "" && c.brokenTree == strings.Join(args[4:], " ") {
			return nil, refused
		}
		return []byte(c.tree(args[4], args[5:])), nil
	case strings.HasPrefix(line, "git ls-tree -r -z "):
		if c.brokenTree == strings.Join(args[2:], " ") {
			return nil, refused
		}
		var out strings.Builder
		for _, file := range splitZero([]byte(c.tree(args[3], args[4:]))) {
			mode := "100644"
			if slices.Contains(c.symlinks, file) {
				mode = "120000"
			}
			out.WriteString(mode + " blob " + sideCommit + "\t" + file + "\x00")
		}
		return []byte(out.String()), nil
	case strings.HasPrefix(line, "git grep -G -l -z -e ^//go:generate ") && strings.HasSuffix(line, " -- *.go"):
		if c.brokenGrep {
			return nil, refused
		}
		var out strings.Builder
		for _, file := range splitZero([]byte(c.tree(args[6], nil))) {
			if strings.HasSuffix(file, ".go") && generates([]byte(c.blobs[args[6]+":"+file])) {
				out.WriteString(args[6] + ":" + file + "\x00")
			}
		}
		if out.Len() == 0 {
			return nil, fail.Wrap(nothingFound{}, codeGit, line)
		}
		return []byte(out.String()), nil
	case line == "git ls-files -z":
		return []byte(c.tracked), nil
	case strings.HasPrefix(line, "git log --first-parent "):
		return []byte(c.log), nil
	case len(args) == 4 && args[0] == "rev-list" && args[1] == "--count" && args[2] == "--first-parent":
		if c.uncounted {
			return nil, refused
		}
		if count, ok := c.count(args[3]); ok {
			return fmt.Appendf(nil, "%d\n", count), nil
		}
		c.t.Errorf("the command asked %q, which names no range of the trunk's history %q", line, c.history)
		return nil, refused
	case line == "git rev-parse HEAD":
		return []byte(c.commits[0] + "\n"), nil
	case name == "env" && strings.Contains(line, " go list -e "):
		if c.work == "" {
			return nil, refused
		}
		return c.asked(c.work, args), nil
	case line == "env GOFLAGS= go mod graph":
		if c.brokenGraph {
			return nil, refused
		}
		return []byte(c.graph), nil
	case name == "env" && strings.Contains(line, " go list -m "):
		return resolveLikeGo(dir, args)
	case strings.HasPrefix(line, "go list "):
		return []byte(c.listed), nil
	case strings.HasPrefix(line, "go tool covdata textfmt "):
		// As go tool covdata folds the coverage the directories after -i
		// hold: here what each holds in its coveredFileName (hold_test.go)
		// and in the counters' files of a test's processes (leave).
		whole := func(name string) string {
			if filepath.IsAbs(name) {
				return name
			}
			return filepath.Join(dir, name)
		}
		var dirs []string
		var out string
		for _, arg := range args {
			if list, ok := strings.CutPrefix(arg, "-i="); ok {
				for name := range strings.SplitSeq(list, ",") {
					dirs = append(dirs, whole(name))
				}
			}
			if file, ok := strings.CutPrefix(arg, "-o="); ok {
				out = whole(file)
			}
		}
		if c.covdataFails {
			return []byte("covdata: no applicable files\n"), refused
		}
		c.covdata = append(c.covdata, dirs)
		return nil, os.WriteFile(out, []byte("mode: set\n"+foldedLikeGo(dirs)), 0o600)
	case strings.HasPrefix(line, "go test -c "):
		// The binary is the file after -o.
		return nil, os.WriteFile(args[slices.Index(args, "-o")+1], []byte("binary"), 0o700)
	case len(args) == 2 && args[0] == "-test.list":
		// As the binary does: only the names the pattern matches.
		var names []string
		for test := range c.binary {
			if regexp.MustCompile(args[1]).MatchString(test) {
				names = append(names, test)
			}
		}
		slices.Sort(names)
		return []byte(strings.Join(names, "\n") + "\n"), nil
	}
	c.t.Errorf("the command started %q, which the test does not answer", line)
	return nil, refused
}

// foldedLikeGo is the profile, without its mode line, of the coverage that
// dirs hold: each block once, executed where one of their files says so.
func foldedLikeGo(dirs []string) string {
	executed := map[string]bool{}
	for _, dir := range dirs {
		files, _ := filepath.Glob(filepath.Join(dir, "covcounters.*"))
		for _, file := range append(files, filepath.Join(dir, coveredFileName)) {
			covered, _ := os.ReadFile(file)
			for line := range strings.Lines(string(covered)) {
				block, count, _ := strings.Cut(strings.TrimSpace(line), " ")
				statements, times, _ := strings.Cut(count, " ")
				executed[block+" "+statements] = executed[block+" "+statements] || times != "0"
			}
		}
	}
	var profile strings.Builder
	for _, block := range slices.Sorted(maps.Keys(executed)) {
		profile.WriteString(block + map[bool]string{true: " 1\n", false: " 0\n"}[executed[block]])
	}
	return profile.String()
}

// leave makes in dir, a test's coverage directory, what the processes of its
// binary left there, by name: a directory, whose name ends in a slash, the
// link that names the test's own process, or a file and its text.
func leave(t *testing.T, dir string, left map[string]string) {
	t.Helper()
	for name, text := range left {
		path := filepath.Join(dir, filepath.FromSlash(name))
		err := os.MkdirAll(filepath.Dir(path), 0o700)
		switch {
		case err != nil:
		case strings.HasSuffix(name, "/"):
			err = os.MkdirAll(path, 0o700)
		case name == coverTest:
			err = os.Symlink(text, path)
		default:
			err = os.WriteFile(path, []byte(text), 0o600)
		}
		if err != nil {
			t.Errorf("leave %s in the coverage directory %s: %v", name, dir, err)
		}
	}
}

// tree is what git ls-tree -r answers for a commit: its files, or those under
// a directory alone where dirs names one ("proto/").
func (c *clone) tree(commit string, dirs []string) string {
	files := strings.Split(strings.TrimSuffix(c.tracked, "\x00"), "\x00")
	if c.whole {
		files = nil
		for name := range c.blobs {
			if file, ok := strings.CutPrefix(name, commit+":"); ok {
				files = append(files, file)
			}
		}
		slices.Sort(files)
	}
	var out strings.Builder
	for _, file := range files {
		if file != "" && (len(dirs) == 0 || strings.HasPrefix(file, dirs[0])) {
			out.WriteString(file + "\x00")
		}
	}
	return out.String()
}

// nothingFound is how git grep ends where no line matches.
type nothingFound struct{}

func (nothingFound) Error() string { return "exit status 1" }
func (nothingFound) ExitCode() int { return 1 }

// asked is what go list -json=<fields> prints of packages: the fields it is
// asked for, and no other.
func (c *clone) asked(packages string, args []string) []byte {
	c.t.Helper()
	var fields []string
	for _, arg := range args {
		if list, ok := strings.CutPrefix(arg, "-json="); ok {
			fields = strings.Split(list, ",")
		}
	}
	var out bytes.Buffer
	for decoder := json.NewDecoder(strings.NewReader(packages)); decoder.More(); {
		var p map[string]json.RawMessage
		if err := decoder.Decode(&p); err != nil {
			c.t.Fatalf("read the packages go list answers with: %v", err)
		}
		maps.DeleteFunc(p, func(field string, _ json.RawMessage) bool { return !slices.Contains(fields, field) })
		line, err := json.Marshal(p)
		if err != nil {
			c.t.Fatalf("write a package as go list does: %v", err)
		}
		out.Write(append(line, '\n'))
	}
	return out.Bytes()
}

// gate returns the channel that is closed when what name says has
// happened. The caller holds mu.
func (c *clone) gate(name string) chan struct{} {
	if c.gates == nil {
		c.gates = map[string]chan struct{}{}
	}
	if c.gates[name] == nil {
		c.gates[name] = make(chan struct{})
	}
	return c.gates[name]
}

// happened closes the gate of name, once.
func (c *clone) happened(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	gate := c.gate(name)
	select {
	case <-gate:
	default:
		close(gate)
	}
}

// await waits for the gate of each of names, and reports false when the
// process's context ended first.
func (c *clone) await(ctx context.Context, what string, names []string) bool {
	for _, name := range names {
		c.mu.Lock()
		gate := c.gate(what + " " + name)
		c.mu.Unlock()
		select {
		case <-gate:
		case <-ctx.Done():
			return false
		}
	}
	return true
}

// valueOf returns what a process's environment says of a variable.
func valueOf(env []string, name string) string {
	value := ""
	for _, pair := range env {
		if rest, ok := strings.CutPrefix(pair, name+"="); ok {
			value = rest
		}
	}
	return value
}

// runTest is a test's process: what the test binary does for the one test
// its -test.run names.
func (c *clone) runTest(ctx context.Context, call testCall) testEnd {
	test := strings.Trim(call.args[1], "^$")
	refused := fail.New(codeGit, "refused: "+call.binary+" "+strings.Join(call.args, " "))
	c.mu.Lock()
	c.calls = append(c.calls, call.binary+" "+strings.Join(call.args, " "))
	c.runs = append(c.runs, processRun{test: test, env: call.env, beside: c.live})
	c.live++
	pid := 1000 + len(c.runs)
	did, ok := c.binary[test]
	c.mu.Unlock()
	if call.started != nil {
		call.started(pid)
	}
	defer func() {
		c.mu.Lock()
		c.live--
		c.mu.Unlock()
	}()
	c.happened("started " + test)
	if c.holders != nil {
		c.holders.testStarted(test)
	}
	if !ok {
		c.happened("opened " + test)
		return testEnd{printed: []byte("testing: warning: no tests to run\n")}
	}
	end := testEnd{printed: []byte(did.prints), peakKiB: did.peakKiB, cpuMillis: did.cpuMillis}
	if !c.await(ctx, "started", did.with) {
		end.err = refused
		return end
	}
	c.mu.Lock()
	beside := c.live > 1
	c.mu.Unlock()
	if did.takes > 0 {
		c.clock.Advance(did.takes)
	}
	// A process that waits for the recorder's beats needs a budget that says
	// when it was read: without one it would wait for ever.
	if (did.beats > 0 || did.measured) && (c.budget == nil || c.budget.read == nil) {
		c.t.Errorf("%s waits for the recorder's beats, but the command's budget tells no reading (fakeBudget.read)", test)
		end.err = refused
		return end
	}
	// beat moves the clock by one beat of the recorder and waits for the
	// next reading of the container's use.
	beat := func() bool {
		// What was read before this beat is not the beat's reading.
		select {
		case <-c.budget.read:
		default:
		}
		c.clock.Advance(pollEvery)
		select {
		case <-c.budget.read:
			return true
		case <-ctx.Done():
			return false
		}
	}
	for range did.beats {
		if !beat() {
			end.err = refused
			return end
		}
	}
	for did.measured && !c.budget.wasAsked(pid) {
		if !beat() {
			end.err = refused
			return end
		}
	}
	for _, file := range did.opens {
		if _, err := os.ReadFile(filepath.Join(call.dir, file)); err != nil {
			end.err = err
			return end
		}
	}
	for _, file := range did.kit {
		body, err := os.ReadFile(filepath.Join(valueOf(call.env, c.kitVar("dir")), file))
		if err != nil {
			end.err = err
			return end
		}
		c.mu.Lock()
		if c.kitRead == nil {
			c.kitRead = map[string]string{}
		}
		c.kitRead[file] = string(body)
		c.mu.Unlock()
	}
	c.happened("opened " + test)
	if !c.await(ctx, "opened", did.until) {
		end.err = refused
		return end
	}
	if did.hangs {
		c.clock.Advance(24 * time.Hour)
		<-ctx.Done()
		end.err = refused
		return end
	}
	if did.uses != "" {
		if err := os.WriteFile(valueOf(call.env, c.kitVar("use")), []byte(did.uses), 0o600); err != nil {
			end.err = err
			return end
		}
	}
	for kind, body := range did.catalogs {
		file := valueOf(call.env, c.kitVar("catalog"))
		if kind != "" {
			file = filepath.Join(valueOf(call.env, c.kitVar("catalogs")), kind+".json")
		}
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			end.err = err
			return end
		}
	}
	if did.stops {
		c.cancel()
		end.err = refused
		return end
	}
	leave(c.t, valueOf(call.env, "GOCOVERDIR"), did.left)
	if !did.noProfile {
		profile, _ := strings.CutPrefix(call.args[len(call.args)-1], "-test.coverprofile=")
		if err := os.WriteFile(profile, []byte("mode: set\n"+did.profile), 0o600); err != nil {
			end.err = err
			return end
		}
	}
	if did.fails || (did.failsBeside && beside) {
		end.err, end.killed = refused, did.killed
	}
	if did.cut {
		end.err, end.cut = refused, true
	}
	return end
}

// count answers how many commits of the trunk's history lie after from up
// to to, for the range "<from>..<to>".
func (c *clone) count(between string) (int, bool) {
	from, to, ok := strings.Cut(between, "..")
	if !ok {
		return 0, false
	}
	if from == "HEAD" {
		from = c.commits[0]
	}
	if to == "HEAD" {
		to = c.commits[0]
	}
	if from == to {
		return 0, true
	}
	older, newer := slices.Index(c.history, from), slices.Index(c.history, to)
	if older < 0 || newer < 0 {
		return 0, false
	}
	return max(newer-older, 0), true
}

func (c *clone) stream(_ context.Context, _ string, _, _ io.Writer, name string, args ...string) error {
	c.calls = append(c.calls, name+" "+strings.Join(args, " "))
	return nil
}

func (c *clone) blob(_ context.Context, _, rev, file string) ([]byte, error) {
	if c.broken || (c.brokenFile != "" && file == c.brokenFile) {
		return nil, fail.New(codeGit, "git gave no answer")
	}
	if body, ok := c.blobs[rev+":"+file]; ok {
		return []byte(body), nil
	}
	return nil, nil
}

func (c *clone) write(file, body string) {
	c.t.Helper()
	full := filepath.Join(c.root, filepath.FromSlash(file))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		c.t.Fatalf("make the directory of %s: %v", file, err)
	}
	if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
		c.t.Fatalf("write %s: %v", file, err)
	}
}

// do runs the command in the clone's world, by the clone's config.
func (c *clone) do(stdout io.Writer, args ...string) error {
	args = withConfig(args, c.config)
	c.workspace(args)
	c.cfg = loadConfig(c.t, c.config)
	c.clock = clock.NewFake(c.now)
	stderr := c.stderr
	if stderr == nil {
		stderr = io.Discard
	}
	w := world{getenv: func(name string) string { return c.env[name] }, programs: c, clock: c.clock, links: func() ([]string, bool) { return c.links, !c.blind }, tests: c}
	w.budget = func() budget {
		if c.budget != nil {
			return c.budget
		}
		return &fakeBudget{l: limits{Cores: 1, Source: "a test's machine: 1 CPU, memory not gated"}}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.cancel = cancel
	return command(ctx, args, w, stdout, stderr)
}

// writeMap writes a map beside the clone and returns the file.
func (c *clone) writeMap(name string, m *testimpact.Map) string {
	c.t.Helper()
	var buf bytes.Buffer
	if err := m.Write(&buf); err != nil {
		c.t.Fatalf("write the map: %v", err)
	}
	file := filepath.Join(c.t.TempDir(), name)
	if err := os.WriteFile(file, buf.Bytes(), 0o600); err != nil {
		c.t.Fatalf("write the map: %v", err)
	}
	return file
}

func (c *clone) plan(args ...string) (testimpact.Plan, string) {
	c.t.Helper()
	out := filepath.Join(c.t.TempDir(), "plan.json")
	if err := c.do(io.Discard, append([]string{"plan", "-root", c.root, "-out", out}, args...)...); err != nil {
		c.t.Fatalf("plan: %v", err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		c.t.Fatalf("read the plan: %v", err)
	}
	var p testimpact.Plan
	if err := json.Unmarshal(data, &p); err != nil {
		c.t.Fatalf("read the plan: %v", err)
	}
	return p, out
}

// The commits of the tests' clone.
var (
	firstCommit  = strings.Repeat("1", 40)
	secondCommit = strings.Repeat("2", 40)
	sideCommit   = strings.Repeat("5", 40)
)

const (
	libraryBefore = "package p\n\nfunc F() int { return 1 }\n\nfunc G() int { return 2 }\n\nfunc Unused() {}\n"
	libraryAfter  = "package p\n\nfunc F() int { return New() }\n\nfunc G() int { return 2 }\n\nfunc New() int { return 3 }\n"
	testsOfA      = "package a\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) {}\n\nfunc TestG(t *testing.T) {}\n"
)

// twoTests is a clone with one library and two tests, the library changed
// in the working tree since the first commit, and the map of that commit:
// TestF executed F, TestG executed G.
func twoTests(t *testing.T) (*clone, *testimpact.Map) {
	t.Helper()
	c := newClone(t)
	c.commits = []string{firstCommit, "trunk"}
	c.ancestors = []string{firstCommit + " trunk"}
	c.blobs[firstCommit+":libs/p/p.go"] = libraryBefore
	c.blobs[firstCommit+":e2e/a/a_test.go"] = testsOfA
	c.write("libs/p/p.go", libraryAfter)
	c.write("e2e/a/a_test.go", testsOfA)
	c.changed = "M\x00libs/p/p.go\x00"
	m := testimpact.Build(firstCommit, "e2e", []string{"libs/p/p.go#Unused"}, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestF", Passed: true, Millis: 400_000}, Funcs: []string{"libs/p/p.go#F"}},
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestG", Passed: true, Millis: 500_000}, Funcs: []string{"libs/p/p.go#G"}},
	}, map[string]testimpact.Package{"e2e/a": {Imports: []string{"libs/p"}}, "libs/p": {}})
	m.FullCommit, m.FullAt = firstCommit, theDay.Add(-time.Hour).Format(time.RFC3339)
	return c, m
}

func names(picks []testimpact.Pick) []string {
	var out []string
	for _, pick := range picks {
		out = append(out, pick.Name)
	}
	return out
}

func TestPlanReadsTheChangesFromGitWithTheirNamesWhole(t *testing.T) {
	t.Parallel()
	c, m := twoTests(t)
	file := c.writeMap("e2e.json.gz", m)
	// Names git would quote or cut without -z: a tab, a quote, a newline, a
	// letter outside ASCII; one of them tracked and changed, the others new.
	c.changed += "M\x00docs/a\tb \"c\".md\x00"
	c.untracked = "docs/d\ne.md\x00docs/é.md\x00"
	p, _ := c.plan("-module", "e2e", "-map", file, "-trunk", "trunk")
	if p.Mode != testimpact.ModePicked || !slices.Equal(names(p.Picks), []string{"TestF"}) {
		t.Errorf("plan = %s %q, want TestF alone picked: F changed in the working tree", p.Mode, names(p.Picks))
	}
	if want := []string{"docs/a\tb \"c\".md", "docs/d\ne.md", "docs/é.md"}; !slices.Equal(p.Unreached, want) {
		t.Errorf("unreached = %q, want %q", p.Unreached, want)
	}
	if p.Changed != 4 {
		t.Errorf("changed = %d, want 4", p.Changed)
	}
	if want := "git diff --name-status --no-renames -z " + firstCommit; !slices.Contains(c.calls, want) {
		t.Errorf("git was asked %q, want %q among it", c.calls, want)
	}

	// Between two commits: git is asked for both, and for no untracked file.
	c.commits = append(c.commits, secondCommit)
	c.history = []string{firstCommit, secondCommit}
	c.calls = nil
	out := filepath.Join(t.TempDir(), "plan.json")
	c.blobs[secondCommit+":libs/p/p.go"] = libraryAfter
	c.blobs[secondCommit+":e2e/a/a_test.go"] = testsOfA
	c.tracked = "e2e/a/a_test.go\x00"
	_ = c.do(io.Discard, "plan", "-root", c.root, "-module", "e2e", "-map", file, "-head", secondCommit, "-out", out)
	if want := "git diff --name-status --no-renames -z " + firstCommit + " " + secondCommit; !slices.Contains(c.calls, want) || slices.Contains(c.calls, "git ls-files --others --exclude-standard -z") {
		t.Errorf("git was asked %q, want %q and no untracked files", c.calls, want)
	}
}

// With -base, the change is what differs between the base and the tree
// under test, each file compared from the map's commit; what landed between
// the map's commit and the base is no part of it: a workflow changed there
// runs no test by itself.
func TestPlanJudgesOnlyTheChangeFromItsBase(t *testing.T) {
	t.Parallel()
	c, m := twoTests(t)
	c.config = exampleConfigFile(t)
	file := c.writeMap("e2e.json.gz", m)
	c.commits = append(c.commits, secondCommit)
	c.history = []string{firstCommit, secondCommit}
	c.diffs = map[string]string{
		firstCommit:                      "M\x00libs/p/p.go\x00M\x00.github/workflows/ci.yml\x00",
		secondCommit:                     "M\x00libs/p/p.go\x00",
		firstCommit + " " + secondCommit: "M\x00.github/workflows/ci.yml\x00",
	}
	p, _ := c.plan("-module", "e2e", "-map", file, "-trunk", "trunk", "-base", secondCommit)
	if p.Mode != testimpact.ModePicked || !slices.Equal(names(p.Picks), []string{"TestF"}) {
		t.Errorf("plan = %s %q (%q), want TestF alone picked: F changed, and the workflow before the base", p.Mode, names(p.Picks), p.Full)
	}
	if p.Changed != 1 {
		t.Errorf("changed = %d, want 1", p.Changed)
	}

	// The same workflow in the change itself runs every test.
	c.diffs[secondCommit] += "M\x00.github/workflows/ci.yml\x00"
	c.diffs[firstCommit+" "+secondCommit] = ""
	if p, _ := c.plan("-module", "e2e", "-map", file, "-trunk", "trunk", "-base", secondCommit); p.Mode != testimpact.ModeFull {
		t.Errorf("plan = %s, want every test: the change touches the workflow", p.Mode)
	}
}

// A file that a landing changed before the base and the change changes
// again is judged by what the change did to it, which the plan reads from
// the base: G, which only the landing changed, is no part of the change.
func TestPlanJudgesAFileALandingChangedByWhatTheChangeDidToIt(t *testing.T) {
	t.Parallel()
	c, m := twoTests(t)
	file := c.writeMap("e2e.json.gz", m)
	c.commits = append(c.commits, secondCommit)
	c.history = []string{firstCommit, secondCommit}
	landed := strings.Replace(libraryBefore, "return 2", "return 4", 1)
	c.blobs[secondCommit+":libs/p/p.go"] = landed
	c.blobs[secondCommit+":e2e/a/a_test.go"] = testsOfA
	c.write("libs/p/p.go", strings.Replace(landed, "return 1", "return 5", 1))
	c.diffs = map[string]string{
		firstCommit:                      "M\x00libs/p/p.go\x00",
		secondCommit:                     "M\x00libs/p/p.go\x00",
		firstCommit + " " + secondCommit: "M\x00libs/p/p.go\x00",
	}
	p, _ := c.plan("-module", "e2e", "-map", file, "-trunk", "trunk", "-base", secondCommit)
	if p.Mode != testimpact.ModePicked || !slices.Equal(names(p.Picks), []string{"TestF"}) {
		t.Errorf("plan = %s %q (%q), want TestF alone picked: the change edits F, and G landed before the base", p.Mode, names(p.Picks), p.Full)
	}
}

// The plan the gate reads carries each pick's first reason alone; with
// -attribution it carries every reason too, by its place in pickReasons.
func TestPlanWritesEveryReasonOfAPickOnlyWhenAskedTo(t *testing.T) {
	t.Parallel()
	c, m := twoTests(t)
	file := c.writeMap("e2e.json.gz", m)
	for _, attribution := range []bool{false, true} {
		args := []string{"-module", "e2e", "-map", file, "-trunk", "trunk"}
		if attribution {
			args = append(args, "-attribution")
		}
		p, out := c.plan(args...)
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatalf("read the plan: %v", err)
		}
		want := []string{}
		if attribution {
			want = []string{"executed libs/p/p.go F, which changed"}
		}
		got := []string{}
		for _, pick := range p.Picks {
			for _, at := range pick.All {
				got = append(got, p.PickReasons[at])
			}
		}
		written := bytes.Contains(data, []byte(`"pickReasons"`)) || bytes.Contains(data, []byte(`"All"`))
		if !slices.Equal(got, want) || written != attribution {
			t.Errorf("-attribution %v: reasons %q, written %v; want %q, written %v", attribution, got, written, want, attribution)
		}
	}
}

// A file of the map's commit that git does not hand over is not a file the
// commit does not have: the plan fails rather than read every changed file
// as new.
func TestPlanFailsWhenGitDoesNotAnswer(t *testing.T) {
	t.Parallel()
	c, m := twoTests(t)
	c.broken = true
	err := c.do(io.Discard, "plan", "-root", c.root, "-module", "e2e", "-map", c.writeMap("e2e.json.gz", m))
	if !fail.Has(err, codeGit) {
		t.Errorf("plan with a git that gives no file: %v, want %s", err, codeGit)
	}
}

func TestParseNameStatusReadsStatusAndNamePairs(t *testing.T) {
	t.Parallel()
	got := parseNameStatus([]byte("M\x00a.go\x00A\x00dir/new file.go\x00D\x00gone\tfile\x00T\x00link\x00"))
	want := []testimpact.Change{{Path: "a.go", Status: 'M'}, {Path: "dir/new file.go", Status: 'A'}, {Path: "gone\tfile", Status: 'D'}, {Path: "link", Status: 'M'}}
	if !slices.Equal(got, want) {
		t.Errorf("parseNameStatus = %+v, want %+v", got, want)
	}
	if got := parseNameStatus(nil); len(got) != 0 {
		t.Errorf("parseNameStatus of nothing = %+v", got)
	}
}

func TestPlanTrustsOnlyAMapOfThisModuleRecordedOnTheTrunk(t *testing.T) {
	t.Parallel()
	r, m := twoTests(t)
	trusted := r.writeMap("e2e.json.gz", m)
	// A commit the trunk does not hold: a branch's.
	r.commits = append(r.commits, sideCommit)
	r.blobs[sideCommit+":libs/p/p.go"] = libraryBefore
	// With no trunk named the map of the branch's commit is trusted, and
	// git counts the commits of HEAD's history after it.
	r.history = []string{sideCommit, firstCommit}
	offTrunk := *m
	offTrunk.Commit = sideCommit
	otherModule := *m
	otherModule.Module = "libs/p"
	short := *m
	short.Commit = firstCommit[:12]
	unknown := *m
	unknown.Commit = strings.Repeat("ab", 20)

	cases := []struct {
		name string
		args []string
		want string
	}{
		{"a map of the trunk", []string{"-map", trusted, "-trunk", "trunk"}, ""},
		{"a map of a branch's commit", []string{"-map", r.writeMap("m", &offTrunk), "-trunk", "trunk"}, "is not on the trunk"},
		{"a map of a branch's commit, with no trunk named", []string{"-map", r.writeMap("m", &offTrunk)}, ""},
		{"a trunk the clone does not have", []string{"-map", trusted, "-trunk", "origin/none"}, "is not in this clone"},
		{"a map of another module", []string{"-map", r.writeMap("m", &otherModule), "-trunk", "trunk"}, "the map is of the module libs/p"},
		{"a map that names part of a commit", []string{"-map", r.writeMap("m", &short), "-trunk", "trunk"}, "names no whole commit"},
		{"a map of a commit the clone does not have", []string{"-map", r.writeMap("m", &unknown), "-trunk", "trunk"}, "is not in this clone"},
		{"no map", []string{"-map", filepath.Join(r.root, "none.json.gz")}, "is not there"},
	}
	for _, c := range cases {
		p, _ := r.plan(append([]string{"-module", "e2e"}, c.args...)...)
		if c.want == "" {
			if p.Mode == testimpact.ModeFull {
				t.Errorf("%s: every test runs (%q), want the map read", c.name, p.Full)
			}
			continue
		}
		if p.Mode != testimpact.ModeFull || p.MapCommit != "" || len(p.Full) != 1 || !strings.Contains(p.Full[0], c.want) {
			t.Errorf("%s: plan = %s %q, want every test for want of a map, saying %q", c.name, p.Mode, p.Full, c.want)
		}
	}
}

func TestPlanForARecordingSaysWhenEveryTestIsDueAndInHowManyShards(t *testing.T) {
	t.Parallel()
	r, m := twoTests(t)
	fresh := r.writeMap("fresh", m)
	old := *m
	old.FullAt = theDay.Add(-8 * 24 * time.Hour).Format(time.RFC3339)
	undated := *m
	undated.FullAt = ""

	outputs := filepath.Join(t.TempDir(), "outputs")
	p, _ := r.plan("-module", "e2e", "-map", fresh, "-full-after", "168h", "-shards", "12", "-shards-out", outputs)
	// TestF took 400 s when recorded, more than the 300 s of a shard, but it
	// is one test, and no shard is made for no test.
	if p.Mode != testimpact.ModePicked || !slices.Equal(p.Shards, []int{0}) {
		t.Errorf("a map with a full recording of an hour ago: plan = %s, shards %v, want picked in shard [0]", p.Mode, p.Shards)
	}
	if data, err := os.ReadFile(outputs); err != nil || string(data) != "shards=[0]\ncount=1\n" {
		t.Errorf("the job's outputs = %q, %v", data, err)
	}
	p, _ = r.plan("-module", "e2e", "-map", r.writeMap("old", &old), "-full-after", "168h", "-shards", "12")
	if p.Instead == nil || p.Instead.Since != firstCommit || p.Instead.Mode != testimpact.ModePicked || !slices.Equal(p.Instead.Picks, []string{"e2e/a TestF"}) {
		t.Errorf("a full recording of eight days ago: the plan it takes the place of is %+v, want TestF picked", p.Instead)
	}
	if p.Mode != testimpact.ModeFull || len(p.Picks) != 0 || len(p.Shards) != 2 || !strings.Contains(strings.Join(p.Full, " "), "more than 168h") {
		// Two tests, of 900 s together when recorded: a shard for each.
		t.Errorf("a full recording of eight days ago: plan = %s %q, %d shards, want every test in 2", p.Mode, p.Full, len(p.Shards))
	}
	p, _ = r.plan("-module", "e2e", "-map", r.writeMap("undated", &undated), "-full-after", "168h", "-shards", "12")
	if p.Mode != testimpact.ModeFull || len(p.Shards) != 2 {
		t.Errorf("a map that does not say when every test was recorded: plan = %s in %d shards, want every test in 2", p.Mode, len(p.Shards))
	}
	// The gate does not ask: an old full recording is no reason to run all.
	p, _ = r.plan("-module", "e2e", "-map", r.writeMap("old", &old))
	if p.Mode != testimpact.ModePicked {
		t.Errorf("the gate's plan from a map with an old full recording: %s, want picked", p.Mode)
	}
	r.changed = ""
	p, _ = r.plan("-module", "e2e", "-map", fresh, "-full-after", "168h", "-shards", "12", "-shards-out", outputs)
	if p.Mode != testimpact.ModeEmpty || len(p.Shards) != 0 {
		t.Errorf("no change: plan = %s, shards %v, want empty and no shard", p.Mode, p.Shards)
	}
	if data, err := os.ReadFile(outputs); err != nil || !strings.HasSuffix(string(data), "shards=[]\ncount=0\n") {
		t.Errorf("the job's outputs for no shard = %q, %v", data, err)
	}
	// A date yet to come is no recent recording.
	ahead := *m
	ahead.FullAt = theDay.Add(time.Hour).Format(time.RFC3339)
	r.changed = "M\x00libs/p/p.go\x00"
	p, _ = r.plan("-module", "e2e", "-map", r.writeMap("ahead", &ahead), "-full-after", "168h", "-shards", "12")
	if p.Mode != testimpact.ModeFull || !strings.Contains(strings.Join(p.Full, " "), "yet to come") {
		t.Errorf("a full recording dated an hour ahead: plan = %s %q, want every test", p.Mode, p.Full)
	}
}

func TestMergeCarriesTheTestsALandingDoesNotReach(t *testing.T) {
	t.Parallel()
	r, before := twoTests(t)
	previous := r.writeMap("before", before)
	_, plan := r.plan("-module", "e2e", "-map", previous)

	packages := map[string]testimpact.Package{"e2e/a": {Imports: []string{"libs/p"}}, "libs/p": {}}
	recorded := testimpact.Build(secondCommit, "e2e", nil, []testimpact.Recorded{
		// This time it did not get as far as F: what it does differs from
		// run to run.
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestF", Passed: true, Millis: 7}, Funcs: []string{"libs/p/p.go#New"}},
	}, packages)
	shard := r.writeMap("shard", recorded)
	out := filepath.Join(t.TempDir(), "map.json.gz")
	var stdout bytes.Buffer
	if err := r.do(&stdout, "merge", "-root", r.root, "-previous", previous, "-plan", plan, "-out", out, shard); err != nil {
		t.Fatalf("merge: %v", err)
	}
	if !strings.Contains(stdout.String(), "1 tests recorded at "+secondCommit+", 1 carried from the map of "+firstCommit) {
		t.Errorf("printed %q, want one test recorded and one carried", stdout.String())
	}
	m, problem := readMap(out)
	if m == nil {
		t.Fatalf("the map: %s", problem)
	}
	if m.Commit != secondCommit || m.FullCommit != firstCommit || m.FullAt != before.FullAt {
		t.Errorf("the map is of %s, full recording %s at %s; want of %s with the full recording of the map before", m.Commit, m.FullCommit, m.FullAt, secondCommit)
	}
	// Unused went with the landing; New came, and G is as it was.
	// ("(vars)" stands for the file's package-level variables.)
	if want := []string{"libs/p/p.go#(vars)", "libs/p/p.go#F", "libs/p/p.go#G", "libs/p/p.go#New"}; !slices.Equal(m.Funcs, want) {
		t.Errorf("functions = %q, want %q", m.Funcs, want)
	}
	executed := map[string][]string{}
	for _, test := range m.Tests {
		for _, at := range test.Executed {
			executed[test.Name] = append(executed[test.Name], m.Funcs[at])
		}
	}
	if !slices.Equal(executed["TestF"], []string{"libs/p/p.go#F", "libs/p/p.go#New"}) || !slices.Equal(executed["TestG"], []string{"libs/p/p.go#G"}) || len(m.Tests) != 2 {
		t.Errorf("executed = %q, want TestF with what it did now and before, and TestG as carried", executed)
	}

	// A test the plan picked whose shard was lost: not carried, so the map
	// does not hold it and it is always selected.
	lost := testimpact.Build(secondCommit, "e2e", nil, nil, packages)
	if err := r.do(&stdout, "merge", "-root", r.root, "-previous", previous, "-plan", plan, "-out", out, r.writeMap("lost", lost)); err != nil {
		t.Fatalf("merge: %v", err)
	}
	if m, _ := readMap(out); m == nil || len(m.Tests) != 1 || m.Tests[0].Name != "TestG" {
		t.Errorf("with TestF's shard lost the map holds %+v, want TestG alone", m)
	}

	// Shards of a plan of every test carry nothing, and say when.
	all := filepath.Join(t.TempDir(), "all.json")
	data, err := json.Marshal(testimpact.Plan{Module: "e2e", Mode: testimpact.ModeFull})
	if err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	if err := os.WriteFile(all, data, 0o600); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	if err := r.do(&stdout, "merge", "-root", r.root, "-previous", previous, "-plan", all, "-out", out, shard); err != nil {
		t.Fatalf("merge: %v", err)
	}
	if m, _ := readMap(out); m == nil || len(m.Tests) != 1 || m.FullCommit != secondCommit || m.FullAt != theDay.Format(time.RFC3339) {
		t.Errorf("the shards of a plan of every test: %+v, want what was recorded alone, stamped as a full recording of now", m)
	}
}

// The recording of every test is the backstop: a test that fails in it and
// that the plan for the changes since the map would not have picked is a
// MISS, and backstop fails for that and for nothing else.
func TestBackstopHoldsARecordingOfEveryTestAgainstThePlanItReplaced(t *testing.T) {
	t.Parallel()
	r, before := twoTests(t)
	previous := r.writeMap("before", before)
	dir := t.TempDir()
	plan := filepath.Join(dir, "plan.json")
	writePlan := func(p testimpact.Plan) {
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatalf("write the plan: %v", err)
		}
		if err := os.WriteFile(plan, data, 0o600); err != nil {
			t.Fatalf("write the plan: %v", err)
		}
	}
	instead := &testimpact.Instead{Since: firstCommit, Mode: testimpact.ModePicked, Picks: []string{"e2e/a TestF"}}
	writePlan(testimpact.Plan{Module: "e2e", Mode: testimpact.ModeFull, Instead: instead})
	recording := func(tests ...testimpact.Recorded) string {
		return r.writeMap("shard", testimpact.Build(secondCommit, "e2e", nil, tests, nil))
	}
	test := func(name string, passed bool) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: "e2e/a", Name: name, Passed: passed}, Funcs: []string{"libs/p/p.go#" + name[4:]}}
	}
	out, recorded, summary := filepath.Join(dir, "map.json.gz"), filepath.Join(dir, "recorded.json"), filepath.Join(dir, "summary.md")
	run := func(shard string) (string, error) {
		var stdout bytes.Buffer
		if err := r.do(&stdout, "merge", "-root", r.root, "-previous", previous, "-plan", plan, "-recorded", recorded, "-out", out, shard); err != nil {
			t.Fatalf("merge: %v", err)
		}
		err := r.do(&stdout, "backstop", "-root", r.root, "-plan", plan, "-recorded", recorded, "-summary", summary)
		return stdout.String(), err
	}
	// The test the plan had picked fails: the selection would have run it.
	printed, err := run(recording(test("TestF", false), test("TestG", true)))
	if err != nil || !strings.Contains(printed, "2 of 2 tests that were to be recorded were recorded, 0 were not, 1 failed") ||
		!strings.Contains(printed, "in place of a plan of 1 tests for the changes since the map's commit "+firstCommit+"; 0 MISS") {
		t.Errorf("a picked test fails in the recording of every test: %v, printed %q, want no MISS", err, printed)
	}
	// The test the plan had not picked fails.
	printed, err = run(recording(test("TestF", true), test("TestG", false)))
	if !fail.Has(err, codeFailed) || !strings.Contains(printed, "testimpact: MISS e2e/a TestG: it failed in the recording of every test") {
		t.Errorf("an unpicked test fails in the recording of every test: %v, printed %q, want %s and the MISS of TestG", err, printed, codeFailed)
	}
	if text, _ := os.ReadFile(summary); !strings.Contains(string(text), "**MISS: 1**") || !strings.Contains(string(text), "- MISS `e2e/a TestG`") {
		t.Errorf("the summary %q, want the MISS of TestG", text)
	}
	if m, _ := readMap(out); m == nil || len(m.Tests) != 2 || m.Tests[1].Passed || m.FullCommit != secondCommit {
		t.Errorf("the map after a MISS: %+v, want it written, a full recording, with TestG as failed", m)
	}
	// A shard was lost: the test it held is named as not recorded, which is
	// no MISS.
	printed, err = run(recording(test("TestF", true)))
	if err != nil || !strings.Contains(printed, "1 of 2 tests that were to be recorded were recorded, 1 were not") || !strings.Contains(printed, "testimpact: not recorded: e2e/a TestG") {
		t.Errorf("a lost shard: %v, printed %q, want TestG named as not recorded and no failure", err, printed)
	}
	// A recording of the plan's own picks has nothing to be held against.
	writePlan(testimpact.Plan{Module: "e2e", Mode: testimpact.ModePicked, Picks: []testimpact.Pick{{Package: "e2e/a", Name: "TestF"}}})
	printed, err = run(recording(test("TestF", false)))
	if err != nil || !strings.Contains(printed, "1 of 1 tests that were to be recorded were recorded") || strings.Contains(printed, "MISS") {
		t.Errorf("a recording of the plan's picks: %v, printed %q, want no comparison", err, printed)
	}
}

// A plan that picks nothing needs no shard: the map before is carried to
// the clone's commit.
func TestMergeOfAPlanOfNoTestCarriesTheMapBefore(t *testing.T) {
	t.Parallel()
	r, before := twoTests(t)
	previous := r.writeMap("before", before)
	r.changed = ""
	r.commits = append([]string{secondCommit}, r.commits...)
	r.history = []string{firstCommit, secondCommit}
	p, plan := r.plan("-module", "e2e", "-map", previous, "-shards", "12")
	if p.Mode != testimpact.ModeEmpty || len(p.Shards) != 0 {
		t.Fatalf("plan = %s in shards %v, want empty in none", p.Mode, p.Shards)
	}
	out := filepath.Join(t.TempDir(), "map.json.gz")
	if err := r.do(io.Discard, "merge", "-root", r.root, "-previous", previous, "-plan", plan, "-out", out); err != nil {
		t.Fatalf("merge: %v", err)
	}
	m, _ := readMap(out)
	if m == nil || m.Commit != secondCommit || len(m.Tests) != 2 || m.FullCommit != firstCommit || len(m.Packages) != 2 {
		t.Errorf("the map = %+v, want the two tests and the packages of the map before, at %s", m, secondCommit)
	}
}

// A trunk that was rewritten leaves the map before on a commit the clone
// does not have. A recording of every test then starts afresh instead of
// failing, now and for every landing after.
func TestMergeStartsAfreshWhenTheMapBeforeIsOfACommitTheCloneLacks(t *testing.T) {
	t.Parallel()
	r, before := twoTests(t)
	gone := *before
	gone.Commit = strings.Repeat("ab", 20)
	previous := r.writeMap("before", &gone)
	shard := r.writeMap("shard", testimpact.Build(secondCommit, "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestF", Passed: true}, Funcs: []string{"libs/p/p.go#F"}},
	}, nil))
	out := filepath.Join(t.TempDir(), "map.json.gz")
	var stdout bytes.Buffer
	if err := r.do(&stdout, "merge", "-root", r.root, "-previous", previous, "-out", out, shard); err != nil {
		t.Fatalf("merge of every test over a map of a commit the clone lacks: %v", err)
	}
	if m, _ := readMap(out); m == nil || len(m.Tests) != 1 || m.FullCommit != secondCommit || !strings.Contains(stdout.String(), "nothing is kept from it") {
		t.Errorf("the map = %+v, printed %q, want the recording alone and a line that says so", m, stdout.String())
	}
}

func TestRecordRunsEachTestAloneAndKeepsWhatItDid(t *testing.T) {
	t.Parallel()
	r := newClone(t)
	r.commits = []string{firstCommit}
	r.write("e2e/lib/lib.go", "package lib\n\nfunc Used() int { return 1 }\n\nfunc Other() int { return 2 }\n\nfunc Never() int { return 3 }\n")
	r.write("e2e/host/data/row.txt", "row")
	r.write("e2e/host/host_test.go", "package host\n\nfunc TestUses(t *testing.T) {}\n\nfunc TestOwnMain(t *testing.T) {}\n")
	r.tracked = "e2e/lib/lib.go\x00e2e/host/data/row.txt\x00e2e/host/host_test.go\x00"
	prefix := fixturePrefix
	r.listed = `{"ImportPath": "` + prefix + `e2e/lib", "Dir": "` + filepath.Join(r.root, "e2e", "lib") + `"}
{"ImportPath": "` + prefix + `e2e/host [` + prefix + `e2e/host.test]", "Dir": "` + filepath.Join(r.root, "e2e", "host") + `",
 "TestImports": ["` + prefix + `e2e/lib", "testing"], "TestGoFiles": ["host_test.go"]}
{"ImportPath": "` + prefix + `e2e/host.test", "Dir": "` + filepath.Join(r.root, "e2e", "host") + `"}
`
	// The three functions of lib.go as a profile names them: executed or not.
	profile := func(used, other int) string {
		file := prefix + "e2e/lib/lib.go:"
		return fmt.Sprintf("%s3.17,3.28 1 %d\n%s5.18,5.29 1 %d\n%s7.18,7.29 1 0\n", file, used, file, other, file)
	}
	r.binary = map[string]testRun{
		"TestUses":        {profile: profile(1, 0), prints: "=== RUN   TestUses\n--- PASS: TestUses (0.00s)\nPASS\n"},
		"TestReads":       {profile: profile(0, 1), opens: []string{"data/row.txt"}, prints: "--- PASS: TestReads (0.00s)\nPASS\n"},
		"TestSkips":       {profile: profile(0, 0), prints: "=== RUN   TestSkips\n    host_test.go:9: not here\n--- SKIP: TestSkips (0.00s)\nPASS\n"},
		"TestSkipsInPart": {profile: profile(1, 0), prints: "=== RUN   TestSkipsInPart\n--- PASS: TestSkipsInPart (0.00s)\n    --- SKIP: TestSkipsInPart/part (0.00s)\nPASS\n"},
		"TestFails":       {profile: profile(1, 1), prints: "--- FAIL: TestFails (0.00s)\nFAIL\n", fails: true},
		// A fuzz target runs its seeds and an example its output check
		// under go test: both are tests of the gate, listed and recorded.
		"FuzzParse":    {profile: profile(0, 1), prints: "=== RUN   FuzzParse\n--- PASS: FuzzParse (0.00s)\nPASS\n"},
		"Example_wire": {profile: profile(1, 0), prints: "=== RUN   Example_wire\n--- PASS: Example_wire (0.00s)\nPASS\n"},
		"BenchmarkIt":  {profile: profile(1, 1), prints: "PASS\n"},
	}

	out := filepath.Join(t.TempDir(), "map.json.gz")
	var stdout bytes.Buffer
	err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-out", out)
	if !fail.Has(err, codeFailed) {
		t.Fatalf("record: %v, want %s for the one test that fails\n%s", err, codeFailed, stdout.String())
	}
	m, problem := readMap(out)
	if m == nil {
		t.Fatalf("the map: %s", problem)
	}
	if m.Commit != firstCommit || m.Module != "e2e" {
		t.Errorf("the map is of %s at %s, want of e2e at %s", m.Module, m.Commit, firstCommit)
	}
	if !slices.Contains(m.Funcs, "e2e/lib/lib.go#Never") {
		t.Errorf("functions = %q, want the one no test executed among them", m.Funcs)
	}
	if !slices.Equal(m.Packages["e2e/host"].Imports, []string{"e2e/lib"}) {
		t.Errorf("packages = %+v, want e2e/host importing e2e/lib", m.Packages)
	}
	type did struct {
		passed, skipped bool
		executed, read  string
	}
	got := map[string]did{}
	for _, test := range m.Tests {
		var executed []string
		for _, at := range test.Executed {
			executed = append(executed, m.Funcs[at])
		}
		got[test.Name] = did{test.Passed, test.Skipped, strings.Join(executed, " "), strings.Join(test.Read, " ")}
	}
	want := map[string]did{
		"TestUses":        {true, false, "e2e/lib/lib.go#Used", ""},
		"TestReads":       {true, false, "e2e/lib/lib.go#Other", "e2e/host/data/row.txt"},
		"TestSkips":       {true, true, "", ""},
		"TestSkipsInPart": {true, true, "e2e/lib/lib.go#Used", ""},
		"TestFails":       {false, false, "e2e/lib/lib.go#Other e2e/lib/lib.go#Used", ""},
		// Its test file declares it and the binary does not list it (a
		// TestMain of its own): run all the same, it left no profile.
		"TestOwnMain":  {true, false, "", ""},
		"FuzzParse":    {true, false, "e2e/lib/lib.go#Other", ""},
		"Example_wire": {true, false, "e2e/lib/lib.go#Used", ""},
	}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s: recorded %+v, want %+v", name, got[name], w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("recorded %d tests, want %d", len(got), len(want))
	}

	// By a plan: only the tests it picks.
	plan := filepath.Join(t.TempDir(), "plan.json")
	writePlan := func(p testimpact.Plan) {
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatalf("write the plan: %v", err)
		}
		if err := os.WriteFile(plan, data, 0o600); err != nil {
			t.Fatalf("write the plan: %v", err)
		}
	}
	writePlan(testimpact.Plan{Module: "e2e", Mode: testimpact.ModePicked, Picks: []testimpact.Pick{{Package: "e2e/host", Name: "TestReads"}}})
	if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-plan", plan, "-out", out); err != nil {
		t.Fatalf("record by a plan: %v", err)
	}
	if m, _ := readMap(out); m == nil || len(m.Tests) != 1 || m.Tests[0].Name != "TestReads" || len(m.Packages) == 0 {
		t.Errorf("recorded by a plan of TestReads: %+v, want that test alone, with the packages", m)
	}
	// A plan that picks nothing records nothing but the packages, and
	// builds no test binary for it.
	writePlan(testimpact.Plan{Module: "e2e", Mode: testimpact.ModeEmpty})
	r.calls = nil
	if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-plan", plan, "-out", out); err != nil {
		t.Fatalf("record by an empty plan: %v", err)
	}
	if m, _ := readMap(out); m == nil || len(m.Tests) != 0 || len(m.Packages) == 0 {
		t.Errorf("recorded by an empty plan: %+v, want no test, with the packages", m)
	}
	if slices.ContainsFunc(r.calls, func(call string) bool { return strings.HasPrefix(call, "go test -c") }) {
		t.Errorf("an empty plan built a test binary: %q", r.calls)
	}
	// A plan of another module is refused.
	writePlan(testimpact.Plan{Module: "libs/p", Mode: testimpact.ModePicked})
	if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-plan", plan, "-out", out); !fail.Has(err, entry.CodeUsage) {
		t.Errorf("record by a plan of another module: %v, want %s", err, entry.CodeUsage)
	}
}

func TestActionPrintsWhatTheStepDoesWithAPlan(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cases := []struct {
		name string
		plan testimpact.Plan
		mode string
		want string
	}{
		{"shadow, a picked plan: every test, then the comparison", testimpact.Plan{Mode: testimpact.ModePicked, MapCommit: "c"}, "shadow", "shadow"},
		{"shadow, an empty plan", testimpact.Plan{Mode: testimpact.ModeEmpty, MapCommit: "c"}, "shadow", "shadow"},
		{"shadow, a plan of every test", testimpact.Plan{Mode: testimpact.ModeFull, MapCommit: "c"}, "shadow", "shadow"},
		{"shadow, no map: as before there was one", testimpact.Plan{Mode: testimpact.ModeFull}, "shadow", "affected"},
		{"a mode it does not know keeps no test from running", testimpact.Plan{Mode: testimpact.ModeEmpty, MapCommit: "c"}, "ON", "shadow"},
		{"no mode named", testimpact.Plan{Mode: testimpact.ModeEmpty, MapCommit: "c"}, "", "shadow"},
		{"on, a picked plan: the picked tests", testimpact.Plan{Mode: testimpact.ModePicked, MapCommit: "c"}, "on", "picked"},
		{"on, an empty plan: nothing", testimpact.Plan{Mode: testimpact.ModeEmpty, MapCommit: "c"}, "on", "none"},
		{"on, a plan of every test", testimpact.Plan{Mode: testimpact.ModeFull, MapCommit: "c"}, "on", "every"},
		{"on, no map: as before there was one", testimpact.Plan{Mode: testimpact.ModeFull}, "on", "affected"},
	}
	for at, c := range cases {
		data, err := json.Marshal(c.plan)
		if err != nil {
			t.Fatalf("write the plan: %v", err)
		}
		file := filepath.Join(dir, strconv.Itoa(at)+".json")
		if err := os.WriteFile(file, data, 0o600); err != nil {
			t.Fatalf("write the plan: %v", err)
		}
		var stdout bytes.Buffer
		args := []string{"action", "-plan", file}
		if c.mode != "" {
			args = append(args, "-mode", c.mode)
		}
		if err := run(context.Background(), args, os.Getenv, nil, &stdout, io.Discard); err != nil || stdout.String() != c.want+"\n" {
			t.Errorf("%s: printed %q, %v, want %q", c.name, stdout.String(), err, c.want)
		}
	}
	// A plan whose mode the tool does not know is no plan to act on.
	odd := filepath.Join(dir, "odd.json")
	if err := os.WriteFile(odd, []byte(`{"mode": "some"}`), 0o600); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	if err := run(context.Background(), []string{"action", "-plan", odd, "-mode", "on"}, os.Getenv, nil, io.Discard, io.Discard); !fail.Has(err, codeRead) {
		t.Errorf("a plan of an unknown mode: %v, want %s", err, codeRead)
	}
}

// A recording of every test that left no shard writes no map: a map stamped
// as a full recording would put the next one off by a day.
func TestMergeOfEveryTestWithoutAShardWritesNoMap(t *testing.T) {
	t.Parallel()
	r, before := twoTests(t)
	previous := r.writeMap("before", before)
	plan := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(plan, []byte(`{"module": "e2e", "mode": "full"}`), 0o600); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	out := filepath.Join(t.TempDir(), "map.json.gz")
	if err := r.do(io.Discard, "merge", "-root", r.root, "-previous", previous, "-plan", plan, "-out", out); !fail.Has(err, codeRead) {
		t.Errorf("merge of every test without a shard: %v, want %s", err, codeRead)
	}
	if _, err := os.Stat(out); err == nil {
		t.Errorf("merge of every test without a shard wrote a map")
	}
}

// A recording of every test of which a shard is lost writes no map either: each
// test of that shard would be one the map does not hold, which every plan
// selects, and the next recording of every test would be put off. It is lost
// where the plan says that the plain pass has more shards than there are: a
// variant's shards stand for none of these, and where no plan says how many
// there are, none is known to be missing.
func TestMergeOfEveryTestWithAShardLostWritesNoMap(t *testing.T) {
	t.Parallel()
	const two, some = `"mode": "full", "shards": [0, 1]`, `"mode": "picked", "picks": [{"Package": "e2e/a", "Name": "TestF"}, {"Package": "e2e/a", "Name": "TestG"}], "shards": [0, 1]`
	shardOf := func(variant string, tests ...string) *testimpact.Map {
		var recorded []testimpact.Recorded
		for _, name := range tests {
			recorded = append(recorded, testimpact.Recorded{Test: testimpact.Test{Package: "e2e/a", Name: name, Passed: true}, Funcs: []string{"libs/p/p.go#F"}})
		}
		m := testimpact.Build(secondCommit, "e2e", nil, recorded, map[string]testimpact.Package{"e2e/a": {Imports: []string{"libs/p"}}, "libs/p": {}})
		m.Variant = variant
		return m
	}
	first, second, none := shardOf("", "TestF"), shardOf("", "TestG"), shardOf("")
	proxied, more := shardOf("proxy", "TestF"), shardOf("proxy", "TestG")
	for _, c := range []struct {
		name string
		// plan is what the plan says beside its module; "" for no plan.
		plan   string
		shards []*testimpact.Map
		// lost is what merge says when it writes no map; else held are the
		// tests the map holds.
		lost string
		held []string
	}{
		{name: "both shards are there", plan: two, shards: []*testimpact.Map{first, second}, held: []string{"TestF", "TestG"}},
		{name: "one of them holds no test", plan: two, shards: []*testimpact.Map{first, none}, held: []string{"TestF"}},
		{name: "one is lost", plan: two, shards: []*testimpact.Map{first}, lost: "of the 2 shards of a recording of every test only 1 are there"},
		{name: "one is lost, and a variant's is there", plan: two, shards: []*testimpact.Map{first, proxied}, lost: "of the 2 shards of a recording of every test only 1 are there"},
		{name: "only a variant's are there", plan: two, shards: []*testimpact.Map{proxied, more}, lost: "of the 2 shards of a recording of every test only 0 are there"},
		{name: "a variant's is there beside both", plan: two, shards: []*testimpact.Map{first, second, proxied}, held: []string{"TestF", "TestG"}},
		{name: "one of a recording of what a landing reaches is lost", plan: some, shards: []*testimpact.Map{first}, held: []string{"TestF"}},
		{name: "the plan does not say how many there are", plan: `"mode": "full"`, shards: []*testimpact.Map{first}, held: []string{"TestF"}},
		{name: "there is no plan", shards: []*testimpact.Map{first}, held: []string{"TestF"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r, before := twoTests(t)
			out := filepath.Join(t.TempDir(), "map.json.gz")
			args := []string{"merge", "-root", r.root, "-previous", r.writeMap("before", before), "-out", out}
			if c.plan != "" {
				plan := filepath.Join(t.TempDir(), "plan.json")
				if err := os.WriteFile(plan, []byte(`{"module": "e2e", `+c.plan+`}`), 0o600); err != nil {
					t.Fatalf("write the plan: %v", err)
				}
				args = append(args, "-plan", plan)
			}
			for i, shard := range c.shards {
				args = append(args, r.writeMap(strconv.Itoa(i), shard))
			}
			err := r.do(io.Discard, args...)
			if c.lost != "" {
				if !fail.Has(err, codeRead) || !strings.Contains(err.Error(), c.lost+": no map is written, and the map before stays the newest") {
					t.Errorf("merge: %v, want %s for %q", err, codeRead, c.lost)
				}
				if _, err := os.Stat(out); err == nil {
					t.Error("merge wrote a map")
				}
				return
			}
			if err != nil {
				t.Fatalf("merge: %v", err)
			}
			m, problem := readMap(out)
			if m == nil {
				t.Fatalf("read the map: %s", problem)
			}
			var held []string
			for _, test := range m.Tests {
				held = append(held, test.Name)
			}
			if !slices.Equal(held, c.held) {
				t.Errorf("the map holds %q, want %q", held, c.held)
			}
		})
	}
}

// Tests that are no Go tests: each ran against a Go program whose coverage
// profile says what it executed. The map made of them answers a plan like
// any other, with the tests named to it.
func TestImportMakesAMapOfProfilesAndPlanAnswersForTheirTests(t *testing.T) {
	t.Parallel()
	r := newClone(t)
	r.commits = []string{firstCommit}
	const lib = "package lib\n\nfunc Used() int { return 1 }\n\nfunc Other() int { return 2 }\n\nfunc Never() int { return 3 }\n"
	r.write("apps/server/lib/lib.go", lib)
	prefix := fixturePrefix
	r.listed = `{"ImportPath": "` + prefix + `apps/server", "Dir": "` + filepath.Join(r.root, "apps", "server") + `", "Imports": ["` + prefix + `apps/server/lib"]}
{"ImportPath": "` + prefix + `apps/server/lib", "Dir": "` + filepath.Join(r.root, "apps", "server", "lib") + `"}
`
	dir := t.TempDir()
	profile := func(name string, used, other int) string {
		file := filepath.Join(dir, name)
		text := fmt.Sprintf("mode: set\n%[1]s3.17,3.28 1 %[2]d\n%[1]s5.18,5.29 1 %[3]d\n%[1]s7.18,7.29 1 0\n", prefix+"apps/server/lib/lib.go:", used, other)
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatalf("write the profile: %v", err)
		}
		return file
	}
	manifest := filepath.Join(dir, "profiles.json")
	data, err := json.Marshal([]imported{
		{Package: "apps/web/e2e", Name: "basket.spec.ts", Profile: profile("basket", 1, 0), Passed: true, Millis: 900},
		{Package: "apps/web/e2e", Name: "inbox.spec.ts", Profile: profile("inbox", 0, 1), Passed: true},
		{Package: "apps/web/e2e", Name: "lost.spec.ts", Profile: filepath.Join(dir, "none"), Passed: true},
	})
	if err != nil {
		t.Fatalf("write the profiles: %v", err)
	}
	if err := os.WriteFile(manifest, data, 0o600); err != nil {
		t.Fatalf("write the profiles: %v", err)
	}
	out := filepath.Join(dir, "web.json.gz")
	var stdout bytes.Buffer
	if err := r.do(&stdout, "import", "-root", r.root, "-module", "apps/web", "-serves", "apps/server", "-profiles", manifest, "-out", out); err != nil {
		t.Fatalf("import: %v", err)
	}
	m, problem := readMap(out)
	if m == nil {
		t.Fatalf("the map: %s", problem)
	}
	if m.Module != "apps/web" || m.Commit != firstCommit || len(m.Tests) != 3 || m.Tests[2].Passed || !slices.Contains(m.Funcs, "apps/server/lib/lib.go#Never") {
		t.Errorf("the map = %+v, want three tests of apps/web, the one without a profile as failed, and every function of the program", m)
	}
	if !slices.Equal(m.Packages["apps/web/e2e"].Imports, []string{"apps/server", "apps/server/lib"}) {
		t.Errorf("the tests' package imports %q, want the served program's packages", m.Packages["apps/web/e2e"].Imports)
	}
	if !strings.Contains(stdout.String(), "0 of them executed only sometimes") {
		t.Errorf("printed %q, want the number of functions executed only sometimes", stdout.String())
	}

	// A change to the function one spec's server run executed.
	r.blobs[firstCommit+":apps/server/lib/lib.go"] = lib
	r.write("apps/server/lib/lib.go", strings.Replace(lib, "return 1", "return 4", 1))
	r.changed = "M\x00apps/server/lib/lib.go\x00"
	tests := filepath.Join(dir, "tests.json")
	if err := os.WriteFile(tests, []byte(`{"apps/web/e2e": ["basket.spec.ts", "inbox.spec.ts", "lost.spec.ts", "new.spec.ts"]}`), 0o600); err != nil {
		t.Fatalf("write the tests: %v", err)
	}
	p, _ := r.plan("-module", "apps/web", "-map", out, "-tests", tests)
	if got, want := names(p.Picks), []string{"basket.spec.ts", "lost.spec.ts", "new.spec.ts"}; p.Mode != testimpact.ModePicked || !slices.Equal(got, want) {
		t.Errorf("plan = %s %q, want %q: the spec that executed the function, the one without a profile, and the one the map does not hold", p.Mode, got, want)
	}
	// A new init function in the program reaches every spec: each ran
	// against a process that links it.
	r.write("apps/server/lib/boot.go", "package lib\n\nfunc init() {}\n")
	r.changed, r.untracked = "", "apps/server/lib/boot.go\x00"
	p, _ = r.plan("-module", "apps/web", "-map", out, "-tests", tests)
	if len(p.Picks) != 4 {
		t.Errorf("a new init function in the served program: plan = %s %q, want all four specs", p.Mode, names(p.Picks))
	}
	// A change to the tests' own files, a spec or a file beside it, is not
	// this map's to answer: it holds what the served program executed. The
	// specs that always ride are all it picks.
	if !m.Imported {
		t.Errorf("the map of imported profiles does not say it is one")
	}
	r.changed, r.untracked = "M\x00apps/web/e2e/basket.spec.ts\x00D\x00apps/web/e2e/old.spec.ts\x00", "apps/web/e2e/support/login.ts\x00"
	r.write("apps/web/e2e/basket.spec.ts", "test('basket', () => {})\n")
	r.write("apps/web/e2e/support/login.ts", "export const login = 1\n")
	p, _ = r.plan("-module", "apps/web", "-map", out, "-tests", tests)
	if got, want := names(p.Picks), []string{"lost.spec.ts", "new.spec.ts"}; !slices.Equal(got, want) {
		t.Errorf("a changed spec, a removed one and a new file beside them: plan = %s %q, want %q: the Go side answers for Go changes alone", p.Mode, got, want)
	}
}

// Tests that are no Go tests (testimpact import) are in no Go test file:
// merge is told the tests the tree has, as plan is, and carries those the
// recording did not run again.
func TestMergeCarriesTestsNamedFromOutside(t *testing.T) {
	t.Parallel()
	r, _ := twoTests(t)
	packages := map[string]testimpact.Package{"apps/web/e2e": {Imports: []string{"libs/p"}}, "libs/p": {}}
	before := testimpact.Build(firstCommit, "apps/web", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "apps/web/e2e", Name: "basket.spec.ts", Passed: true}, Funcs: []string{"libs/p/p.go#F"}},
		{Test: testimpact.Test{Package: "apps/web/e2e", Name: "inbox.spec.ts", Passed: true}, Funcs: []string{"libs/p/p.go#G"}},
		{Test: testimpact.Test{Package: "apps/web/e2e", Name: "gone.spec.ts", Passed: true}, Funcs: []string{"libs/p/p.go#G"}},
	}, packages)
	before.Imported = true
	previous := r.writeMap("before", before)
	dir := t.TempDir()
	plan := filepath.Join(dir, "plan.json")
	data, err := json.Marshal(testimpact.Plan{Module: "apps/web", Mode: testimpact.ModePicked, Picks: []testimpact.Pick{{Package: "apps/web/e2e", Name: "basket.spec.ts"}}})
	if err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	if err := os.WriteFile(plan, data, 0o600); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	tests := filepath.Join(dir, "tests.json")
	if err := os.WriteFile(tests, []byte(`{"apps/web/e2e": ["basket.spec.ts", "inbox.spec.ts"]}`), 0o600); err != nil {
		t.Fatalf("write the tests: %v", err)
	}
	shard := r.writeMap("shard", testimpact.Build(secondCommit, "apps/web", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "apps/web/e2e", Name: "basket.spec.ts", Passed: true}, Funcs: []string{"libs/p/p.go#New"}},
	}, packages))
	out := filepath.Join(dir, "map.json.gz")
	if err := r.do(io.Discard, "merge", "-root", r.root, "-previous", previous, "-plan", plan, "-tests", tests, "-out", out, shard); err != nil {
		t.Fatalf("merge: %v", err)
	}
	m, problem := readMap(out)
	if m == nil {
		t.Fatalf("the map: %s", problem)
	}
	if !m.Imported {
		t.Errorf("the map carried from an imported one no longer says it is one")
	}
	var got []string
	for _, test := range m.Tests {
		got = append(got, test.Name)
	}
	slices.Sort(got)
	if want := []string{"basket.spec.ts", "inbox.spec.ts"}; !slices.Equal(got, want) {
		t.Errorf("the map holds %q, want %q: the spec recorded again, the one carried, and not the one the tree no longer has", got, want)
	}
	// A file that cannot be read is an error, not a tree without tests.
	if err := r.do(io.Discard, "merge", "-root", r.root, "-previous", previous, "-plan", plan, "-tests", filepath.Join(dir, "none.json"), "-out", out, shard); !fail.Has(err, codeRead) {
		t.Errorf("merge with a tests file that is not there: %v, want %s", err, codeRead)
	}
}

// The recording of every module: matrix packs the shards of the modules'
// plans into a few jobs and names the modules whose map is published.
func TestMatrixPacksTheShardsOfTheModulesIntoFewJobs(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write := func(slug string, p testimpact.Plan) {
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatalf("write the plan: %v", err)
		}
		if err := os.MkdirAll(filepath.Join(dir, slug), 0o755); err != nil {
			t.Fatalf("make the plan's directory: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, slug, "plan.json"), data, 0o600); err != nil {
			t.Fatalf("write the plan: %v", err)
		}
	}
	// e2e: 600 s in two shards of 300; three small modules of 50, 40 and
	// 30 s; one whose plan picks nothing and one without a test.
	write("e2e", testimpact.Plan{Module: "e2e", Mode: testimpact.ModePicked, Tests: 500, PickedMillis: 600_000, Shards: []int{0, 1}})
	write("libs-a", testimpact.Plan{Module: "libs/a", Mode: testimpact.ModeFull, Tests: 5, Shards: []int{0}})
	write("libs-b", testimpact.Plan{Module: "libs/b", Mode: testimpact.ModeFull, Tests: 4, Shards: []int{0}})
	write("libs-c", testimpact.Plan{Module: "libs/c", Mode: testimpact.ModeFull, Tests: 3, Shards: []int{0}})
	write("libs-host", testimpact.Plan{Module: "libs/host", Mode: testimpact.ModeEmpty, Tests: 280})
	write("libs-none", testimpact.Plan{Module: "libs/none", Mode: testimpact.ModeFull})
	out := filepath.Join(dir, "outputs")
	if err := run(context.Background(), []string{"matrix", "-dir", dir, "-jobs", "3", "-out", out}, os.Getenv, nil, io.Discard, io.Discard); err != nil {
		t.Fatalf("matrix: %v", err)
	}
	// The modules of a job that records several, and one whose shards are
	// in several jobs, are published after the recording; the one with
	// nothing to record is carried at once, without waiting for it.
	const want = `shards=[{"job":0,"items":"e2e:e2e:0:2","slug":""},{"job":1,"items":"e2e:e2e:1:2","slug":""},{"job":2,"items":"libs/a:libs-a:0:1 libs/b:libs-b:0:1 libs/c:libs-c:0:1","slug":""}]
modules=[{"module":"e2e","slug":"e2e"},{"module":"libs/a","slug":"libs-a"},{"module":"libs/b","slug":"libs-b"},{"module":"libs/c","slug":"libs-c"}]
carried=[{"module":"libs/host","slug":"libs-host"}]
jobs=3
`
	if data, err := os.ReadFile(out); err != nil || string(data) != want {
		t.Errorf("the outputs = %q, %v\nwant %q: three jobs for five shards, the small modules together; a module without a test has no map, one whose plan picks nothing has no shard", data, err, want)
	}
	// With a job for each shard, the job that records the whole of a
	// module publishes its map itself, as soon as it is done: libs/a, b
	// and c wait for no other job. e2e, in two jobs, is published after.
	if err := os.Remove(out); err != nil {
		t.Fatalf("remove the outputs: %v", err)
	}
	if err := run(context.Background(), []string{"matrix", "-dir", dir, "-jobs", "12", "-out", out}, os.Getenv, nil, io.Discard, io.Discard); err != nil {
		t.Fatalf("matrix: %v", err)
	}
	const alone = `shards=[{"job":0,"items":"e2e:e2e:0:2","slug":""},{"job":1,"items":"e2e:e2e:1:2","slug":""},{"job":2,"items":"libs/a:libs-a:0:1","slug":"libs-a"},{"job":3,"items":"libs/b:libs-b:0:1","slug":"libs-b"},{"job":4,"items":"libs/c:libs-c:0:1","slug":"libs-c"}]
modules=[{"module":"e2e","slug":"e2e"}]
carried=[{"module":"libs/host","slug":"libs-host"}]
jobs=5
`
	if data, err := os.ReadFile(out); err != nil || string(data) != alone {
		t.Errorf("the outputs with a job for each shard = %q, %v\nwant %q", data, err, alone)
	}
	// Nothing to record: no job, and the modules' maps are still carried.
	for _, slug := range []string{"e2e", "libs-a", "libs-b", "libs-c"} {
		write(slug, testimpact.Plan{Module: strings.Replace(slug, "-", "/", 1), Mode: testimpact.ModeEmpty, Tests: 3})
	}
	if err := os.Remove(out); err != nil {
		t.Fatalf("remove the outputs: %v", err)
	}
	if err := run(context.Background(), []string{"matrix", "-dir", dir, "-out", out}, os.Getenv, nil, io.Discard, io.Discard); err != nil {
		t.Fatalf("matrix: %v", err)
	}
	if data, _ := os.ReadFile(out); !strings.HasPrefix(string(data), "shards=[]\nmodules=[]\ncarried=[{") || !strings.HasSuffix(string(data), "jobs=0\n") {
		t.Errorf("the outputs for nothing to record = %q, want no job and the modules", data)
	}
}

// The modules' recordings of every test do not all fall due at once: each
// module's limit is shortened by a part of the spread that its name fixes.
func TestTheModulesFullRecordingsAreSpread(t *testing.T) {
	t.Parallel()
	seen := map[time.Duration]bool{}
	for _, module := range []string{"e2e", "libs/host", "libs/team", "libs/pkg", "tools", "apps/fleetd"} {
		part := phase(module, 8*time.Hour)
		if part < 0 || part >= 8*time.Hour || part != phase(module, 8*time.Hour) {
			t.Errorf("phase(%s) = %s, want a fixed part of 8h", module, part)
		}
		seen[part] = true
	}
	if len(seen) < 4 {
		t.Errorf("six modules have %d different parts of the spread, want them apart", len(seen))
	}
	if phase("e2e", 59*time.Second) != 0 {
		t.Errorf("a spread under a minute shortens the limit")
	}
	if phase("e2e", 0) != 0 {
		t.Errorf("without a spread the limit is shortened")
	}
	// A recording 20 hours old is due for a module whose part is over four
	// hours of a limit of 24, and not for one whose part is under.
	r, m := twoTests(t)
	old := *m
	old.FullAt = theDay.Add(-20 * time.Hour).Format(time.RFC3339)
	file := r.writeMap("old", &old)
	p, _ := r.plan("-module", "e2e", "-map", file, "-full-after", "24h", "-full-spread", "8h")
	if due := phase("e2e", 8*time.Hour) > 4*time.Hour; (p.Mode == testimpact.ModeFull) != due {
		t.Errorf("a full recording of 20 hours ago, the module's part %s: plan = %s", phase("e2e", 8*time.Hour), p.Mode)
	}
}

func TestModulesPrintsTheModulesOfTheWorkspace(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.work"), []byte("go 1.24\n\nuse (\n\t./libs/host\n\t./e2e\n)\n"), 0o600); err != nil {
		t.Fatalf("write go.work: %v", err)
	}
	var stdout bytes.Buffer
	if err := run(context.Background(), []string{"modules", "-root", dir}, os.Getenv, nil, &stdout, io.Discard); err != nil || stdout.String() != "e2e\nlibs/host\n" {
		t.Errorf("modules printed %q, %v, want e2e and libs/host", stdout.String(), err)
	}
}

// A module's plan leaves out the tests of a module nested in it: they have
// a map of their own.
func TestPlanLeavesOutTheTestsOfANestedModule(t *testing.T) {
	t.Parallel()
	r := newClone(t)
	r.write("libs/pkg/a/a_test.go", "package a\n\nfunc TestA(t *testing.T) {}\n")
	r.write("libs/pkg/k8s/go.mod", "module example.com/repo/libs/pkg/k8s\n")
	r.write("libs/pkg/k8s/b/b_test.go", "package b\n\nfunc TestB(t *testing.T) {}\n")
	p, _ := r.plan("-module", "libs/pkg")
	if p.Tests != 1 {
		t.Errorf("the plan of libs/pkg counts %d tests, want 1: TestB is of the module nested in it", p.Tests)
	}
	if q, _ := r.plan("-module", "libs/pkg/k8s"); q.Tests != 1 {
		t.Errorf("the plan of libs/pkg/k8s counts %d tests, want 1", q.Tests)
	}
}

// A job whose only work is tests and whose plan keeps every test from
// running is left out of the matrix, and said; every other job stays.
func TestPruneLeavesOutOnlyATestsJobWithNothingToRun(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	plan := func(slug string, p testimpact.Plan) {
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatalf("write the plan: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, slug+".plan.json"), data, 0o600); err != nil {
			t.Fatalf("write the plan: %v", err)
		}
	}
	const (
		e2e  = `{"project":"e2e:e2e","dir":"e2e","database":true,"envtest":true,"race":false}`
		lint = `{"project":"e2e","dir":"e2e","database":false,"envtest":false,"race":false}`
		web  = `{"project":"web:e2e","dir":"apps/web","database":true,"envtest":true,"race":false}`
		hold = `{"project":"libs-host","dir":"libs/host","database":true,"envtest":false,"race":false}`
		burn = `{"project":"libs-host:burn","dir":"libs/host","database":true,"envtest":false,"race":true}`
	)
	matrix := filepath.Join(dir, "matrix.json")
	if err := os.WriteFile(matrix, []byte("["+strings.Join([]string{e2e, lint, web, hold, burn}, ",")+"]"), 0o600); err != nil {
		t.Fatalf("write the matrix: %v", err)
	}
	empty := testimpact.Plan{Module: "e2e", Mode: testimpact.ModeEmpty, MapCommit: "c", Tests: 515}
	all := "[" + strings.Join([]string{e2e, lint, web, hold, burn}, ",") + "]"
	without := "[" + strings.Join([]string{lint, web, hold, burn}, ",") + "]"
	cases := []struct {
		name string
		plan *testimpact.Plan
		mode string
		want string
		left string
	}{
		{"the change reaches no end-to-end test", &empty, "on", without, "e2e:e2e: the change reaches none of 515 tests"},
		{"in shadow every test runs", &empty, "shadow", all, ""},
		{"a picked plan", &testimpact.Plan{Module: "e2e", Mode: testimpact.ModePicked, MapCommit: "c", Tests: 515}, "on", all, ""},
		{"a plan of every test", &testimpact.Plan{Module: "e2e", Mode: testimpact.ModeFull, MapCommit: "c", Tests: 515}, "on", all, ""},
		{"no map: the job decides as before", &testimpact.Plan{Module: "e2e", Mode: testimpact.ModeFull, Tests: 515}, "on", all, ""},
		{"a plan of another module", &testimpact.Plan{Module: "libs/host", Mode: testimpact.ModeEmpty, MapCommit: "c"}, "on", all, ""},
		{"no plan: the job decides for itself", nil, "on", all, ""},
		// A plan nothing made from a map, or one that contradicts itself,
		// leaves no job out.
		{"an empty plan without a map's commit", &testimpact.Plan{Module: "e2e", Mode: testimpact.ModeEmpty, Tests: 515}, "on", all, ""},
		{"an empty plan that names picks", &testimpact.Plan{Module: "e2e", Mode: testimpact.ModeEmpty, MapCommit: "c", Tests: 515, Picks: []testimpact.Pick{{Package: "e2e/a", Name: "TestA"}}}, "on", all, ""},
	}
	for _, c := range cases {
		_ = os.Remove(filepath.Join(dir, "e2e.plan.json"))
		if c.plan != nil {
			plan("e2e", *c.plan)
		}
		// Empty plans of the other jobs' modules leave none of them out: a
		// project's own job lints and builds, a burn-in is no selection,
		// and the web app's scenarios are not the plan's tests.
		plan("libs-host", testimpact.Plan{Module: "libs/host", Mode: testimpact.ModeEmpty, MapCommit: "c"})
		plan("apps-web", testimpact.Plan{Module: "apps/web", Mode: testimpact.ModeEmpty, MapCommit: "c"})
		out := filepath.Join(dir, "outputs")
		_ = os.Remove(out)
		var stdout bytes.Buffer
		if err := run(context.Background(), withConfig([]string{"prune", "-matrix", matrix, "-plans", dir, "-mode", c.mode, "-out", out}, exampleConfigFile(t)), os.Getenv, nil, &stdout, io.Discard); err != nil {
			t.Fatalf("%s: prune: %v", c.name, err)
		}
		names := `["e2e:e2e","e2e","web:e2e","libs-host","libs-host:burn"]`
		if c.left != "" {
			names = `["e2e","web:e2e","libs-host","libs-host:burn"]`
		}
		count := "0"
		if c.left != "" {
			count = "1"
		}
		want := "matrix=" + c.want + "\nprojects=" + names + "\nleftcount=" + count + "\nleft=" + c.left + "\n"
		if data, err := os.ReadFile(out); err != nil || string(data) != want {
			t.Errorf("%s: the outputs = %q, %v\nwant %q", c.name, data, err, want)
		}
		if (c.left != "") != strings.Contains(stdout.String(), "left out of the matrix: "+c.left) || (c.left == "" && stdout.Len() != 0) {
			t.Errorf("%s: printed %q, want the job left out said, and nothing else", c.name, stdout.String())
		}
	}
}

// A test file the gate's build leaves out, by a build constraint or by its
// name, declares no test of the tree: no binary holds its tests, so none
// can be recorded, and a name the map can never hold must not be picked for
// that at every plan.
func TestPlanCountsOnlyTheTestsTheBuildHolds(t *testing.T) {
	t.Parallel()
	r := newClone(t)
	r.commits = []string{firstCommit, "trunk"}
	r.ancestors = []string{firstCommit + " trunk"}
	test := func(name string) string { return "package c\n\nfunc " + name + "(t *testing.T) {}\n" }
	r.write("libs/c/kept_test.go", test("TestKept"))
	r.write("libs/c/default_test.go", "//go:build !conformance\n\n"+test("TestWithoutTheTag"))
	r.write("libs/c/linux_test.go", "//go:build "+runtime.GOOS+"\n\n"+test("TestOnThisSystem"))
	r.write("libs/c/cluster_test.go", "//go:build conformance\n\n"+test("TestOnTheCluster"))
	r.write("libs/c/other_test.go", "//go:build plan9 && "+runtime.GOARCH+"\n\n"+test("TestOnAnotherSystem"))
	r.write("libs/c/named_plan9_test.go", test("TestNamedForAnotherSystem"))
	r.write("libs/c/named_wasm_test.go", test("TestNamedForAnotherProcessor"))
	r.write("libs/c/old_test.go", "// +build ignore\n\n"+test("TestOfTheOldSpelling"))
	recorded := func(name string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: "libs/c", Name: name, Passed: true}}
	}
	m := testimpact.Build(firstCommit, "libs/c", nil, []testimpact.Recorded{
		recorded("TestKept"), recorded("TestOnThisSystem"), recorded("TestWithoutTheTag"),
	}, map[string]testimpact.Package{"libs/c": {}})
	p, _ := r.plan("-module", "libs/c", "-map", r.writeMap("map", m))
	if p.Tests != 3 || len(p.Picks) != 0 {
		t.Errorf("the plan counts %d tests and picks %q, want 3 and none: the five the build leaves out are no tests of the tree", p.Tests, names(p.Picks))
	}
}
