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
)

// provenFlag adds -proven to the flags of a subcommand that judges a change
// from its base.
func provenFlag(flags *flag.FlagSet) *string {
	return flags.String("proven", "", "with -base: an earlier head of the same change that was tested in full and was green. A fullRun rule marked once, as the built-in rule of the config's own file is, then does not count for a file that is in this commit as it is now, that the commit's own change touched (since its merge base with -trunk, by default -base), and for which the commit's own config ran every test. A commit that cannot be read is not used, and a note says why")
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
		return unused("it is read with -base alone, for the plan of a change")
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

// after judges the jobs after the run of an earlier head of the change, and
// returns the log's notes on it. A file that run answers for keeps no job for
// a rule of every test (jobInput, buildList).
func (r *reach) after(p *testimpact.Proven) []string {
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
	return p.Notes(spared...)
}
