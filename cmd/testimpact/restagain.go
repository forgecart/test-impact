// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

// A test that failed when it ran plainly (rest.go) runs again plainly, not
// under the recorder: it failed without one. It runs alone first, which is
// quick, and where it passes alone, beside the tests it failed beside: a
// test may fail only there, for what another one left behind or holds at
// the same time. Such a failure is no flake. It is searched for beside them
// at each landing too, and stays a MISS.

import (
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/fail"
)

// pattern is the -run or -skip pattern the test's package ran with when it
// failed; none for a package that ran whole.
func (p plainFailure) pattern() []string {
	switch {
	case len(p.Run) > 0:
		return []string{"-run", patternOf(p.Run)}
	case len(p.Skip) > 0:
		return []string{"-skip", patternOf(p.Skip)}
	}
	return nil
}

// text says how the test failed, as a verdict's line tells it, with the
// command that runs its package as it ran.
func (p plainFailure) text(id string) string {
	dir, _, _ := strings.Cut(id, " ")
	shown := []string{"go", "test", "-count=1"}
	switch {
	case len(p.Run) > 0:
		shown = append(shown, "-run", shownPattern(p.Run))
	case len(p.Skip) > 0:
		shown = append(shown, "-skip", shownPattern(p.Skip))
	}
	text := "It failed in a plain run"
	if p.Variant != "" {
		text += " of the variant " + p.Variant
	}
	text += " (" + shellLine(append(shown, ".")) + " in " + dir + ")"
	if p.Why != "" {
		text += ": " + p.Why
	}
	return text + "."
}

// plainRuns is what the runs again of a test that failed plainly came to,
// at the commit it failed at.
type plainRuns struct {
	reruns []rerunDone
	// flake says why it is one, "" where it is none.
	flake string
	// past names the run the budget left no time for, cannot says why it
	// runs nowhere here, and atHead is how its last run ended.
	past, cannot, atHead string
	// again runs it at a commit the way it failed again, and by says how.
	again func(dir, commit string) (string, error)
	by    string
}

// plainAgain runs a test that failed plainly again: alone as often as a
// recorded one runs again under the recorder (-reruns), but at least once,
// and, where it passes, beside the tests it failed beside. It is a flake
// where it passes there too.
func (a *attributor) plainAgain(f testimpact.Failure, how plainFailure) (plainRuns, error) {
	cfg, err := forVariant(a.cfg, how.Variant, a.says, a.w.getenv, true)
	if err != nil {
		return plainRuns{cannot: "it failed in the pass of the variant " + how.Variant + ", which does not run here: " + err.Error()}, nil
	}
	done := plainRuns{again: a.onceForPackage(f, how, byGoTest, func(dir, commit string) (string, error) { return a.goTestOf(cfg, dir, commit, f) }), by: byGoTest}
	beside := a.onceForPackage(f, how, byGoTestBeside, func(dir, commit string) (string, error) { return a.goTestBeside(cfg, dir, commit, f, how) })
	run := func(by string, again func(dir, commit string) (string, error)) (string, error) {
		ended, err := again(a.root, a.commit)
		if err == nil {
			done.reruns = append(done.reruns, rerunDone{Commit: a.commit, By: by, Ended: ended})
			done.atHead = ended
		}
		return ended, err
	}
	for i := range max(a.runs, 1) {
		if a.spent() {
			done.past = "it ran again under go test -run"
			return done, nil
		}
		ended, err := run(byGoTest, done.again)
		if err != nil {
			return done, err
		}
		if ended != endPassed {
			continue
		}
		if slices.Equal(how.Run, []string{f.Name}) {
			// It ran alone when it failed.
			done.flake = fmt.Sprintf("it failed in a plain run and passed under go test -run at %s on run %d again", short(a.commit), i+1)
			return done, nil
		}
		if a.spent() {
			done.past = "it ran again beside the tests it failed beside"
			return done, nil
		}
		if ended, err = run(byGoTestBeside, beside); err != nil {
			return done, err
		}
		if ended == endPassed {
			done.flake = fmt.Sprintf("it failed in a plain run and passed at %s again, alone and beside the tests it had run beside", short(a.commit))
			return done, nil
		}
		// It passes alone and fails beside them: it runs so from here on.
		done.again, done.by = beside, byGoTestBeside
		return done, nil
	}
	return done, nil
}

// onceForPackage is run, the run again of a test at a commit, but for a
// test whose whole package failed: there it runs once for all of its tests.
// A package that does not build may have hundreds, and what is said of one
// at a commit holds for each.
func (a *attributor) onceForPackage(f testimpact.Failure, how plainFailure, by string, run func(dir, commit string) (string, error)) func(dir, commit string) (string, error) {
	if !how.Package {
		return run
	}
	return func(dir, commit string) (string, error) {
		key := strings.Join([]string{by, commit, how.Variant, f.Package}, " ")
		if ended, ok := a.packages[key]; ok {
			return ended, nil
		}
		ended, err := run(dir, commit)
		if err == nil {
			if a.packages == nil {
				a.packages = map[string]string{}
			}
			a.packages[key] = ended
		}
		return ended, err
	}
}

// goTestBeside runs a failed test in its package under the tree at dir with
// the tests it ran beside when it failed plainly, in the pass cfg is of,
// and says how it ended there itself.
func (a *attributor) goTestBeside(cfg *testimpact.Config, dir, commit string, f testimpact.Failure, how plainFailure) (string, error) {
	pkgDir := filepath.Join(dir, filepath.FromSlash(f.Package))
	if !isDir(pkgDir) {
		return endNotRun, nil
	}
	goArgs := []string{"test", "-json", "-count=1"}
	if tags := cfg.Build.Tags; len(tags) > 0 {
		goArgs = append(goArgs, "-tags="+strings.Join(tags, ","))
	}
	goArgs = append(append(goArgs, how.pattern()...), ".")
	_, _ = fmt.Fprintf(a.stdout, "testimpact: %s: %s: at %s in %s, beside the tests it failed beside: go %s\n", a.module, a.says, short(commit), f.Package, shellLine(goArgs))
	printed, _ := a.w.programs.output(a.ctx, pkgDir, true, "go", goArgs...)
	if a.ctx.Err() != nil {
		return "", fail.Wrap(a.ctx.Err(), codeProgram, "run "+f.String()+" again")
	}
	said := newTestStream(cfg.PackageDir, io.Discard)
	_, _ = said.Write(printed)
	said.end()
	state := said.packages[f.Package]
	done, _ := state.judge([]string{f.Name}, "")
	ended := done[f.Name].Ended
	_, _ = fmt.Fprintf(a.stdout, "testimpact: %s: %s: %s %s there\n", a.module, a.says, f, map[string]string{ranPassed: "passed", ranFailed: "failed"}[ended])
	if state != nil {
		if t := state.tests[f.Name]; t != nil {
			_, _ = fmt.Fprintf(a.stdout, "%s\n", tail(t.text.String(), recordedTailLines))
		}
	}
	switch ended {
	case ranPassed:
		return endPassed, nil
	case ranFailed:
		return endFailed, nil
	}
	return endNotRun, nil
}

// confirmPlain runs a test that would be a MISS and that failed plainly
// again, alone. Whatever it does it stays one: it failed without the
// recorder, so it is none that failed only when recorded. It returns what
// the run says of it.
func (a *attributor) confirmPlain(f testimpact.Failure, how plainFailure) (string, error) {
	cfg, err := forVariant(a.cfg, how.Variant, a.says, a.w.getenv, true)
	if err != nil {
		return "it failed in the pass of the variant " + how.Variant + ", which does not run here: " + err.Error(), nil
	}
	if a.spent() {
		return fmt.Sprintf("past the budget of %s, before it ran again under go test -run", a.budget), nil
	}
	run := a.onceForPackage(f, how, byGoTest, func(dir, commit string) (string, error) { return a.goTestOf(cfg, dir, commit, f) })
	ended, err := run(a.root, a.commit)
	switch {
	case err != nil:
		return "", err
	case ended == endPassed && !slices.Equal(how.Run, []string{f.Name}):
		return fmt.Sprintf("it failed in a plain run and passed alone under go test -run at %s: a flake, or it fails only beside the tests it ran beside", short(a.commit)), nil
	case ended == endPassed:
		return fmt.Sprintf("it failed in a plain run and passed under go test -run at %s: a flake", short(a.commit)), nil
	}
	return fmt.Sprintf("it failed in a plain run, and under go test -run at %s it %s", short(a.commit), endedText(ended)), nil
}
