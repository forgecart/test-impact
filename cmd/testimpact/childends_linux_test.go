// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"bytes"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// kin are the children that the tests of kinFiles start, each of which
// executes one function of the package that nothing else does: by the test
// that starts them, the functions the test's record holds, and whether one
// of its children leaves no coverage, by which the record is not whole.
var kin = map[string]struct {
	executed []string
	lost     bool
}{
	// Children that end by themselves once the test they run has: it
	// returns, or fails.
	"TestReturns":        {executed: []string{"Returns"}},
	"TestFails":          {executed: []string{"Fails"}},
	"TestOwnEnvironment": {executed: []string{"OwnEnvironment"}},
	"TestNoEnvironment":  {executed: []string{"NoEnvironment"}},
	"TestOwnDirectory":   {executed: []string{"OwnDirectory"}},
	"TestShell":          {executed: []string{"Shell"}},
	"TestSameArguments":  {executed: []string{"SameArguments"}},
	"TestTwoAtOnce":      {executed: []string{"First", "Second"}},
	"TestOrphan":         {executed: []string{"Orphan"}},
	"TestOwnSession":     {executed: []string{"OwnSession"}},
	// Again is the function of another package that starts the child.
	"TestHelped":     {executed: []string{"Again", "Helped"}},
	"TestGrandchild": {executed: []string{"Child", "Grandchild"}},
	// Children that end before their tests do, or run none.
	"TestExits":               {executed: []string{"Exits"}},
	"TestShellExits":          {executed: []string{"ShellExits"}},
	"TestOwnEnvironmentExits": {executed: []string{"OwnEnvironmentExits"}},
	"TestMainExits":           {executed: []string{"MainExits"}},
	"TestMainRunsNoTest":      {executed: []string{"MainRunsNoTest"}},
	// Children that leave no counters, or none where the recorder finds them.
	"TestKilled":             {lost: true},
	"TestPanics":             {lost: true},
	"TestLeftRunning":        {lost: true},
	"TestReplaced":           {lost: true},
	"TestExitsAtStart":       {lost: true},
	"TestNoEnvironmentExits": {lost: true},
	"TestOwnDirectoryExits":  {lost: true},
	"TestOwnFlag":            {lost: true},
	"TestOwnFlagReadEarly":   {lost: true},
	"TestOneOfTwoIsKilled":   {executed: []string{"First"}, lost: true},
	// The helper itself, which starts none.
	"TestChild": {},
}

// kinFiles returns a workspace whose package libs/kin has the tests of kin.
func kinFiles() map[string]string {
	names := map[string]bool{"Killed": true, "Panics": true, "LeftRunning": true, "Replaced": true, "ExitsAtStart": true, "NoEnvironmentExits": true, "OwnDirectoryExits": true, "OwnFlag": true, "OwnFlagReadEarly": true}
	for _, test := range kin {
		for _, name := range test.executed {
			names[name] = true
		}
	}
	delete(names, "Again")
	source := "package kin\n"
	for _, name := range slices.Sorted(maps.Keys(names)) {
		source += "\nfunc " + name + "() string { return \"" + name + "\" }\n"
	}
	files := reachedModule("")
	maps.Copy(files, map[string]string{
		"libs/kin/kin.go": source,
		"libs/proc/proc.go": `package proc

import (
	"os"
	"os/exec"
)

// Again is this program, to be run again with args.
func Again(args ...string) *exec.Cmd { return exec.Command(os.Args[0], args...) }
`,
		"libs/kin/kin_test.go": `package kin

import (
	"flag"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"` + fixturePrefix + `libs/proc"
)

// role is what a child is to do, its last argument: one without an
// environment is told it too.
func role() string {
	if last := os.Args[len(os.Args)-1]; !strings.HasPrefix(last, "-") {
		return last
	}
	return ""
}

// A child may end before its first init function runs.
var _ = func() bool {
	if role() == "ExitsAtStart" {
		ExitsAtStart()
		os.Exit(0)
	}
	return true
}()

func init() {
	if role() == "OwnFlagReadEarly" {
		testing.Init()
		flag.Parse()
	}
}

func TestMain(m *testing.M) {
	switch role() {
	case "MainExits":
		MainExits()
		os.Exit(0)
	case "MainRunsNoTest":
		MainRunsNoTest()
		return
	}
	os.Exit(m.Run())
}

// TestChild is what the children run.
func TestChild(t *testing.T) {
	switch role() {
	case "Returns":
		Returns()
	case "Fails":
		t.Fatal(Fails())
	case "OwnEnvironment":
		OwnEnvironment()
	case "NoEnvironment":
		NoEnvironment()
	case "OwnDirectory":
		OwnDirectory()
	case "Shell":
		Shell()
	case "Orphan":
		Orphan()
	case "OwnSession":
		OwnSession()
	case "First":
		First()
	case "Second":
		Second()
	case "Helped":
		Helped()
	case "Child":
		Child()
		ends(t, child("Grandchild"), 0)
	case "Grandchild":
		Grandchild()
	case "Exits":
		Exits()
		os.Exit(3)
	case "ShellExits":
		ShellExits()
		os.Exit(3)
	case "OwnEnvironmentExits":
		OwnEnvironmentExits()
		os.Exit(3)
	case "Killed":
		Killed()
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
		select {}
	case "Panics":
		panic(Panics())
	case "LeftRunning":
		LeftRunning()
		_, _ = os.Stdout.WriteString("running\n")
		time.Sleep(time.Hour)
	case "Replaced":
		Replaced()
		t.Fatal(syscall.Exec("/bin/sh", []string{"sh", "-c", "exit 3"}, os.Environ()))
	case "NoEnvironmentExits":
		NoEnvironmentExits()
		os.Exit(3)
	case "OwnDirectoryExits":
		OwnDirectoryExits()
		os.Exit(3)
	case "OwnFlag":
		OwnFlag()
	case "OwnFlagReadEarly":
		OwnFlagReadEarly()
	}
}

func child(role string, flags ...string) *exec.Cmd {
	return exec.Command(os.Args[0], append(append([]string{"-test.run=^TestChild$"}, flags...), role)...)
}

// ends runs a child to its end and holds its exit code.
func ends(t *testing.T, c *exec.Cmd, code int) {
	t.Helper()
	out, err := c.CombinedOutput()
	if got := c.ProcessState.ExitCode(); got != code {
		t.Errorf("the child %q ended with %d (%v), want %d\n%s", c.Args[1:], got, err, code, out)
	}
}

func TestReturns(t *testing.T) { ends(t, child("Returns"), 0) }
func TestFails(t *testing.T)   { ends(t, child("Fails"), 1) }
func TestExits(t *testing.T)   { ends(t, child("Exits"), 3) }

func TestMainExits(t *testing.T)      { ends(t, child("MainExits"), 0) }
func TestMainRunsNoTest(t *testing.T) { ends(t, child("MainRunsNoTest"), 0) }

func shell(role string) *exec.Cmd {
	return exec.Command("sh", "-c", "\"$0\" \"$@\"; exit $?", os.Args[0], "-test.run=^TestChild$", role)
}

func TestShell(t *testing.T)      { ends(t, shell("Shell"), 0) }
func TestShellExits(t *testing.T) { ends(t, shell("ShellExits"), 3) }

func TestHelped(t *testing.T) { ends(t, proc.Again("-test.run=^TestChild$", "Helped"), 0) }

func TestGrandchild(t *testing.T) { ends(t, child("Child"), 0) }

func with(c *exec.Cmd, environ ...string) *exec.Cmd {
	c.Env = append([]string{}, environ...)
	return c
}

func TestOwnEnvironment(t *testing.T)      { ends(t, with(child("OwnEnvironment"), "OWN=1"), 0) }
func TestOwnEnvironmentExits(t *testing.T) { ends(t, with(child("OwnEnvironmentExits"), "OWN=1"), 3) }
func TestNoEnvironment(t *testing.T)       { ends(t, with(child("NoEnvironment")), 0) }
func TestNoEnvironmentExits(t *testing.T)  { ends(t, with(child("NoEnvironmentExits")), 3) }

func TestOwnDirectory(t *testing.T) {
	ends(t, with(child("OwnDirectory"), "GOCOVERDIR="+t.TempDir()), 0)
}

func TestOwnDirectoryExits(t *testing.T) {
	ends(t, with(child("OwnDirectoryExits"), "GOCOVERDIR="+t.TempDir()), 3)
}

// The counters go where the child's own argument says.
func ownFlag(t *testing.T, role string) {
	t.Helper()
	dir := t.TempDir()
	ends(t, child(role, "-test.gocoverdir="+dir), 0)
	if files, err := os.ReadDir(dir); err != nil || len(files) == 0 && testing.CoverMode() != "" {
		t.Errorf("the child left %v in the directory of its own argument (%v), want its counters", files, err)
	}
}

func TestOwnFlag(t *testing.T)          { ownFlag(t, "OwnFlag") }
func TestOwnFlagReadEarly(t *testing.T) { ownFlag(t, "OwnFlagReadEarly") }

func TestOwnSession(t *testing.T) {
	c := with(child("OwnSession"), "OWN=1")
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	ends(t, c, 0)
}

// The child starts once the shell that starts it is gone: nothing of the
// test's is above it. It has ended when its output has.
func TestOrphan(t *testing.T) {
	c := exec.Command("sh", "-c", "(sleep 0.2; exec \"$0\" -test.run='^TestChild$' Orphan) & exit 0", os.Args[0])
	out, err := with(c, "PATH="+os.Getenv("PATH")).StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	if printed, err := io.ReadAll(out); err != nil || !strings.Contains(string(printed), "PASS") {
		t.Errorf("the child printed %q (%v), want that it passed", printed, err)
	}
	if err := c.Wait(); err != nil {
		t.Error(err)
	}
}

// The child runs this test, by the arguments that this process has.
func TestSameArguments(t *testing.T) {
	if os.Getenv("SAME") != "" {
		SameArguments()
		return
	}
	ends(t, with(exec.Command(os.Args[0], os.Args[1:]...), append(os.Environ(), "SAME=1")...), 0)
}

func both(t *testing.T, first, second *exec.Cmd, code int) {
	t.Helper()
	for _, c := range []*exec.Cmd{first, second} {
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = first.Wait(), second.Wait()
	if a, b := first.ProcessState.ExitCode(), second.ProcessState.ExitCode(); a != 0 || b != code {
		t.Errorf("the children ended with %d and %d, want 0 and %d", a, b, code)
	}
}

func TestTwoAtOnce(t *testing.T)        { both(t, child("First"), child("Second"), 0) }
func TestOneOfTwoIsKilled(t *testing.T) { both(t, child("First"), child("Killed"), -1) }

func TestKilled(t *testing.T)       { ends(t, child("Killed"), -1) }
func TestPanics(t *testing.T)       { ends(t, child("Panics"), 2) }
func TestReplaced(t *testing.T)     { ends(t, child("Replaced"), 3) }
func TestExitsAtStart(t *testing.T) { ends(t, child("ExitsAtStart"), 0) }

func TestLeftRunning(t *testing.T) {
	c := child("LeftRunning")
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(out, make([]byte, len("running\n"))); err != nil {
		t.Fatal(err)
	}
}
`,
	})
	return files
}

// A test that starts a process of its own test binary is recorded with what
// that process executed, however it ends: by itself after its tests, passed
// or failed, or by os.Exit; started by the test, a shell, another package or
// another such process; with the test's environment, one of its own or none.
// Where a child leaves no coverage, the record holds what is known, says
// that it is not whole, and the recording says so too. Each test passes, as
// it does under go test: a child ends with the code it would.
func TestAChildIsRecordedWithItsTestHoweverItEnds(t *testing.T) {
	t.Parallel()
	w := newRealWorkspace(t, kinFiles())
	file := filepath.Join(w.dir, "map.json.gz")
	var stdout, stderr bytes.Buffer
	if err := command(t.Context(), []string{"record", "-root", w.root, "-config", filepath.Join(w.root, reachedConfig), "-module", reachedLibs, "-jobs", "2", "-packages", "libs/kin", "-out", file}, w.world, &stdout, &stderr); err != nil {
		// It writes the map where a test failed too.
		t.Errorf("record: %v\n%s\n%s", err, stdout.String(), stderr.String())
	}
	m, problem := readMap(file)
	if m == nil {
		t.Fatalf("the map: %s", problem)
	}
	if len(m.Tests) != len(kin) {
		t.Errorf("the map holds %d tests, want %d", len(m.Tests), len(kin))
	}
	// A map of version 1 may lack what a child executed that returned.
	if m.CoverVersion < 2 {
		t.Errorf("the map is of coverage version %d, want a later one than 1", m.CoverVersion)
	}
	for _, test := range m.Tests {
		want := kin[test.Name]
		var executed []string
		for _, at := range test.Executed {
			_, name, _ := strings.Cut(m.Funcs[at], "#")
			executed = append(executed, name)
		}
		slices.Sort(executed)
		if !slices.Equal(executed, want.executed) || test.ChildLost != want.lost {
			t.Errorf("%s executed %q, a child without coverage: %t; want %q, %t", test.Name, executed, test.ChildLost, want.executed, want.lost)
		}
		// No test opens a file, and what reads the coverage of one opens none
		// while another runs.
		if len(test.Read) > 0 {
			t.Errorf("%s is recorded as one that opened %q", test.Name, test.Read)
		}
		var line string
		for text := range strings.Lines(stdout.String()) {
			if strings.HasPrefix(text, "testimpact: recorded "+test.Package+" "+test.Name+": ") {
				line = text
			}
		}
		if got := strings.Contains(line, ", 1 of the processes of its binary left no coverage: its record is not whole, and it is always selected"); got != want.lost {
			t.Errorf("the recording says of %s %q, want it to say that a child left no coverage: %t", test.Name, line, want.lost)
		}
	}
}

// So is a test whose binary starts itself again outside its tests: a TestMain
// that has the tests run by a process of its own, with the test's own
// arguments, is recorded with what both executed, and so is a child that
// TestMain starts once the tests have ended. One that puts the binary in its
// own place loses what it executed before: its record is not whole, and
// neither is that of a test whose child ends as the package's own code
// starts. A package of external test files alone is no other than any.
func TestABinaryThatStartsItselfIsRecordedWithAllItsProcesses(t *testing.T) {
	t.Parallel()
	files := reachedModule("")
	maps.Copy(files, map[string]string{
		"libs/within/within.go": "package within\n\nfunc Outer() {}\n\nfunc Inner() {}\n",
		"libs/within/within_test.go": `package within

import (
	"os"
	"os/exec"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv("AGAIN") != "" {
		os.Exit(m.Run())
	}
	Outer()
	c := exec.Command(os.Args[0], os.Args[1:]...)
	c.Env = append(os.Environ(), "AGAIN=1")
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func TestWithin(t *testing.T) { Inner() }
`,
		"libs/inplace/inplace.go": "package inplace\n\nfunc Before() {}\n\nfunc After() {}\n",
		"libs/inplace/inplace_test.go": `package inplace

import (
	"os"
	"syscall"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv("AGAIN") != "" {
		os.Exit(m.Run())
	}
	Before()
	panic(syscall.Exec(os.Args[0], os.Args, append(os.Environ(), "AGAIN=1")))
}

func TestInPlace(t *testing.T) { After() }
`,
		"libs/late/late.go": "package late\n\nfunc Test() {}\n\nfunc Late() {}\n",
		"libs/late/late_test.go": `package late

import (
	"os"
	"os/exec"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv("AGAIN") != "" {
		Late()
		os.Exit(0)
	}
	code := m.Run()
	c := exec.Command(os.Args[0])
	c.Env = append(os.Environ(), "AGAIN=1")
	if err := c.Run(); err != nil {
		panic(err)
	}
	os.Exit(code)
}

func TestLate(t *testing.T) { Test() }
`,
		"libs/start/start.go": `package start

import "os"

func init() {
	if os.Getenv("AGAIN") != "" {
		os.Exit(0)
	}
}
`,
		"libs/start/start_test.go": `package start

import (
	"os"
	"os/exec"
	"testing"
)

func TestStart(t *testing.T) {
	c := exec.Command(os.Args[0])
	c.Env = append(os.Environ(), "AGAIN=1")
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
}
`,
		"libs/outside/outside_test.go": `package outside_test

import (
	"os"
	"os/exec"
	"testing"

	"` + fixturePrefix + `libs/within"
)

func TestOutside(t *testing.T) {
	if os.Getenv("AGAIN") != "" {
		within.Inner()
		return
	}
	c := exec.Command(os.Args[0], "-test.run=^TestOutside$")
	c.Env = append(os.Environ(), "AGAIN=1")
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
`,
	})
	w := newRealWorkspace(t, files)
	m, problem := readMap(w.record())
	if m == nil {
		t.Fatalf("the map: %s", problem)
	}
	type record struct {
		executed string
		lost     bool
	}
	got := map[string]record{}
	for _, test := range m.Tests {
		var executed []string
		for _, at := range test.Executed {
			executed = append(executed, m.Funcs[at])
		}
		got[test.Name] = record{strings.Join(executed, " "), test.ChildLost}
	}
	for name, want := range map[string]record{
		"TestWithin":  {"libs/within/within.go#Inner libs/within/within.go#Outer", false},
		"TestInPlace": {"libs/inplace/inplace.go#After", true},
		"TestLate":    {"libs/late/late.go#Late libs/late/late.go#Test", false},
		"TestStart":   {"libs/start/start.go#init", true},
		"TestOutside": {"libs/within/within.go#Inner", false},
	} {
		if got[name] != want {
			t.Errorf("%s: %+v, want %+v", name, got[name], want)
		}
	}
}

// A change that breaks code which only a child executes picks the test that
// starts it, and a test whose child left no coverage is picked whatever
// changed.
func TestAChangeToWhatOnlyAChildExecutesPicksItsTest(t *testing.T) {
	t.Parallel()
	const kids = "package kids\n\nfunc Returned() string { return \"well\" }\n\nfunc Killed() string { return \"well\" }\n\nfunc Own() string { return \"well\" }\n"
	files := reachedModule("")
	maps.Copy(files, map[string]string{
		"libs/kids/kids.go": kids,
		"libs/kids/kids_test.go": `package kids

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

func TestChild(t *testing.T) {
	switch os.Getenv("CHILD") {
	case "returns":
		if got := Returned(); got != "well" {
			t.Fatal(got)
		}
	case "killed":
		_, _ = os.Stdout.WriteString(Killed())
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
		select {}
	}
}

func child(role string) (string, error) {
	c := exec.Command(os.Args[0], "-test.run=^TestChild$")
	c.Env = append(os.Environ(), "CHILD="+role)
	out, err := c.CombinedOutput()
	return string(out), err
}

func TestOfOneThatReturns(t *testing.T) {
	if out, err := child("returns"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestOfOneThatIsKilled(t *testing.T) {
	if out, err := child("killed"); err == nil || !strings.HasPrefix(out, "well") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestOfNone(t *testing.T) {
	if got := Own(); got != "well" {
		t.Fatal(got)
	}
}
`,
	})
	w := newRealWorkspace(t, files)
	base := w.git("rev-parse", "HEAD")
	recorded, before := w.record(), w.results()
	const killed, returns, none = "libs/kids TestOfOneThatIsKilled", "libs/kids TestOfOneThatReturns", "libs/kids TestOfNone"
	for name, c := range map[string]struct {
		function      string
		breaks, picks []string
	}{
		"what a child executed that returned":   {"Returned", []string{returns}, []string{killed, returns}},
		"what a child executed that was killed": {"Killed", []string{killed}, []string{killed}},
		"what no child executed":                {"Own", []string{none}, []string{none, killed}},
	} {
		change := strings.Replace(kids, c.function+"() string { return \"well\" }", c.function+"() string { return \"ill\" }", 1)
		w.holds(name, map[string]string{"libs/kids/kids.go": change}, before, recorded, base, c.breaks, c.picks)
	}
}

// heldFiles are the files of a package whose holder starts a process of its
// binary for each of children, by how it ends: "returns" from its tests,
// "exits" or is "killed".
func heldFiles(name string, children ...string) map[string]string {
	return map[string]string{
		"libs/" + name + "/" + name + ".go": "package " + name + "\n\nfunc Make() {}\n\nfunc Returned() {}\n\nfunc Other() {}\n\nfunc Remove() {}\n",
		"libs/" + name + "/" + name + "_test.go": "package " + name + `

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime/coverage"
	"strings"
	"syscall"
	"testing"
)

func TestMain(m *testing.M) {
	switch os.Getenv("CHILD") {
	case "exits":
		Other()
		os.Exit(0)
	case "killed":
		Other()
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
		select {}
	}
	code := m.Run()
	if os.Getenv("HELD") == "hold" && os.Getenv("CHILD") == "" {
		hold()
	}
	os.Exit(code)
}

// The coverage runtime writes a holder's counters once its tests have run.
func hold() {
	Make()
	for _, child := range strings.Fields("` + strings.Join(children, " ") + `") {
		c := exec.Command(os.Args[0], "-test.run=^TestHeld$")
		c.Env = append(os.Environ(), "CHILD="+child)
		if err := c.Run(); (err == nil) != (child != "killed") {
			panic(err)
		}
	}
	fmt.Println("held fixture")
	_, _ = io.Copy(io.Discard, os.Stdin)
	Remove()
	dir := os.Getenv("HELD_COVERAGE")
	if err := coverage.WriteMetaDir(dir); err != nil {
		panic(err)
	}
	if err := coverage.WriteCountersDir(dir); err != nil {
		panic(err)
	}
}

func TestHeld(t *testing.T) {
	if os.Getenv("CHILD") != "" {
		Returned()
	}
}
`,
	}
}

// What the holder of a package's fixture executed holds what the processes of
// its binary that it started did, however they ended. Where one left no
// coverage, the map keeps nothing of the holder, and the recording says why.
// A holder that starts none is recorded as ever.
func TestAHoldersChildrenAreRecordedWithIt(t *testing.T) {
	t.Parallel()
	files := reachedModule("kit:\n  protocol: use-v1\n  hold: {var: HELD, value: hold, linePrefix: \"held \", coverVar: HELD_COVERAGE}\n")
	maps.Copy(files, heldFiles("alone"))
	maps.Copy(files, heldFiles("whole", "returns", "exits"))
	maps.Copy(files, heldFiles("lacking", "returns", "killed"))
	w := newRealWorkspace(t, files)
	file := filepath.Join(w.dir, "map.json.gz")
	var stdout, stderr bytes.Buffer
	if err := command(t.Context(), []string{"record", "-root", w.root, "-config", filepath.Join(w.root, reachedConfig), "-module", reachedLibs, "-out", file}, w.world, &stdout, &stderr); err != nil {
		t.Fatalf("record: %v\n%s\n%s", err, stdout.String(), stderr.String())
	}
	got := map[string]string{}
	for pkg, executed := range heldBy(t, file) {
		slices.Sort(executed)
		got[pkg] = strings.Join(executed, " ")
	}
	if want := map[string]string{
		"libs/alone": "libs/alone/alone.go#Make libs/alone/alone.go#Remove",
		"libs/whole": "libs/whole/whole.go#Make libs/whole/whole.go#Other libs/whole/whole.go#Remove libs/whole/whole.go#Returned",
	}; !maps.Equal(got, want) {
		t.Errorf("the map's holders = %q, want %q", got, want)
	}
	if line := "testimpact: libs/lacking: 1 of the processes of its holder's binary left no coverage; the map keeps nothing of what its holder executed\n"; !strings.Contains(stdout.String(), line) {
		t.Errorf("printed %q, want %q in it", stdout.String(), line)
	}
}

// A child finds its arguments, its flags and its environment as it does
// under go test, and prints what it prints without the recording: the
// percentage of what it executed itself, whatever other children executed.
// That holds too where a test file puts another set of flags in the place of
// flag.CommandLine as the binary starts. The test's own process is left as it
// was.
func TestAChildFindsAndPrintsNothingOfTheRecording(t *testing.T) {
	t.Parallel()
	files := reachedModule("")
	maps.Copy(files, map[string]string{
		"libs/seen/seen.go": "package seen\n\nfunc Little() int { return 1 }\n\nfunc Much() int {\n\tn := 1\n\tn++\n\tn++\n\tn++\n\tn++\n\tn++\n\treturn n\n}\n",
		"libs/seen/seen_test.go": `package seen_test

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"` + fixturePrefix + `libs/seen"
)

func init() { flag.CommandLine = flag.NewFlagSet(os.Args[0], flag.ExitOnError) }

func TestChild(t *testing.T) {
	switch flag.Arg(0) {
	case "says":
		fmt.Println(strings.Join(os.Args[1:], " "))
		fmt.Println(strings.Join(flag.Args(), " "))
		flag.Visit(func(f *flag.Flag) { fmt.Println(f.Name, f.Value) })
		for _, pair := range os.Environ() {
			// The one variable that a child of its own environment is given.
			if !strings.HasPrefix(pair, "GOCOVERDIR=") {
				fmt.Println(pair)
			}
		}
		fmt.Println("said")
	case "little":
		fmt.Println(seen.Little())
	case "much":
		fmt.Println(seen.Much())
	}
}

func child(t *testing.T, environ []string, args ...string) string {
	t.Helper()
	c := exec.Command(os.Args[0], append([]string{"-test.run=^TestChild$"}, args...)...)
	c.Env = environ
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return string(out)
}

func TestWhatAChildFinds(t *testing.T) {
	for _, c := range []struct {
		environ []string
		want    string
	}{
		{[]string{}, ""},
		{[]string{"OWN=1"}, "OWN=1\n"},
	} {
		got, _, _ := strings.Cut(child(t, c.environ, "-test.count=1", "says", "-more"), "said\n")
		if want := "-test.run=^TestChild$ -test.count=1 says -more\nsays -more\ntest.count 1\ntest.run ^TestChild$\n" + c.want; got != want {
			t.Errorf("with %q the child found\n%s\nwant\n%s", c.environ, got, want)
		}
	}
}

// The test's own process has the flag among its arguments: it is told nothing,
// and leaves its name alone.
func TestWhatTheTestLeaves(t *testing.T) {
	dir := flag.Lookup("test.gocoverdir").Value.String()
	if dir == "" || dir != os.Getenv("GOCOVERDIR") {
		return
	}
	left, err := os.ReadDir(dir)
	if err != nil || len(left) != 1 || left[0].Type() != os.ModeSymlink {
		t.Errorf("the test left %v (%v), want one link", left, err)
	}
}

func TestWhatAChildPrints(t *testing.T) {
	first := child(t, nil, "little")
	if much := child(t, nil, "much"); much == first {
		t.Errorf("two children that execute different code print the same:\n%s", much)
	}
	if again := child(t, nil, "little"); again != first {
		t.Errorf("a child printed\n%s\nand the same child after another one\n%s", first, again)
	}
	if testing.CoverMode() != "" && !strings.Contains(first, "coverage: ") {
		t.Errorf("a child of a binary built with coverage printed no percentage:\n%s", first)
	}
}
`,
	})
	w := newRealWorkspace(t, files)
	// The recording fails where a test does.
	m, problem := readMap(w.record())
	if m == nil {
		t.Fatalf("the map: %s", problem)
	}
	for _, test := range m.Tests {
		if test.ChildLost {
			t.Errorf("a child of %s left no coverage", test.Name)
		}
		if test.Name == "TestWhatAChildPrints" && len(test.Executed) != 2 {
			t.Errorf("%s executed %d functions, want those of its children, 2", test.Name, len(test.Executed))
		}
	}
	for test, ended := range w.results() {
		if ended != "pass" {
			t.Errorf("%s ends with %q under go test: it says nothing of the recording", test, ended)
		}
	}
}

// A test binary that holds no code whose coverage go counts writes no
// counters in any of its processes: no child of its tests lacks any.
func TestAChildOfABinaryWithoutCodeToCountLeavesNothingOut(t *testing.T) {
	t.Parallel()
	files := reachedModule("")
	files["libs/bare/bare_test.go"] = `package bare

import (
	"os"
	"os/exec"
	"testing"
)

func TestBare(t *testing.T) {
	if os.Getenv("CHILD") != "" {
		return
	}
	c := exec.Command(os.Args[0], "-test.run=^TestBare$")
	c.Env = append(os.Environ(), "CHILD=1")
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
`
	w := newRealWorkspace(t, files)
	m, problem := readMap(w.record())
	if m == nil {
		t.Fatalf("the map: %s", problem)
	}
	if at := slices.IndexFunc(m.Tests, func(test testimpact.Test) bool { return test.Name == "TestBare" }); at < 0 || m.Tests[at].ChildLost {
		t.Errorf("the map holds %+v, want TestBare, whose child left nothing out", m.Tests)
	}
}
