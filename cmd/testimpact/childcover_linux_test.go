// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact/internal/clock"
)

// The workspace the test records: one module, libs/m, whose package relay
// has tests that start a process of their own binary (the helper process
// of os/exec's own tests, a common way to test a command), as a recording
// builds it: with coverage. The child speaks reads its role in TestMain,
// writes what Heard returns to its standard error and ends; the child
// fails ends with 1 and writes nothing. One test hands its child its own
// environment, the others an environment of their own, which holds the
// role alone. Heard is called by the child alone, Role by the tests
// themselves. The child lists, named by its argument, is started with an
// empty environment and writes the names of its environment's variables to
// its standard output (Names), which its test holds to be none.
var childCoverFiles = map[string]string{
	"go.work":       "go 1.27\n\nuse ./libs/m\n",
	"libs/m/go.mod": "module " + fixturePrefix + "libs/m\n\ngo 1.27\n",
	"libs/m/relay/relay.go": `package relay

import "strings"

// Heard is what the child speaks writes to its standard error.
func Heard() string {
	return "heard\n"
}

// Role is the role of a child, as its environment says it.
func Role(name string) string {
	return "RELAY_ROLE=" + name
}

// Names is what the child lists writes to its standard output: the name
// of each variable of environ, one to a line.
func Names(environ []string) string {
	var names strings.Builder
	for _, pair := range environ {
		name, _, _ := strings.Cut(pair, "=")
		names.WriteString(name + "\n")
	}
	return names.String()
}
`,
	"libs/m/relay/relay_test.go": `package relay

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"testing"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "lists" {
		_, _ = os.Stdout.WriteString(Names(os.Environ()))
		os.Exit(0)
	}
	switch os.Getenv("RELAY_ROLE") {
	case "speaks":
		_, _ = os.Stderr.WriteString(Heard())
		os.Exit(0)
	case "fails":
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func child(t *testing.T, role string, env []string) *exec.Cmd {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := exec.Command(self)
	c.Env = append(env, Role(role))
	return c
}

func speaks(t *testing.T, env []string) {
	var stderr bytes.Buffer
	c := child(t, "speaks", env)
	c.Stderr = &stderr
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	if got, want := stderr.String(), "heard\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTheChildsStandardErrorIsWhatItWrote(t *testing.T) {
	speaks(t, os.Environ())
}

func TestTheStandardErrorOfAChildOfItsOwnEnvironmentIsWhatItWrote(t *testing.T) {
	speaks(t, nil)
}

func TestAChildWhoseStandardErrorIsGoneEndsWithItsOwnCode(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	c := child(t, "fails", nil)
	c.Stderr = w
	err = c.Run()
	_ = w.Close()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Errorf("the child ended with %v, want exit status 1", err)
	}
}

func TestAChildGivenAnEmptyEnvironmentFindsItEmpty(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := exec.Command(self, "lists")
	c.Env = []string{}
	out, err := c.Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := string(out); got != "" {
		t.Errorf("the names of the child's variables: got %q, want none", got)
	}
}
`,
	"cover.testimpact.yaml": "version: 1\nmodule:\n  prefix: " + fixturePrefix + "\n",
}

// A recording builds each test binary with coverage, and a test that
// starts a process of that binary starts one built with coverage too. Such
// a process that ends without the tests' end (os.Exit in TestMain) writes
// its coverage counters to the directory GOCOVERDIR names, and without one
// warns of it on its standard error as it ends: a test that holds the
// child's standard error to what the child wrote failed when recorded and
// passed under go test, and a child whose standard error was gone was
// killed by SIGPIPE for that warning in place of ending with its own code.
// The same of a child the test started with an environment of its own,
// which holds no GOCOVERDIR whatever the test's holds. Recorded, the tests
// pass as they do under go test; and what the child executed is its
// test's (Heard), beside what the test executed in its own process (Role).
// A child started with an empty environment finds it empty, as under go
// test, and what it executed (Names) is no test's.
func TestATestsChildOfItsOwnBinaryWritesNothingToItsStandardErrorAndItsCoverageToTheTest(t *testing.T) {
	t.Setenv("GOCOVERDIR", "")
	recordChildCover(t)
}

// A GOCOVERDIR of the recorder's own environment is no test's: each test's
// process is told one of its own, and the counters of a test's child reach
// that test, not that directory, where nothing would read them.
func TestAGOCOVERDIROfTheRecordersEnvironmentIsNoTests(t *testing.T) {
	t.Setenv("GOCOVERDIR", t.TempDir())
	recordChildCover(t)
}

// recordChildCover records the workspace of childCoverFiles and checks
// that its tests passed, each with what it executed. The go command
// runs as in TestAChangeOutsideTheModuleFailsItsPickedTest (cache_test.go);
// the tests' binary runs through this test binary as its launcher
// (TestMain).
func recordChildCover(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	ws := filepath.Join(dir, "ws")
	for name, text := range childCoverFiles {
		file := filepath.Join(ws, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatalf("write the module: %v", err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatalf("write the module: %v", err)
		}
	}
	started := &system{clock: clock.System()}
	defer started.close()
	out, err := started.output(t.Context(), dir, false, "go", "env", "GOCACHE")
	if err != nil {
		t.Fatalf("ask the go command for its build cache: %v", err)
	}
	cache := strings.TrimSpace(string(out))
	if cache == "" || cache == "off" {
		cache = filepath.Join(dir, "gocache")
	}
	programs := cacheHolePrograms{system: started, env: []string{
		"GOENV=off", "GOPROXY=off", "GOFLAGS=", "GOTOOLCHAIN=local", "CGO_ENABLED=0",
		"GOWORK=" + filepath.Join(ws, "go.work"),
		"GOCACHE=" + cache,
		"GOMODCACHE=" + filepath.Join(dir, "gomodcache"),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
	}}
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-q", "-m", "relay"}} {
		if out, err := programs.output(t.Context(), ws, true, "git", args...); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	shard := filepath.Join(dir, "map.json.gz")
	var stdout, stderr bytes.Buffer
	err = command(t.Context(), []string{
		"record", "-root", ws, "-config", filepath.Join(ws, "cover.testimpact.yaml"), "-module", "libs/m", "-jobs", "1", "-out", shard,
	}, world{
		// The coverage test file goes to a cache directory of the test's
		// own (coverInitHome), not the user's.
		getenv: func(name string) string {
			if name == "XDG_CACHE_HOME" {
				return filepath.Join(dir, "cache")
			}
			return os.Getenv(name)
		},
		programs: programs, clock: started.clock, tests: started,
		budget: func() budget { return newCgroupBudget(os.DirFS("/"), runtime.NumCPU()) },
	}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("record: %v\n%s\n%s", err, stdout.String(), stderr.String())
	}
	m, problem := readMap(shard)
	if m == nil {
		t.Fatalf("the map: %s", problem)
	}
	executed := map[string][]string{}
	for _, test := range m.Tests {
		executed[test.Name] = []string{}
		for _, at := range test.Executed {
			executed[test.Name] = append(executed[test.Name], m.Funcs[at])
		}
	}
	const heard, role = "libs/m/relay/relay.go#Heard", "libs/m/relay/relay.go#Role"
	for name, want := range map[string][]string{
		"TestTheChildsStandardErrorIsWhatItWrote":                      {heard, role},
		"TestTheStandardErrorOfAChildOfItsOwnEnvironmentIsWhatItWrote": {heard, role},
		"TestAChildWhoseStandardErrorIsGoneEndsWithItsOwnCode":         {role},
		"TestAChildGivenAnEmptyEnvironmentFindsItEmpty":                {},
	} {
		got, recorded := executed[name]
		if !recorded {
			t.Errorf("%s is not in the map", name)
			continue
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s executed %q, want %q: what its child executed, and what it did itself", name, got, want)
		}
	}
}
