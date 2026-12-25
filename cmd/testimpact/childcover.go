// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/forgecart/test-impact/internal/fail"
)

// A test that starts a process of its own test binary (a helper process,
// as os/exec's own tests start one) starts a binary built with coverage,
// since the recording builds it so. Such a process that ends before the
// tests' end (os.Exit in TestMain or in a test) writes its coverage
// counters as it ends to the directory GOCOVERDIR names, and without one
// writes "warning: GOCOVERDIR not set, no coverage data emitted" to its
// standard error in their place: a test that holds what its child wrote
// failed when recorded and passed under go test, and a child whose standard
// error was closed died of SIGPIPE in place of ending with its own code.
//
// go test -cover names one directory both as the binary's -test.gocoverdir
// and as its GOCOVERDIR, and so does the recording, one directory for each
// test (coverDirName in the test's lane): the binary folds into its
// profile, beside its own counters, those of every process of the same
// binary that ended before it, and of that binary alone (by the hash of its
// coverage meta-data). What a test's child executed is the test's, and its
// profile says so.
//
// A child the test starts with an environment of its own, without the
// test's GOCOVERDIR, is told the directory by the binary itself: the
// recording builds each test binary with one more test file of its package
// (coverFirstFile, through go's -overlay), which takes, as the package
// starts and where the process's environment names no GOCOVERDIR, the
// directory coverDirVar names in the environment of the nearest process
// above it that has it: the recording sets it beside GOCOVERDIR for each
// test's process and each holder, and for nothing else. A process with none
// above it (the binary's listing of its tests, a process the test left
// behind that outlived it) is told none, and warns as it ends. The test
// files and the overlay are the same in every recording, and are written
// where every recording finds them (coverInitHome): a test binary whose
// package did not change is then one go's build cache holds. A GOFLAGS with
// an -overlay of its own keeps it: go takes one -overlay, and the recording
// does not take the caller's away; such children then warn as before, and
// none of what follows holds for them.
//
// A child that ends by itself once its tests have (it returns from the test
// it was started for, or fails it) writes no counters there: testing writes
// them to the directory -test.gocoverdir names, reads them back for the
// percentage it prints, and leaves nothing for the end of the process. The
// flag is the test's own process's. Without it testing takes a temporary
// directory and removes it, so that what such a child executed was in no
// record. A second test file (coverLastFile) gives the flag a value in a
// child: a directory of the child's own in the test's coverage directory.
// The value alone: the child's arguments, what flag.Args and flag.Visit say
// of them and its environment stay as they were, and so does what it
// prints, for the percentage is of what lies in that directory. Once the
// test has ended, the recorder makes its profile anew from the counters of
// all its processes (pool.foldChildren).
//
// Not every child leaves counters: not one that is killed, panics, calls
// os.Exit in an init function (the coverage runtime starts after those),
// puts another program in its place (syscall.Exec) or still runs when the
// test's process ends; not one that is told another directory, by a
// GOCOVERDIR or a -test.gocoverdir of the test's; and not one that the test
// started with an empty environment and that ends before its tests' end.
// What such a child finds in its environment is the test's to hold, and a
// test that asks for an empty one may hold it to be empty: the coverage
// runtime reads GOCOVERDIR as the process ends (an exit hook, after which no
// code of the package runs), so the directory cannot be given to it and
// taken back from the environment before the test's code reads it. It warns
// on its standard error, and where that was closed the warning still ends it
// by SIGPIPE.
//
// So each child leaves a mark as it starts (coverFirstSource). Where one
// stays without counters, the test's record says that it is not whole
// (Test.ChildLost), and the test is always selected. A child that cannot
// write into the test's coverage directory (it runs in another root
// directory, or as a user without the right to) or that finds none
// (coverSearch), and one that ends before any init function of its package
// runs (a package that this one imports ends it, say), leaves no mark, and
// nothing says so.

// coverDirName starts the name of the directory in a lane's scratch
// directory where the coverage counters of a test's processes go: one of
// its own for each test of the recording (pool.begin), so that what a
// process writes after its test ended reaches no later test.
const coverDirName = "gocoverdir"

// coverDirVar is the variable that names a test's coverage directory to
// the processes of its binary, in their own environment or in that of a
// process above them (coverSearch).
const coverDirVar = "TESTIMPACT_GOCOVERDIR"

// coverFirstFile and coverLastFile are the test files the recording adds to
// each package's test binary, named so that what the one does as the package
// starts comes before what the package's other test files do, and what the
// other does after it; coverInitDirName is the directory where they and
// their overlay are written (coverInitHome).
const (
	coverFirstFile   = "0_testimpact_gocoverdir_test.go"
	coverLastFile    = "zz_testimpact_gocoverdir_test.go"
	coverInitDirName = "gocoverdir-init"
)

// What the processes of a test's binary leave in the test's coverage
// directory beside counters: coverTest is a link whose text is the process
// id of the test's own process; each child leaves a directory whose name
// starts with coverChild, its mark, and one with coverCounters, where testing
// writes its counters. Both go on with its process id: "child.<id>.<any>".
const (
	coverTest     = "test"
	coverChild    = "child"
	coverCounters = "counters"
)

// newCoverDir makes dir an empty directory for the coverage counters of a
// process and of what it starts. Where it cannot be made, a test's binary
// says so when it writes its profile, and fails.
func newCoverDir(dir string) {
	_ = os.RemoveAll(dir)
	_ = os.MkdirAll(dir, 0o700)
}

// goflagNamed reports whether goflags, GOFLAGS as go reads it, holds the
// flag name, as -name or -name=value.
func goflagNamed(goflags, name string) bool {
	for _, field := range strings.Fields(goflags) {
		flag, _, _ := strings.Cut(strings.TrimLeft(field, "-"), "=")
		if strings.HasPrefix(field, "-") && flag == name {
			return true
		}
	}
	return false
}

// coverInitHome returns the directory where the recording writes the test
// files it adds to the binaries and their overlays, the same for every
// recording of the user: testimpact/gocoverdir-init in the user's cache
// directory ($XDG_CACHE_HOME, else $HOME/.cache). go's build cache keys a
// package's compiled test files by their text and its link by them: a file
// written anew in each recording's scratch directory, which named that
// directory, missed the cache for every package in every recording. ""
// where neither variable names an absolute directory.
func coverInitHome(getenv func(string) string) string {
	if dir := getenv("XDG_CACHE_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "testimpact", coverInitDirName)
	}
	if home := getenv("HOME"); filepath.IsAbs(home) {
		return filepath.Join(home, ".cache", "testimpact", coverInitDirName)
	}
	return ""
}

// coverOverlay writes, into dir, the test files the recording adds to the
// test binary of the package in pkgDir, named name (coverFirstSource,
// coverLastSource), and go's overlay that adds them, and returns the
// build's flag that names the overlay. The last one stands in the package's
// external test package where it has one (external): that starts after the
// package it tests, which it imports. It returns "" where the package's
// name is not known: the binary is then built as it is.
func coverOverlay(dir, pkgDir, name string, external bool) (string, error) {
	if name == "" {
		return "", nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fail.Wrap(err, codeBuild, "make the directory of the coverage directory's test files")
	}
	last := name
	if external {
		last += "_test"
	}
	replace := map[string]string{}
	for file, text := range map[string]string{coverFirstFile: coverFirstSource(name), coverLastFile: coverLastSource(last)} {
		source, err := writeStable(dir, ".go", []byte(text))
		if err != nil {
			return "", fail.Wrap(err, codeBuild, "write the coverage directory's test files")
		}
		replace[filepath.Join(pkgDir, file)] = source
	}
	overlay, err := json.Marshal(map[string]map[string]string{"Replace": replace})
	if err != nil {
		return "", fail.Wrap(err, codeBuild, "write the overlay of the coverage directory's test files")
	}
	file, err := writeStable(dir, ".json", overlay)
	if err != nil {
		return "", fail.Wrap(err, codeBuild, "write the overlay of the coverage directory's test files")
	}
	return "-overlay=" + file, nil
}

// writeStable writes data into dir as a file named by its text, ending in
// suffix, and returns the file. A file of that name holds that text: it is
// left as it is, so that recordings side by side never write one file at
// once; one is otherwise written beside it and renamed into place.
func writeStable(dir, suffix string, data []byte) (string, error) {
	sum := sha256.Sum256(data)
	file := filepath.Join(dir, hex.EncodeToString(sum[:8])+suffix)
	if had, err := os.ReadFile(file); err == nil && bytes.Equal(had, data) {
		return file, nil
	}
	temp, err := os.CreateTemp(dir, ".write-*"+suffix)
	if err != nil {
		return "", err
	}
	_, err = temp.Write(data)
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(temp.Name(), file)
	}
	if err != nil {
		_ = os.Remove(temp.Name())
		return "", err
	}
	return file, nil
}

// coverSearch is how both files the recording adds to a test binary begin:
// they look for the test's coverage directory, which coverDirVar names in
// the process's own environment or, nearest first, in that of a process
// above it, as that process was started, and end without one. A process that
// outlived the one that started it has none of the test's above it, but is
// still of the test's session, whose leader is the test's launcher
// (system.runTest); one that left that session too finds none.
const coverSearch = `	dir, pid := testimpactos.Getenv("` + coverDirVar + `"), testimpactstrconv.Itoa(testimpactos.Getpid())
	if dir == "" {
		started := func(pid string) (dir, parent, leader string) {
			environ, _ := testimpactos.ReadFile("/proc/" + pid + "/environ")
			for _, pair := range testimpactstrings.Split(string(environ), "\x00") {
				if named, ok := testimpactstrings.CutPrefix(pair, "` + coverDirVar + `="); ok {
					dir = named
				}
			}
			stat, _ := testimpactos.ReadFile("/proc/" + pid + "/stat")
			after := testimpactstrings.LastIndexByte(string(stat), ')') + 1
			if fields := testimpactstrings.Fields(string(stat[after:])); len(fields) > 3 {
				parent, leader = fields[1], fields[3]
			}
			return dir, parent, leader
		}
		_, parent, leader := started(pid)
		for steps := 0; dir == "" && parent != "" && parent != "1" && steps < 64; steps++ {
			dir, parent, _ = started(parent)
		}
		if dir == "" {
			dir, _, _ = started(leader)
		}
		if dir == "" {
			return
		}
	}
`

// coverFirstSource is the test file of the package named name that gives a
// process of its test binary whose environment names no GOCOVERDIR one, the
// test's coverage directory, and marks in that directory that the process is
// there: the first to come is the test's own, and any after it is a child,
// or the test's own once more, which put the binary in its own place. It
// does so in the initialiser of a variable, which runs before every init
// function of the package: one of them may end the process. An environment
// that is empty, as the process that started this one asked, is left so.
// Like the other file it declares no name, imports under names no package's
// own code takes, and names no path: the text is the same in every
// recording. A process of a test, whose environment the recording set, reads
// it and leaves one link.
func coverFirstSource(name string) string {
	return fmt.Sprintf(`// Code generated by testimpact record for its own build; DO NOT EDIT.

package %s

import (
	testimpactos "os"
	testimpactstrconv "strconv"
	testimpactstrings "strings"
)

var _ = func() (_ struct{}) {
%s	if testimpactos.Getenv("GOCOVERDIR") == "" && len(testimpactos.Environ()) > 0 {
		_ = testimpactos.Setenv("GOCOVERDIR", dir)
	}
	if testimpactos.Symlink(pid, dir+"/%s") != nil {
		_, _ = testimpactos.MkdirTemp(dir, "%s."+pid+".")
	}
	return
}()
`, name, coverSearch, coverTest, coverChild)
}

// coverLastSource is the test file of the package named name whose init
// tells testing where a child writes its counters if it ends by itself after
// its tests: a directory of its own, as the value of the flag
// -test.gocoverdir, which an argument of the child's still overrides. The
// flags are registered for it a moment before the binary's main would
// (testing.Init), so no init function may run after this one: it might put
// another set in the place of flag.CommandLine, which main would then leave
// without them.
func coverLastSource(name string) string {
	return fmt.Sprintf(`// Code generated by testimpact record for its own build; DO NOT EDIT.

package %s

import (
	testimpactflag "flag"
	testimpactos "os"
	testimpactstrconv "strconv"
	testimpactstrings "strings"
	testimpacttesting "testing"
)

func init() {
%s	if test, err := testimpactos.Readlink(dir + "/%s"); err != nil || test == pid {
		return
	}
	counters, err := testimpactos.MkdirTemp(dir, "%s."+pid+".")
	if err != nil {
		return
	}
	testimpacttesting.Init()
	if flag := testimpactflag.Lookup("test.gocoverdir"); flag != nil && flag.Value.String() == "" {
		_ = flag.Value.Set(counters)
	}
}
`, name, coverSearch, coverTest, coverCounters)
}

// coverageFile reads the name of a file that the coverage runtime wrote:
// "covmeta.<binary>", the names and places of a binary's code, or
// "covcounters.<binary>.<process id>.<time>", what a process of it executed.
// binary is the hash of the former's text, and pid "" for it.
func coverageFile(file string) (binary, pid string, ok bool) {
	fields := strings.Split(filepath.Base(file), ".")
	switch {
	case len(fields) == 2 && fields[0] == "covmeta":
		return fields[1], "", true
	case len(fields) == 4 && fields[0] == "covcounters":
		return fields[1], fields[2], true
	}
	return "", "", false
}

// processes is what the processes of a test's binary left of their coverage
// (processesIn).
type processes struct {
	// started counts those that the test started, and lost those of all, the
	// test's own among them, that left no counters.
	started, lost int
	// files are the binary's files of the coverage runtime.
	files []string
}

// processesIn reads what the processes of a test's binary, the test's own
// and those it started, left in the test's coverage directory and in others
// it wrote to, once each has ended. Any program built with coverage that the
// test starts writes its files there too: they are none of the binary's, by
// the hash in their names, as testing takes them for none.
func processesIn(cover string, others ...string) processes {
	var files []string
	// missing is how many of the processes of an id left no counters: an id
	// is that of more than one process, one after another, and of one that
	// puts the binary in its own place (syscall.Exec).
	missing := map[string]int{}
	left := processes{}
	if test, err := os.Readlink(filepath.Join(cover, coverTest)); err == nil {
		missing[test]++
	}
	for _, dir := range append([]string{cover}, others...) {
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			path := filepath.Join(dir, entry.Name())
			kind, rest, _ := strings.Cut(entry.Name(), ".")
			switch kind {
			case coverChild:
				pid, _, _ := strings.Cut(rest, ".")
				missing[pid]++
				left.started++
			case coverCounters:
				own, _ := os.ReadDir(path)
				for _, file := range own {
					files = append(files, filepath.Join(path, file.Name()))
				}
			default:
				files = append(files, path)
			}
		}
	}
	binaries := map[string]bool{}
	for _, file := range files {
		if binary, pid, ok := coverageFile(file); ok && missing[pid] > 0 {
			binaries[binary] = true
		}
	}
	for _, file := range files {
		// Of two binaries none is known to be the test's.
		if binary, pid, ok := coverageFile(file); ok && binaries[binary] && len(binaries) == 1 {
			left.files = append(left.files, file)
			missing[pid]--
		}
	}
	for _, n := range missing {
		left.lost += max(n, 0)
	}
	return left
}

// gather moves files into the directory into, which it makes: go tool
// covdata then reads one directory, however many processes there were, and
// nothing but these files.
func gather(files []string, into string) error {
	if err := os.MkdirAll(into, 0o700); err != nil {
		return err
	}
	for _, file := range files {
		if err := os.Rename(file, filepath.Join(into, filepath.Base(file))); err != nil {
			return err
		}
	}
	return nil
}

// gatheredName is the directory, in a test's coverage directory, where the
// files of its binary's processes are gathered, and gatheredProfileName the
// text profile that go tool covdata makes of them there.
const (
	gatheredName        = "gathered"
	gatheredProfileName = "gathered.out"
)

// foldChildren makes the coverage profile of a test that started processes
// of its binary anew, in the file profile, from the counters of all of them
// and of its own (processesIn), by go tool covdata, as a holder's is made.
// The one that the test's process wrote lacks those of the children that
// ended by themselves and of any that ended after it; and a child that the
// test started with its own arguments wrote one too, in the same file. A test
// that started none keeps what its process wrote.
//
// It is called once every process of the test has ended, and returns how many
// left no counters, or none that could be read. Other tests may still run:
// the go command is started in the test's scratch directory, where it finds
// no file of the repository to open, for what the recorder opens there would
// count as theirs (pool).
func (p *pool) foldChildren(test, cover, profile string) (lost int) {
	left := processesIn(cover)
	switch {
	case left.started == 0:
		return 0
	case len(left.files) == 0:
		return left.lost
	}
	var printed []byte
	err := gather(left.files, filepath.Join(cover, gatheredName))
	if err == nil {
		printed, err = p.r.programs.output(p.ctx, cover, true, "go", "tool", "covdata", "textfmt", "-i="+gatheredName, "-o="+gatheredProfileName)
	}
	if err == nil {
		err = os.Rename(filepath.Join(cover, gatheredProfileName), profile)
	}
	if err != nil {
		_, _ = fmt.Fprintf(p.r.stderr, "testimpact: %s %s: the coverage of %d processes of its binary that it started could not be read: %v\n%s\n", p.dir, test, left.started, err, tail(string(printed), 5))
		return max(left.started, left.lost)
	}
	return left.lost
}
