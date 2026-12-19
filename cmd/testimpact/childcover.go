// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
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
// process's environment names no GOCOVERDIR, the one the recording gave
// the nearest process above it (its test's, read from /proc), and where
// there is none a directory nothing reads (coverUnclaimedDirName). A
// GOFLAGS with an -overlay of its own keeps it: go takes one -overlay, and
// the recording does not take the caller's away; such children then warn
// as before.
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

// coverDirName is the directory in a lane's scratch directory where the
// coverage counters of a test's processes go.
const coverDirName = "gocoverdir"

// coverUnclaimedDirName is the directory in the recording's scratch
// directory where a process of a test binary writes its counters when it
// finds no test's directory: they are no test's, and nothing reads them.
const coverUnclaimedDirName = "gocoverdir-unclaimed"

// coverInitFile is the test file the recording adds to each package's
// test binary, and coverInitDirName the directory of the recording's
// scratch directory where it and its overlay are written.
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

// coverOverlay writes, into scratch, the test file that tells the
// processes of the test binary of the package in pkgDir, named name, a
// coverage directory (coverInitSource) and go's overlay that adds it to the
// package, and returns the build's flag that names the overlay. It returns
// "" where the package's name is not known: the binary is then built as it
// is.
func coverOverlay(scratch, pkgDir, name string) (string, error) {
	if name == "" {
		return "", nil
	}
	dir := filepath.Join(scratch, coverInitDirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fail.Wrap(err, codeBuild, "make the directory of the coverage directory's test file")
	}
	unclaimed := filepath.Join(scratch, coverUnclaimedDirName)
	if err := os.MkdirAll(unclaimed, 0o700); err != nil {
		return "", fail.Wrap(err, codeBuild, "make the directory of the coverage no test claims")
	}
	source := filepath.Join(dir, "init.go")
	if err := os.WriteFile(source, []byte(coverInitSource(name, scratch+string(filepath.Separator), unclaimed)), 0o600); err != nil {
		return "", fail.Wrap(err, codeBuild, "write the coverage directory's test file")
	}
	overlay, err := json.Marshal(map[string]map[string]string{"Replace": {filepath.Join(pkgDir, coverInitFile): source}})
	if err != nil {
		return "", fail.Wrap(err, codeBuild, "write the overlay of the coverage directory's test file")
	}
	file := filepath.Join(dir, "overlay.json")
	if err := os.WriteFile(file, overlay, 0o600); err != nil {
		return "", fail.Wrap(err, codeBuild, "write the overlay of the coverage directory's test file")
	}
	return "-overlay=" + file, nil
}

// coverInitSource is the test file of the package named name whose init
// gives a process of its test binary whose environment names no GOCOVERDIR
// one: that of the nearest process above it whose environment, as it was
// started, names a directory under ours (one the recording made), and
// unclaimed where none does. A process whose environment is empty, as the
// process that started it asked, is left so. It declares nothing but init,
// and imports under names no package's own code takes; a process of a
// test, whose GOCOVERDIR the recording set, only reads its environment.
func coverInitSource(name, ours, unclaimed string) string {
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
	const ours = %q
	dir := %q
	pid := testimpactos.Getppid()
walk:
	for steps := 0; steps < 64 && pid > 1; steps++ {
		if environ, err := testimpactos.ReadFile("/proc/" + testimpactstrconv.Itoa(pid) + "/environ"); err == nil {
			for _, pair := range testimpactstrings.Split(string(environ), "\x00") {
				if testimpactstrings.HasPrefix(pair, "GOCOVERDIR="+ours) {
					dir = testimpactstrings.TrimPrefix(pair, "GOCOVERDIR=")
					break walk
				}
			}
		}
		stat, err := testimpactos.ReadFile("/proc/" + testimpactstrconv.Itoa(pid) + "/stat")
		if err != nil {
			break
		}
		at := testimpactstrings.LastIndexByte(string(stat), ')')
		if at < 0 {
			break
		}
		fields := testimpactstrings.Fields(string(stat[at+1:]))
		if len(fields) < 2 {
			break
		}
		if pid, err = testimpactstrconv.Atoi(fields[1]); err != nil {
			break
		}
	}
	_ = testimpactos.Setenv("GOCOVERDIR", dir)
}
`, name, ours, unclaimed)
}
