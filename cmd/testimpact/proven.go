// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"flag"
	"maps"
	"slices"
	"strings"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/config"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// provenFlag adds -proven to the flags of a subcommand that judges a change
// from its base.
func provenFlag(flags *flag.FlagSet) *string {
	return flags.String("proven", "", "with -base: an earlier commit of the same change that was tested in full and was green. A fullRun rule marked once then does not count for a file that the commit changed, since its merge base with -trunk (by default -base) and since its parent, and for which its own config ran every test. A commit is not used where any file it changed since that merge base is no longer as it was there, where it cannot be read, or where it answers for no changed file: every test then runs as without it, and a note says why")
}

// laterFlag adds -full-later to the flags of a subcommand that judges a
// change from its base.
func laterFlag(flags *flag.FlagSet) *bool {
	return flags.Bool("full-later", false, "with -base: a later run of the same change, which cannot land without it, is planned without this flag and runs every test for the files of a fullRun rule marked once, as a merge queue does. Such a rule then does not count here, whatever its file holds. Not together with -proven, and refused in a run of GitHub's merge queue ("+eventVariable+" is "+queueEvent+")")
}

// GitHub Actions names the event of a run in eventVariable. queueEvent is that
// of its merge queue, after whose run a change lands.
const (
	eventVariable = "GITHUB_EVENT_NAME"
	queueEvent    = "merge_group"
)

// checkLater refuses a command line that cannot mean its -full-later. With
// -proven it says that every test has run for the change's files, and that it
// is still to. With an argument that is no flag it may be "-full-later false",
// which sets the flag and ends the reading of flags. And in a run of the merge
// queue there is no later run: every test would be left out for good.
func checkLater(subcommand, proven string, later bool, rest []string, getenv func(string) string) error {
	switch {
	case later && proven != "":
		return fail.Newf(entry.CodeUsage, "%s takes -proven <commit> or -full-later, not both: either an earlier run of every test is enough for the files of a rule marked once, or a later one is to come", subcommand)
	case later && len(rest) > 0:
		return fail.Newf(entry.CodeUsage, "%s -full-later: %q is no flag, and no flag after it was read; a value needs an equals sign, as in -full-later=false", subcommand, rest[0])
	case later && getenv(eventVariable) == queueEvent:
		return fail.Newf(entry.CodeUsage, "%s -full-later in a run of the merge queue (%s is %s): the change lands after it, and no later run is left for every test", subcommand, eventVariable, queueEvent)
	}
	return nil
}

// baseAlone says why neither flag is used in a plan without -base.
const baseAlone = "it is read with -base alone, for the plan of a change"

// laterBy returns what a run to come answers for (-full-later): every file of
// the change. That the change cannot land without that run, and that it is
// planned without the flag, is the caller's word.
//
// The config of the tree under test says which rules are marked once, and the
// change itself may have added the mark. No change gets around the run of
// every test by that: the run to come goes by the same config, and without the
// flag a rule runs every test for its file, marked or not. So does the built-in
// rule of the config's own file, which no config takes away.
func laterBy(base string) *testimpact.Proven {
	p := &testimpact.Proven{Later: true}
	if base == "" {
		p.Problem = baseAlone
	}
	return p
}

// provenBy returns what the run of an earlier commit of the change answers for
// (-proven); nil where none is named. That the commit's run was green, and ran
// all its plans asked for, is the caller's word. Which files it ran every test
// for is read here, by the commit's own config (testimpact.Config.EveryTest):
// those the commit changed since its merge base with the trunk, and since its
// parent too. For the gate may have judged it from either: in a merge queue an
// entry is built on the one ahead, and a gate that judges it from that one runs
// no test for what the entry ahead changed.
//
// The run says that each test passes with these files and with all else the
// commit's own change held. So the tree under test must hold all of that still:
// every file the commit changed since its merge base with the trunk, with the
// content and the mode it had there. Where one differs, a later push may have
// taken code back, or an entry ahead may have left the merge queue, and a test
// may fail that nothing in the change reaches: the file reads as its base does.
// A file that is still in the change may hide the same, for a Go file is judged
// by its functions, and one of them may be as it was before the change again.
//
// The head need not descend from the commit: a merge queue may squash the
// change into a new one. A commit this cannot be read of, or that answers for
// no changed file, is not used. It is never an error: the plan is as without
// it, and its notes say why.
func provenBy(g *git, cfg *testimpact.Config, commit, trunk, base, head string) *testimpact.Proven {
	if commit == "" {
		return nil
	}
	unused := func(why string) *testimpact.Proven { return &testimpact.Proven{Commit: commit, Problem: why} }
	// asked keeps what git does not answer here from failing the plan.
	asked := &git{ctx: g.ctx, root: g.root, programs: g.programs}
	trunk = cmp.Or(trunk, base)
	switch {
	case base == "":
		return unused(baseAlone)
	case !asked.hasCommit(commit):
		return unused("the commit is not in this clone")
	case cfg.File == "":
		return unused("the config is no file of the workspace, so the commit's own is not known")
	}
	text := asked.show(commit, cfg.File)
	if text == nil {
		return unused("the commit's " + cfg.File + " cannot be read, or there is none")
	}
	then, err := config.Parse(text, cfg.File)
	if err != nil {
		return unused("the commit's config is not one this version reads: " + firstLine(err))
	}
	then.File = cfg.File
	// Where git fails, out is empty.
	out, _ := asked.output("merge-base", "--all", commit, trunk)
	forks := strings.Fields(string(out))
	if len(forks) != 1 {
		return unused("the commit has no single merge base with " + trunk + " in this clone, so its own change is not known")
	}
	own, ownErr := asked.changes(forks[0], commit)
	if ownErr == nil && len(own) == 0 {
		return unused("it has no change of its own since its merge base with " + trunk + " (a commit that landed has none)")
	}
	parent := commit + "^1"
	last, lastErr := asked.changes(parent, commit)
	since, sinceErr := asked.changes(commit, head)
	change, changeErr := asked.changes(base, head)
	// ran are the files the gate ran every test for if it judged the commit
	// from another one.
	ran := func(from string, changes []testimpact.Change) map[string]bool {
		return then.EveryTest(changes, &trees{git: asked, root: g.root, base: from, head: commit, cfg: &then})
	}
	files, alone := ran(forks[0], own), ran(parent, last)
	for _, err := range []error{ownErr, lastErr, sinceErr, changeErr, asked.failed} {
		if err != nil {
			return unused("git gave no answer about the commit: " + firstLine(err))
		}
	}
	// On an older trunk the tree under test lacks what the commit was tested
	// with and did not change itself.
	if !asked.isAncestor(forks[0], base) {
		return unused("it lies on a later trunk than the change, whose base does not hold its merge base with " + trunk)
	}
	maps.DeleteFunc(files, func(file string, _ bool) bool { return !alone[file] })
	p := &testimpact.Proven{Commit: commit, Files: files}
	if !slices.ContainsFunc(change, func(c testimpact.Change) bool { return cfg.Spared(p, c.Path) }) {
		return unused("no changed file is one that it is sure to have run every test for and whose rules are all marked once")
	}
	differs := map[string]bool{}
	for _, c := range since {
		differs[c.Path] = true
	}
	for _, c := range own {
		if differs[c.Path] {
			return unused(c.Path + ", which its own change touched, is no longer as it was there")
		}
	}
	return p
}

// beside judges the jobs beside another run of the change, and returns the
// log's notes on it. A file that run answers for keeps no job for a rule of
// every test (jobInput, buildList).
func (r *reach) beside(p *testimpact.Proven) []string {
	r.src.proven = p
	var spared []string
	for _, c := range r.changes {
		if r.cfg.Spared(p, c.Path) {
			spared = append(spared, c.Path)
		}
	}
	if slices.ContainsFunc(spared, isModuleFile) {
		r.build = buildList(r.git, r.src, r.changes)
	}
	if p != nil && p.Later {
		// No run is of every test for a file that a tool takes before the rule,
		// or whose comments alone changed: a plan does not note it either.
		every := r.cfg.EveryTest(r.changes, r.src)
		spared = slices.DeleteFunc(spared, func(file string) bool { return !every[file] })
	}
	return p.Notes(spared...)
}
