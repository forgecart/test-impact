// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"flag"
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
	return flags.String("proven", "", "with -base: an earlier head of the same change that was tested in full and was green. A fullRun rule marked once, as the built-in rule of the config's own file is, then does not count for a file that is in this commit as it is now, that the commit's own change touched (since its merge base with -trunk, by default -base), and for which the commit's own config ran every test. A commit that cannot be read is not used, and a note says why")
}

// laterFlag adds -full-later to the flags of a subcommand that judges a
// change from its base.
func laterFlag(flags *flag.FlagSet) *bool {
	return flags.Bool("full-later", false, "with -base: a later run of the same change, which cannot land without it, is planned without this flag and runs every test for the files of a fullRun rule marked once, as a merge queue does. Such a rule, and the built-in one of the config's own file, then does not count here, whatever its file holds. Not together with -proven")
}

// checkLater refuses a command line that cannot mean its -full-later. With
// -proven it says that every test has run for the change's files, and that it
// is still to. With an argument that is no flag it may be "-full-later false",
// which sets the flag and ends the reading of flags.
func checkLater(subcommand, proven string, later bool, rest []string) error {
	switch {
	case later && proven != "":
		return fail.Newf(entry.CodeUsage, "%s takes -proven <commit> or -full-later, not both: either an earlier run of every test is enough for the files of a rule marked once, or a later one is to come", subcommand)
	case later && len(rest) > 0:
		return fail.Newf(entry.CodeUsage, "%s -full-later takes no argument that is no flag, and %q is one: no flag after it was read, and a value needs an =, as in -full-later=false", subcommand, rest[0])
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
// change itself may have added the mark. No change frees itself of the run of
// every test so: the run to come goes by the same config, and without the flag
// a rule runs every test for its file, marked or not. So does the built-in
// rule of the config's own file, which no config takes away.
func laterBy(base string) *testimpact.Proven {
	p := &testimpact.Proven{Later: true}
	if base == "" {
		p.Problem = baseAlone
	}
	return p
}

// provenBy returns what the run of an earlier head of the change answers for
// (-proven); nil where none is named. That every test ran at the commit and
// passed is the caller's word. Which files it ran them for is read here:
//
//   - the commit's own change, since its merge base with the trunk, touched
//     the file, and its own config ran every test for that
//     (testimpact.Config.EveryTest);
//   - the commit has the file with the content and the mode the tree under
//     test has, or neither has it.
//
// The head need not descend from the commit: a merge queue may squash the
// change into a new one. A commit this cannot be read of answers for nothing.
// It is never an error: the plan is as without it, and its notes say why.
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
	since, sinceErr := asked.changes(commit, head)
	files := then.EveryTest(own, &trees{git: asked, root: g.root, base: forks[0], head: commit, cfg: &then})
	for _, err := range []error{ownErr, sinceErr, asked.failed} {
		if err != nil {
			return unused("git gave no answer about the commit: " + firstLine(err))
		}
	}
	for _, c := range since {
		delete(files, c.Path)
	}
	return &testimpact.Proven{Commit: commit, Files: files}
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
