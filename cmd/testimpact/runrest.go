// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

// run -rest: one shard's part of the tests a plan leaves out (rest.go), run
// plainly. The tests of a package run in one process, as the gate runs
// them: a database or a port they share is held by the package's TestMain
// as it is there, and what a test leaves behind the next one finds. go test
// gets no coverage flag, never answers from its cache, and takes the
// caller's GOFLAGS: how many packages run at one time is the caller's -p.
//
// One process a package has two costs a recording does not have. A test
// that ends the process takes the others with it: those run again without
// it, until each has a result. And a package may fail without naming a
// test. gotest.go says what is made of either.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
	"github.com/forgecart/test-impact/internal/workspace"
)

const (
	// patternMost bounds the names of one -run or -skip pattern, in bytes:
	// Linux takes no argument of 128 KiB and more.
	patternMost = 100 << 10
	// restRounds is how often a package's tests run again for a test that
	// ended the process, at most: past it those left have no result.
	restRounds = 20
	// A package is given restTimes the time its tests are taken for, and at
	// least restTimeout, go test's own default: a test that hangs is to fail
	// before its job is stopped, and one on a slow machine is not.
	restTimes   = 5
	restTimeout = 10 * time.Minute
	// restTail is how much of what a failed test printed is shown.
	restTail = 40
)

// restPart is what one package runs of the rest in one process.
type restPart struct {
	dir string
	// due are the names of the tests of the rest it runs.
	due []string
	// others is set where it runs every test of the package but those of
	// not: a test that the binary holds and no test file declares runs with
	// it. Of the parts of one package one is of this kind.
	others bool
	not    []string
}

// restParts are the parts of a shard, by package, or, where packages are
// named, the whole rest of each of them, whichever shard holds it.
func (p *recordingPlan) restParts(shard int, packages []string) []restPart {
	picked := map[string][]string{}
	for _, pick := range p.Picks {
		picked[pick.Package] = append(picked[pick.Package], pick.Name)
	}
	var parts []restPart
	if packages != nil {
		for _, dir := range packages {
			part := restPart{dir: dir, others: true, not: slices.Clone(picked[dir])}
			for _, s := range p.Rest.Shards {
				part.due = append(part.due, s.Tests[dir]...)
			}
			if len(part.due) > 0 {
				slices.Sort(part.due)
				parts = append(parts, part)
			}
		}
		return parts
	}
	for _, dir := range slices.Sorted(maps.Keys(p.Rest.Shards[shard].Tests)) {
		part := restPart{dir: dir, due: p.Rest.Shards[shard].Tests[dir], others: true, not: slices.Clone(picked[dir])}
		for i, s := range p.Rest.Shards {
			if i < shard && len(s.Tests[dir]) > 0 {
				part.others = false
			}
			if i != shard {
				part.not = append(part.not, s.Tests[dir]...)
			}
		}
		slices.Sort(part.not)
		parts = append(parts, part)
	}
	return parts
}

// known are the tests of the package the plan names, picked or not.
func (p *recordingPlan) known(dir string) []string {
	var names []string
	for _, pick := range p.Picks {
		if pick.Package == dir {
			names = append(names, pick.Name)
		}
	}
	for _, s := range p.Rest.Shards {
		names = append(names, s.Tests[dir]...)
	}
	return names
}

// restCall is one go test call: the parts it runs, and the names of its
// -run or its -skip pattern, none of both where it runs its packages whole.
type restCall struct {
	parts     []restPart
	run, skip []string
}

// restCalls puts the parts into as few calls as one pattern for all packages
// of a call allows: packages share a call where the pattern still runs every
// test due in each of them and no other test the plan names (known). Each
// call is as long as patternMost allows. A part whose pattern would be
// longer is cut, and then names what it runs.
func restCalls(parts []restPart, known func(dir string) []string) []restCall {
	var calls []restCall
	size := func(names []string) int {
		n := 0
		for _, name := range names {
			n += len(name) + 1
		}
		return n
	}
	meet := func(a, b []string) bool {
		return slices.ContainsFunc(a, func(name string) bool { return slices.Contains(b, name) })
	}
	union := func(a, b []string) []string {
		return slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(a), b...))))
	}
	// The packages that name what they do not run.
	var named []restPart
	for _, part := range parts {
		if !part.others || size(part.not) > patternMost {
			named = append(named, part)
			continue
		}
		at := slices.IndexFunc(calls, func(c restCall) bool {
			if size(union(c.skip, part.not)) > patternMost || meet(c.skip, part.due) {
				return false
			}
			return !slices.ContainsFunc(c.parts, func(other restPart) bool { return meet(part.not, other.due) })
		})
		if at < 0 {
			calls = append(calls, restCall{})
			at = len(calls) - 1
		}
		calls[at].parts = append(calls[at].parts, part)
		calls[at].skip = union(calls[at].skip, part.not)
	}
	// The packages that name what they run.
	first := len(calls)
	for _, part := range named {
		for len(part.due) > 0 {
			n := len(part.due)
			for size(part.due[:n]) > patternMost && n > 1 {
				n /= 2
			}
			cut := restPart{dir: part.dir, due: part.due[:n]}
			part.due = part.due[n:]
			at := slices.IndexFunc(calls[first:], func(c restCall) bool {
				run := union(c.run, cut.due)
				if size(run) > patternMost {
					return false
				}
				// Exactly the tests due of each package, of those known: two
				// cuts of one package are two processes of it.
				for _, p := range append(slices.Clone(c.parts), cut) {
					for _, name := range known(p.dir) {
						if slices.Contains(run, name) && !slices.Contains(p.due, name) {
							return false
						}
					}
				}
				return true
			})
			if at < 0 {
				calls = append(calls, restCall{})
				at = len(calls) - 1 - first
			}
			c := &calls[first+at]
			c.parts = append(c.parts, cut)
			c.run = union(c.run, cut.due)
		}
	}
	return calls
}

// restRun runs the parts of the rest and keeps how each test ended.
type restRun struct {
	ctx            context.Context
	w              world
	cfg            *testimpact.Config
	root, module   string
	plan           *recordingPlan
	count          int
	ownTimeout     bool
	printed        bool
	stdout, stderr io.Writer
	ended          map[string]ranTest
	calls          int
	// broken is what go test said where it ended without a word of a
	// package.
	broken error
}

// args are the arguments of a call; shown is the same line with a long
// pattern cut, for the log.
func (r *restRun) args(c restCall) (args, shown []string) {
	args = []string{"test", "-json", "-count=" + strconv.Itoa(r.count)}
	if tags := r.cfg.Build.Tags; len(tags) > 0 {
		args = append(args, "-tags="+strings.Join(tags, ","))
	}
	if !r.ownTimeout {
		args = append(args, "-timeout="+r.timeout(c).String())
	}
	shown = slices.Clone(args)
	switch {
	case len(c.run) > 0:
		args, shown = append(args, "-run", patternOf(c.run)), append(shown, "-run", shownPattern(c.run))
	case len(c.skip) > 0:
		args, shown = append(args, "-skip", patternOf(c.skip)), append(shown, "-skip", shownPattern(c.skip))
	}
	for _, part := range c.parts {
		pkg := "./" + strings.TrimPrefix(strings.TrimPrefix(part.dir, r.module), "/")
		args, shown = append(args, pkg), append(shown, pkg)
	}
	return args, shown
}

// timeout is the -timeout of a call, which go test gives each package for
// itself: that of the package whose tests the plan takes for the longest.
func (r *restRun) timeout(c restCall) time.Duration {
	var most int64
	for _, part := range c.parts {
		var millis int64
		for _, name := range part.due {
			millis += r.plan.Costs[part.dir+" "+name].Plain()
		}
		most = max(most, millis)
	}
	limit := time.Duration(most) * time.Millisecond * restTimes * time.Duration(r.count)
	return max(restTimeout, limit.Round(time.Second))
}

// play runs a call and then, for as long as a test that ended its process
// left others without a result, those again.
func (r *restRun) play(c restCall) {
	for round := 1; len(c.parts) > 0 && r.ctx.Err() == nil; round++ {
		args, shown := r.args(c)
		_, _ = fmt.Fprintf(r.stdout, "testimpact: %s: go %s\n", r.module, shellLine(shown))
		said := newTestStream(r.cfg.PackageDir, r.stdout)
		var problems lastText
		start := r.w.clock.Now()
		err := r.w.programs.stream(r.ctx, filepath.Join(r.root, filepath.FromSlash(r.module)), said, io.MultiWriter(r.stderr, writerFunc(problems.add)), "go", args...)
		said.end()
		r.calls++
		took := said.times(r.w.clock.Now().Sub(start).Milliseconds())
		gone := "go test ended without a word of its package"
		switch {
		case r.ctx.Err() != nil:
			gone = "the run was stopped before its package ended"
		case err != nil:
			gone += ": " + firstOf(problems.String(), err.Error())
		}
		var again []restPart
		named := false
		for _, part := range c.parts {
			state := said.packages[part.dir]
			done, open := state.judge(state.withSeen(part.due), gone)
			if (state == nil || state.ended == "") && r.broken == nil {
				r.broken = errors.New(gone)
			}
			for name, t := range done {
				t.ID, t.Millis = part.dir+" "+name, took[part.dir+" "+name]
				named = named || t.Ended == ranFailed || t.Ended == ranNone
				if t.Ended == ranFailed {
					t.Run, t.Skip = part.names()
					if s := state.tests[name]; s != nil {
						t.Seed = r.cfg.SeedFailure(s.text.String())
					}
					if r.printed {
						t.Output = kept(state.printed(name), os.Environ())
					}
				}
				r.ended[t.ID] = t
			}
			r.report(part, state, done, open)
			if len(open) == 0 {
				continue
			}
			if round == restRounds {
				for _, name := range open {
					r.ended[part.dir+" "+name] = ranTest{ID: part.dir + " " + name, Ended: ranNone, Why: fmt.Sprintf("the process of its package ended %d times before it ran", restRounds)}
				}
				continue
			}
			again = append(again, restPart{dir: part.dir, due: open})
		}
		if err != nil && !named && r.ctx.Err() == nil {
			// go test failed and says of no package that it did: what it
			// says of the others is not taken for the whole.
			gone = "go test failed and names no test or package that did: " + firstOf(problems.String(), err.Error())
			r.broken = cmp.Or(r.broken, errors.New(gone))
			for _, part := range c.parts {
				for _, name := range part.due {
					r.ended[part.dir+" "+name] = ranTest{ID: part.dir + " " + name, Ended: ranNone, Why: gone}
				}
			}
		}
		if len(again) == 0 {
			return
		}
		calls := restCalls(again, r.plan.known)
		for _, next := range calls[1:] {
			r.play(next)
		}
		c = calls[0]
	}
	// The run was stopped before this call.
	for _, part := range c.parts {
		for _, name := range part.due {
			id := part.dir + " " + name
			r.ended[id] = ranTest{ID: id, Ended: ranNone, Why: "the run was stopped before it ran"}
		}
	}
}

// names are the names of the pattern that runs the part alone.
func (p restPart) names() (run, skip []string) {
	if p.others {
		return nil, p.not
	}
	return p.due, nil
}

// report prints how a package ended: one line, and what each failed test
// printed last.
func (r *restRun) report(part restPart, state *packageState, done map[string]ranTest, again []string) {
	if state == nil {
		return
	}
	count := map[string]int{}
	var failed []string
	for name, t := range done {
		count[t.Ended]++
		if t.Ended == ranFailed {
			failed = append(failed, name)
		}
	}
	line := fmt.Sprintf("testimpact: %s: %d passed, %d failed, %d skipped, %.1f s", part.dir, count[ranPassed], count[ranFailed], count[ranSkipped], state.elapsed)
	if n := count[ranAbsent] + count[ranNone]; n > 0 {
		line += fmt.Sprintf(", %d did not run", n)
	}
	if len(again) > 0 {
		line += fmt.Sprintf("; its process ended before %d others, which run again", len(again))
	}
	_, _ = fmt.Fprintln(r.stdout, line)
	slices.Sort(failed)
	// The failed tests that said nothing of their own end, by the reason.
	silent := map[string][]string{}
	for _, name := range failed {
		if t := state.tests[name]; t != nil && t.failed {
			_, _ = fmt.Fprintf(r.stderr, "testimpact: %s %s failed in a plain run:\n%s\n", part.dir, name, tail(t.text.String(), restTail))
			continue
		}
		silent[done[name].Why] = append(silent[done[name].Why], name)
		if t := state.tests[name]; t != nil && t.running {
			_, _ = fmt.Fprintf(r.stderr, "testimpact: %s %s printed last:\n%s\n", part.dir, name, tail(t.text.String(), restTail))
		}
	}
	for _, why := range slices.Sorted(maps.Keys(silent)) {
		_, _ = fmt.Fprintf(r.stderr, "testimpact: %s failed in a plain run: %s: %s\n", part.dir, why, strings.Join(silent[why], ", "))
	}
	if len(silent) > 0 || len(again) > 0 {
		_, _ = fmt.Fprintf(r.stderr, "testimpact: what %s printed outside its tests:\n%s\n", part.dir, tail(state.text.String(), restTail))
	}
}

// writerFunc is a writer that hands on what it is given as text.
type writerFunc func(text string)

func (f writerFunc) Write(data []byte) (int, error) {
	f(string(data))
	return len(data), nil
}

// firstOf is the first line of text that says something, or other.
func firstOf(text, other string) string {
	for line := range strings.Lines(text) {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return other
}

// restFlags are the flags of run -rest.
type restFlags struct {
	root, plan, shard, out, variant string
	// packages are the packages named by -packages; nil without it.
	packages []string
	count    int
	// printed keeps in the file what each failed test printed (kept).
	dryRun, printed bool
}

// runRest is run -rest: it runs one shard's part of the rest, or that of
// the packages named, writes how each test ended, and fails where one
// failed or go test did not get to one. What it has when it is stopped it
// still writes.
func runRest(ctx context.Context, w world, cfg *testimpact.Config, f restFlags, stdout, stderr io.Writer) error {
	shard, of, ok := parseShard(f.shard)
	if !ok || f.out == "" && !f.dryRun {
		return fail.New(entry.CodeUsage, "run -rest takes -out <file> and -shard k/n with 0 <= k < n")
	}
	p, _, err := readRecordingPlan(f.plan)
	if err != nil {
		return err
	}
	switch {
	case p.Rest == nil:
		return fail.New(entry.CodeUsage, "run -rest runs what a plan leaves out of a recording, and the plan was not made with -rest: it does not say what that is")
	case f.packages == nil && of != len(p.Rest.Shards):
		return fail.Newf(entry.CodeUsage, "run -rest -shard %s: the plan deals the rest over %d shards", f.shard, len(p.Rest.Shards))
	}
	if cfg, err = forVariant(cfg, f.variant, "run", w.getenv, true); err != nil {
		return err
	}
	// go test names a package by its import path, the plan by its directory.
	if err := needPrefix(cfg, f.root); err != nil {
		return err
	}
	if err := p.checkRest(f.root); err != nil {
		return err
	}
	commit, err := (&git{ctx: ctx, root: f.root, programs: w.programs}).output("rev-parse", "HEAD")
	if err != nil {
		return err
	}
	for _, dir := range f.packages {
		// A plan of every test names none of them.
		if p.Mode != testimpact.ModeFull && len(p.known(dir)) == 0 {
			return fail.Newf(entry.CodeUsage, "run -rest -packages names %q, a package the plan knows no test of: it takes package directories under the root, such as libs/payments/fees", dir)
		}
	}
	parts := p.restParts(shard, f.packages)
	due := 0
	for _, part := range parts {
		due += len(part.due)
	}
	r := &restRun{
		ctx: ctx, w: w, cfg: cfg, root: f.root, module: p.Module, plan: p, count: f.count, ownTimeout: goflagNamed(w.getenv("GOFLAGS"), "timeout"),
		stdout: stdout, stderr: stderr, ended: map[string]ranTest{}, printed: f.printed,
	}
	calls := restCalls(parts, p.known)
	if f.dryRun {
		for _, c := range calls {
			args, _ := r.args(c)
			_, _ = fmt.Fprintf(stdout, "testimpact: %s: go %s\n", p.Module, shellLine(args))
		}
		return nil
	}
	results := &ranFile{Ran: ranFormat, Commit: strings.TrimSpace(string(commit)), Module: p.Module, Variant: f.variant, Tests: []ranTest{}}
	where := "of the packages named"
	if f.packages == nil {
		results.Shard = f.shard
		where = "of shard " + f.shard
	}
	if due == 0 {
		_, _ = fmt.Fprintf(stdout, "testimpact: %s: no test %s is left to run plainly: the recording holds them all\n", p.Module, where)
		return results.write(f.out)
	}
	start := w.clock.Now()
	for _, c := range calls {
		r.play(c)
	}
	n := map[string]int{}
	var failed []string
	for _, id := range slices.Sorted(maps.Keys(r.ended)) {
		t := r.ended[id]
		results.Tests = append(results.Tests, t)
		n[t.Ended]++
		if t.Ended == ranFailed {
			failed = append(failed, id)
		}
	}
	if err := results.write(f.out); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "testimpact: %s: %d tests of the rest, %s, ran plainly in %d s and %d go test calls: %d passed, %d failed, %d skipped themselves, %d did not run\n",
		p.Module, due, where, int(w.clock.Now().Sub(start).Seconds()), r.calls, n[ranPassed], n[ranFailed], n[ranSkipped], n[ranAbsent]+n[ranNone])
	switch {
	case ctx.Err() != nil:
		return fail.Wrap(ctx.Err(), codeProgram, "run the rest: "+strconv.Itoa(n[ranNone])+" tests have no result")
	case len(failed) > 0:
		return fail.Newf(codeFailed, "%d of %d tests failed when they ran plainly: %s", len(failed), due, strings.Join(failed, ", "))
	case n[ranNone] > 0:
		return fail.Newf(codeFailed, "%d of %d tests have no result: %v", n[ranNone], due, r.broken)
	}
	return nil
}

// checkRest refuses a plan that names what is no test of its module: the plan
// is a file, and where go test runs and on what is checked against the
// workspace, not taken from it. The picks count too: a -skip pattern names
// them.
func (p *recordingPlan) checkRest(root string) error {
	modules, err := workspace.Uses(root)
	if err != nil {
		return err
	}
	if !contains(modules, p.Module) {
		return fail.Newf(entry.CodeUsage, "the plan's module %q is no module of go.work", p.Module)
	}
	check := func(dir string, names ...string) error {
		if dir != p.Module && !strings.HasPrefix(dir, p.Module+"/") || strings.Contains(dir, "..") {
			return fail.Newf(entry.CodeUsage, "the plan names the package %q, which is not under its module %s", dir, p.Module)
		}
		for _, name := range names {
			if !testimpact.IsTestName(name) || strings.ContainsFunc(name, func(c rune) bool { return c != '_' && !unicode.IsLetter(c) && !unicode.IsDigit(c) }) {
				return fail.Newf(entry.CodeUsage, "the plan names the test %q of %s: no test function has such a name", name, dir)
			}
		}
		return nil
	}
	for _, pick := range p.Picks {
		if err := check(pick.Package, pick.Name); err != nil {
			return err
		}
	}
	for _, s := range p.Rest.Shards {
		for dir, names := range s.Tests {
			if err := check(dir, names...); err != nil {
				return err
			}
		}
	}
	return nil
}
