// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

// The verdict of a gate run's failures. A test that failed in a gate job is
// not always the pull request's own red: it may be a flake, or it may have
// failed on the trunk before the change. A pull request's own level of the
// impact levels widens only on its own red, so each failure is checked
// before it counts: it runs again, and the map the plan read is asked how
// the test ended when it was recorded. The verdict is kept beside the plan
// in the gate's selection artifact (selections reads it, missed.go). It
// never decides whether the job fails: the job has passed or failed on its
// own already.

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// verdictFormat is the version of the verdict file's layout.
const verdictFormat = 1

// The classes of a failure of a gate run, in the order a failed test is
// checked for them: a flake before an inherited failure, an inherited one
// before the pull request's own.
const (
	// classFlake: a run of the test again passed.
	classFlake = "flake"
	// classInherited: it failed each run again, and the map the plan read
	// holds it as failed or skipped: it was red before the change.
	classInherited = "inherited"
	// classOwn: it failed each run again, and nothing says it was red
	// before the change: the pull request's own red.
	classOwn = "own"
	// classNontest: no test is named (a package that did not build, whose
	// process died or ran out of time, or an empty log): never the pull
	// request's own red of a test.
	classNontest = "nontest"
)

// verdictFile is what verdict writes: <module>.verdict.json, beside the
// plan in the gate's selection artifact.
type verdictFile struct {
	Format int `json:"format"`
	// Module and MapCommit are the plan's.
	Module    string `json:"module"`
	MapCommit string `json:"mapCommit"`
	// Effective are the levels the plan was judged at (its
	// levels.effective); nil for a plan without levels.
	Effective map[testimpact.RuleID]string `json:"effective,omitempty"`
	// Rerun is how often each failed test ran again at most, and Base what
	// was asked of the base (trust.checks).
	Rerun int                  `json:"rerun"`
	Base  testimpact.BaseCheck `json:"base"`
	// Problem says why the map the plan read was not asked how a test
	// ended, where Base is known: no failed test is then inherited.
	Problem string `json:"problem,omitempty"`
	// Tests are the failures of the module's packages, as
	// testimpact.Config.Failures reads them from the log, each with its
	// class; another module's failures are left to its own verdict.
	Tests []verdictTest `json:"tests,omitempty"`
	// Counts are the failures by class, and Green is set where none is the
	// pull request's own.
	Counts verdictCounts `json:"counts"`
	Green  bool          `json:"green"`
}

// verdictTest is one failure of a gate run and its class.
type verdictTest struct {
	// ID is "<package> <name>", the package alone for a package that failed
	// without naming a test, and "" for an empty log.
	ID    string `json:"id"`
	Class string `json:"class"`
	// Picked is set for a test the plan ran: one it picked, any test of a
	// plan of every test, and for a package that failed without naming a
	// test, a package the plan picked a test of. In shadow every test ran,
	// the ones the plan did not pick among them.
	Picked bool `json:"picked"`
	// Reruns is how often the test ran again: up to the first run that
	// passed. A run that failed, skipped the test or ran none is no pass.
	Reruns int `json:"reruns"`
	// Why says what made the class.
	Why string `json:"why"`
}

// verdictCounts are the failures of a gate run by class.
type verdictCounts struct {
	Own       int `json:"own"`
	Flake     int `json:"flake"`
	Inherited int `json:"inherited"`
	Nontest   int `json:"nontest"`
}

// gateVerdict sorts the failures of a gate job's run of its tests into
// the pull request's own red, flakes, failures inherited from the trunk,
// and failures that name no test. It fails only for an input it cannot
// read, or a command line or map that does not fit: whatever it finds, the
// job has failed or passed on its own already.
func gateVerdict(ctx context.Context, args []string, w world, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("testimpact verdict", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "workspace root")
	configFile := configFlag(flags)
	planFile := flags.String("plan", "", "the plan the job ran by (testimpact plan -out)")
	logFile := flags.String("log", "", "what the job's go test printed")
	mapFile := flags.String("map", "", "the map the plan read: a failed test it holds as failed or skipped is inherited, where the config's trust.checks.base is known")
	out := flags.String("out", "", "write the verdict to this file as JSON, <module>.verdict.json beside the plan")
	rerun := flags.Int("rerun", 0, "how often a failed test runs again, go test -count=1 -v -run '^<name>$' in its package, before it counts as red: a run that passes makes it a flake (default: the config's trust.checks.rerun); "+
		"0 runs none, and with trust.checks.base off every failed test is then the pull request's own: unsafe, for each flake and each failure inherited from the trunk then widens the pull request's own level")
	if err := flags.Parse(args); err != nil {
		return fail.Wrap(err, entry.CodeUsage, "parse flags")
	}
	if *planFile == "" || *logFile == "" || *out == "" {
		return fail.New(entry.CodeUsage, "verdict takes -plan <plan>, -log <go test output> and -out <module>.verdict.json")
	}
	cfg, err := readConfig(*configFile, *root)
	if err != nil {
		return err
	}
	runs := cfg.Trust.Checks.Rerun
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "rerun" {
			runs = *rerun
		}
	})
	if runs < 0 {
		return fail.Newf(entry.CodeUsage, "verdict -rerun %d: the count is 0 or more", runs)
	}
	// The log names packages by import path: the config's.
	if err := needPrefix(cfg, *root); err != nil {
		return err
	}
	p, _, err := readPlan(*planFile)
	if err != nil {
		return err
	}
	// A failure of a variant's pass runs again in that pass: with its tags,
	// in the job's environment, which sets its variables.
	if runs > 0 {
		if cfg, err = forVariant(cfg, p.Variant, "verdict of a plan", w.getenv, true); err != nil {
			return err
		}
	}
	log, err := os.ReadFile(*logFile)
	if err != nil {
		return fail.Wrap(err, codeRead, "read the log "+*logFile)
	}
	v := verdictFile{Format: verdictFormat, Module: p.Module, MapCommit: p.MapCommit, Rerun: runs, Base: cfg.Trust.Checks.Base}
	if p.Levels != nil {
		v.Effective = p.Levels.Effective
	}
	// The base's view of each test: how the map the plan read holds it.
	var held map[string]testimpact.Test
	if v.Base == testimpact.BaseKnown {
		if held, v.Problem, err = heldTests(p, *mapFile); err != nil {
			return err
		}
	}
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(stdout, format+"\n", args...) }
	if runs == 0 && v.Base == testimpact.BaseOff {
		line("testimpact: %s: verdict: -rerun 0 and trust.checks.base off: every failed test is the pull request's own, flakes and failures inherited from the trunk among them (unsafe)", p.Module)
	}
	if v.Problem != "" {
		line("testimpact: %s: verdict: no failed test is inherited: %s", p.Module, v.Problem)
	}
	if len(bytes.TrimSpace(log)) == 0 {
		v.Tests = append(v.Tests, verdictTest{Class: classNontest, Why: "the log is empty: nothing says which test failed"})
	}
	for _, f := range cfg.Failures(log) {
		if !inModule(f.Package, p.Module) {
			// Another module's failure is its own verdict's.
			line("testimpact: %s: verdict: %s is not of the module: not judged here", p.Module, f)
			continue
		}
		t := verdictTest{ID: strings.TrimSpace(f.Package + " " + f.Name), Picked: pickedBy(p, f)}
		if f.Name == "" {
			t.Class, t.Why = classNontest, "the package failed without naming a test: it did not build, its process died, or it ran out of time"
			v.Tests = append(v.Tests, t)
			continue
		}
		passed := false
		for !passed && t.Reruns < runs {
			t.Reruns++
			if passed, err = rerunTest(ctx, w, cfg, *root, p.Module, f, stdout); err != nil {
				return err
			}
		}
		recorded, known := held[t.ID]
		switch {
		case passed:
			t.Class, t.Why = classFlake, fmt.Sprintf("it passed on run %d of %d again", t.Reruns, runs)
		case known && (recorded.Skipped || !recorded.Passed):
			t.Class, t.Why = classInherited, fmt.Sprintf("%s, and the map of %s holds it as %s", notPassedAgain(t.Reruns), short(p.MapCommit), endOf(recorded))
		default:
			t.Class, t.Why = classOwn, notPassedAgain(t.Reruns)
			switch {
			case v.Base != testimpact.BaseKnown:
				t.Why += ", and the base is not asked (trust.checks.base off)"
			case v.Problem != "":
				t.Why += ", and nothing says how it ended on the base"
			case known:
				t.Why += fmt.Sprintf(", and the map of %s holds it as passed", short(p.MapCommit))
			default:
				t.Why += fmt.Sprintf(", and the map of %s does not hold it: new, or never recorded", short(p.MapCommit))
			}
		}
		v.Tests = append(v.Tests, t)
	}
	for _, t := range v.Tests {
		switch t.Class {
		case classOwn:
			v.Counts.Own++
		case classFlake:
			v.Counts.Flake++
		case classInherited:
			v.Counts.Inherited++
		default:
			v.Counts.Nontest++
		}
		picked := ""
		if !t.Picked && t.ID != "" {
			picked = " (not picked)"
		}
		line("testimpact: %s: verdict: %s %s%s: %s", p.Module, strings.ToUpper(t.Class), orLog(t.ID), picked, t.Why)
	}
	v.Green = v.Counts.Own == 0
	said := "green: no failed test is the pull request's own"
	if !v.Green {
		said = "red: the pull request's own"
	}
	line("testimpact: %s: verdict: %d failed: %d own, %d flake, %d inherited, %d nontest; %s", p.Module, len(v.Tests), v.Counts.Own, v.Counts.Flake, v.Counts.Inherited, v.Counts.Nontest, said)
	data, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return fail.Wrap(err, codeRead, "write the verdict")
	}
	return writeFile(*out, data)
}

// heldTests returns the tests of the map the plan read, by "<package>
// <name>"; for a plan that read no map, none and why. A map file that
// cannot be read, or that is not the one the plan read, fails.
func heldTests(p *testimpact.Plan, file string) (map[string]testimpact.Test, string, error) {
	if p.MapCommit == "" {
		return nil, "the plan read no map", nil
	}
	if file == "" {
		return nil, "", fail.New(entry.CodeUsage, "verdict takes -map <map>, the map the plan read, where the config's trust.checks.base is known")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, "", fail.Wrap(err, codeRead, "read the map "+file)
	}
	m, err := testimpact.ReadBytes(data)
	if err != nil {
		return nil, "", fail.Wrap(err, codeRead, "read the map "+file)
	}
	if m.Commit != p.MapCommit || m.Module != p.Module {
		return nil, "", fail.Newf(entry.CodeUsage, "the map %s is of %s at %s, and the plan read the map of %s at %s", file, m.Module, short(m.Commit), p.Module, short(p.MapCommit))
	}
	held := make(map[string]testimpact.Test, len(m.Tests))
	for _, t := range m.Tests {
		held[t.ID()] = t
	}
	return held, "", nil
}

// pickedBy reports whether the plan ran a failure's test: see verdictTest.
func pickedBy(p *testimpact.Plan, f testimpact.Failure) bool {
	if p.Mode == testimpact.ModeFull {
		return true
	}
	for _, pick := range p.Picks {
		if pick.Package == f.Package && (f.Name == "" || pick.Name == f.Name) {
			return true
		}
	}
	return false
}

// inModule reports whether a package directory is the module's or under
// it, and names no parent directory.
func inModule(pkg, module string) bool {
	return !slices.Contains(strings.Split(pkg, "/"), "..") && (pkg == module || strings.HasPrefix(pkg, module+"/"))
}

// rerunTest runs a failed test once again in its package, as the gate ran
// it: with -count=1, so that Go's test cache does not answer, and the
// config's build tags; and with -v, so that go test names how the test
// ended. It passed only where go test ended well and says the test passed:
// a run that skipped it, matched no test or found no test file proves
// nothing. A package directory that is not under the root (a wrong -root)
// and a stopped command fail it.
func rerunTest(ctx context.Context, w world, cfg *testimpact.Config, root, module string, f testimpact.Failure, stdout io.Writer) (bool, error) {
	dir := filepath.Join(root, filepath.FromSlash(f.Package))
	if !isDir(dir) {
		return false, fail.Newf(codeRead, "run %s again: the package's directory %s is not there: -root is the workspace's root", f, dir)
	}
	goArgs := []string{"test", "-count=1", "-v"}
	if tags := cfg.Build.Tags; len(tags) > 0 {
		goArgs = append(goArgs, "-tags="+strings.Join(tags, ","))
	}
	goArgs = append(goArgs, "-run", "^"+regexp.QuoteMeta(f.Name)+"$", ".")
	_, _ = fmt.Fprintf(stdout, "testimpact: %s: verdict: in %s: go %s\n", module, f.Package, shellLine(goArgs))
	printed, err := w.programs.output(ctx, dir, true, "go", goArgs...)
	_, _ = stdout.Write(printed)
	if ctx.Err() != nil {
		return false, fail.Wrap(ctx.Err(), codeProgram, "run "+f.String()+" again")
	}
	if err != nil {
		return false, nil
	}
	// go test -v puts a top-level test's end at the start of its line.
	for line := range strings.Lines(string(printed)) {
		if strings.HasPrefix(line, "--- PASS: "+f.Name+" ") {
			return true, nil
		}
	}
	return false, nil
}

// notPassedAgain words how often a failed test ran again without passing.
func notPassedAgain(runs int) string {
	switch runs {
	case 0:
		return "it did not run again (-rerun 0)"
	case 1:
		return "it did not pass again"
	}
	return "it passed on none of " + strconv.Itoa(runs) + " runs again"
}

// endOf words how a map holds a test that did not pass.
func endOf(t testimpact.Test) string {
	if t.Skipped {
		return "skipped"
	}
	return "failed"
}

// orLog names a failure for a line: the log, where none names a test.
func orLog(id string) string {
	if id == "" {
		return "the log"
	}
	return id
}
