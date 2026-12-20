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
// (coverInitFile, through go's -overlay), whose init takes, where the
// process's environment names no GOCOVERDIR, the directory coverDirVar
// names in the environment of the nearest process above it that has it:
// the recording sets it beside GOCOVERDIR for each test's process and each
// holder, and for nothing else. A process with none above it (the binary's
// listing of its tests, a process the test left behind that outlived it) is
// told none, and warns as it ends. The test file and the overlay are the
// same in every recording, and are written where every recording finds
// them (coverInitHome): a test binary whose package did not change is then
// one go's build cache holds. A GOFLAGS with an -overlay of its own keeps
// it: go takes one -overlay, and the recording does not take the caller's
// away; such children then warn as before.
//
// A child the test started with an empty environment is told none: what it
// finds in its environment is the test's to hold, and a test that asks for
// an empty one may hold it to be empty. The coverage runtime of a test
// binary reads GOCOVERDIR as the process ends (an exit hook, after which no
// code of the package runs), so the directory cannot be given to it and
// taken back from the environment before the test's code reads it. Such a
// child writes no counters and warns on its standard error as it ends, as
// before the init: its coverage is not its test's, and where its standard
// error was closed the warning still ends it by SIGPIPE.

// coverDirName starts the name of the directory in a lane's scratch
// directory where the coverage counters of a test's processes go: one of
// its own for each test of the recording (pool.begin), so that what a
// process writes after its test ended reaches no later test.
const coverDirName = "gocoverdir"

// coverDirVar is the variable that names a test's coverage directory to
// the processes of its binary started with an environment of their own,
// through the environment of a process above them (coverInitSource).
const coverDirVar = "TESTIMPACT_GOCOVERDIR"

// coverInitFile is the test file the recording adds to each package's
// test binary, and coverInitDirName the directory where it and its overlay
// are written (coverInitHome).
const (
	coverInitFile    = "zz_testimpact_gocoverdir_test.go"
	coverInitDirName = "gocoverdir-init"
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
// file of coverInitSource and its overlays, the same for every recording
// of the user: testimpact/gocoverdir-init in the user's cache directory
// ($XDG_CACHE_HOME, else $HOME/.cache). go's build cache keys a package's
// compiled test files by their text and its link by them: a file written
// anew in each recording's scratch directory, which named that directory,
// missed the cache for every package in every recording. "" where neither
// variable names an absolute directory.
func coverInitHome(getenv func(string) string) string {
	if dir := getenv("XDG_CACHE_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "testimpact", coverInitDirName)
	}
	if home := getenv("HOME"); filepath.IsAbs(home) {
		return filepath.Join(home, ".cache", "testimpact", coverInitDirName)
	}
	return ""
}

// coverOverlay writes, into dir, the test file that tells the processes of
// the test binary of the package in pkgDir, named name, a coverage
// directory (coverInitSource) and go's overlay that adds it to the
// package, and returns the build's flag that names the overlay. It returns
// "" where the package's name is not known: the binary is then built as it
// is.
func coverOverlay(dir, pkgDir, name string) (string, error) {
	if name == "" {
		return "", nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fail.Wrap(err, codeBuild, "make the directory of the coverage directory's test file")
	}
	source, err := writeStable(dir, ".go", []byte(coverInitSource(name)))
	if err != nil {
		return "", fail.Wrap(err, codeBuild, "write the coverage directory's test file")
	}
	overlay, err := json.Marshal(map[string]map[string]string{"Replace": {filepath.Join(pkgDir, coverInitFile): source}})
	if err != nil {
		return "", fail.Wrap(err, codeBuild, "write the overlay of the coverage directory's test file")
	}
	file, err := writeStable(dir, ".json", overlay)
	if err != nil {
		return "", fail.Wrap(err, codeBuild, "write the overlay of the coverage directory's test file")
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

// coverInitSource is the test file of the package named name whose init
// gives a process of its test binary whose environment names no GOCOVERDIR
// one: the directory coverDirVar names in its own environment or, nearest
// first, in that of a process above it, as that process was started. A
// process whose environment is empty, as the process that started it
// asked, is left so, and so is one with no such process above it. It
// declares nothing but init, imports under names no package's own code
// takes, and names no path: the text is the same in every recording. A
// process of a test, whose GOCOVERDIR the recording set, only reads its
// environment.
func coverInitSource(name string) string {
	return fmt.Sprintf(`// Code generated by testimpact record for its own build; DO NOT EDIT.

package %s

import (
	testimpactos "os"
	testimpactstrconv "strconv"
	testimpactstrings "strings"
)

func init() {
	if testimpactos.Getenv("GOCOVERDIR") != "" || len(testimpactos.Environ()) == 0 {
		return
	}
	const named = %q
	if dir := testimpactos.Getenv(named); dir != "" {
		_ = testimpactos.Setenv("GOCOVERDIR", dir)
		return
	}
	pid := testimpactos.Getppid()
	for steps := 0; steps < 64 && pid > 1; steps++ {
		if environ, err := testimpactos.ReadFile("/proc/" + testimpactstrconv.Itoa(pid) + "/environ"); err == nil {
			for _, pair := range testimpactstrings.Split(string(environ), "\x00") {
				if dir, ok := testimpactstrings.CutPrefix(pair, named+"="); ok && dir != "" {
					_ = testimpactos.Setenv("GOCOVERDIR", dir)
					return
				}
			}
		}
		stat, err := testimpactos.ReadFile("/proc/" + testimpactstrconv.Itoa(pid) + "/stat")
		if err != nil {
			return
		}
		at := testimpactstrings.LastIndexByte(string(stat), ')')
		if at < 0 {
			return
		}
		fields := testimpactstrings.Fields(string(stat[at+1:]))
		if len(fields) < 2 {
			return
		}
		if pid, err = testimpactstrconv.Atoi(fields[1]); err != nil {
			return
		}
	}
}
`, name, coverDirVar)
}
