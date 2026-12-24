// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import "strings"

// Proven is another run of the change that answers for files of it, as the
// caller says: that of an earlier commit that was tested in full and was green
// (testimpact plan -proven), or one to come (Later, plan -full-later). A rule
// of every test marked Once says nothing of a file that the run answers for.
type Proven struct {
	// Commit is the earlier commit; "" for a run to come.
	Commit string
	// Files are the files the earlier commit's run answers for: its own change
	// touched each, and for that its own config ran every test
	// (Config.EveryTest). The tree under test holds these, and every other file
	// of that own change, as the commit has them.
	Files map[string]bool
	// Later says that the run is to come: the change cannot land without it,
	// and a rule marked Once runs every test there. So it answers for every
	// file, whatever the file holds.
	Later bool
	// Problem says why the run answers for no file; "" where it may.
	Problem string
}

// answers reports whether the run answers for a file.
func (p *Proven) answers(file string) bool {
	return p != nil && p.Problem == "" && (p.Later || p.Files[file])
}

// provenNote and laterNote start every note of Proven.Notes, which the log of
// a plan of every test shows too (Plan.Print).
const (
	provenNote = "-proven "
	laterNote  = "-full-later"
)

// Notes words, for a plan and for the log, why the run is not used, or that
// it answers for each of the files (Config.Spared).
func (p *Proven) Notes(files ...string) []string {
	if p == nil {
		return nil
	}
	run, answers := provenNote+p.Commit, " changed, but every test ran and passed at that commit with the file as it is now, which is enough for it (once): it is judged as any other file"
	if p.Later {
		run, answers = laterNote, " changed: a later run of this change runs every test for it before it lands (once), so it is judged as any other file here"
	}
	if p.Problem != "" {
		return []string{run + " is not used: " + p.Problem}
	}
	var notes []string
	for _, file := range files {
		notes = append(notes, run+": "+file+answers)
	}
	return notes
}

// ofAnotherRun reports whether a note of a plan is one of Proven.Notes.
func ofAnotherRun(note string) bool {
	return strings.HasPrefix(note, provenNote) || strings.HasPrefix(note, laterNote)
}

// Spared reports whether a rule of every test would take a changed file in
// a plan of the change, and none does for the run p speaks of: it answers for
// the file, and every such rule is marked Once. The built-in rules of a
// module's go.mod and go.sum are left out: Input.BuildList answers for those.
// That a tool takes the file before every rule is not asked here.
func (c *Config) Spared(p *Proven, file string) bool {
	return p.answers(file) && c.onlyOnce(file)
}

// onlyOnce reports whether the config says of a file that it decides merely
// how the tests run: a rule of every test takes it, and each that does is
// marked Once. As in Spared, the built-in rules of a module's go.mod and go.sum
// are left out.
func (c *Config) onlyOnce(file string) bool {
	_, taken := c.fullRuleBut(file, true, true, false)
	_, still := c.fullRuleBut(file, true, true, true)
	return taken && !still
}

// everyTest returns the rule of every test that takes a changed file. None
// takes a Go file whose comments alone changed (commentsOnly), one marked
// GateOnly none where every test runs beside the recording (Input.RunsRest),
// and one marked Once none that another run of the change answers for
// (Input.Proven): the plan notes a file that no rule takes for either.
func (s *selection) everyTest(c Change, butModuleFiles bool) (Rule, bool) {
	rule, ok := s.in.Config.fullRuleBut(c.Path, butModuleFiles, s.in.Blocks, false)
	if ok && s.marksAsBefore(c.Path, keep(s, s.read.grew, c.Path, func() bool { return s.onlyGrew(c) })) {
		// Nor does one take a file of the task runner whose inputs only grew.
		return Rule{}, false
	}
	if !ok || s.commentsOnly(c) {
		return Rule{}, false
	}
	if s.in.RunsRest && s.in.Config.gateAlone(c.Path, butModuleFiles) {
		s.notes = append(s.notes, c.Path+" changed, which the gate alone reads (gateOnly): it asks for no recording of every test, and is judged as any other file")
		return Rule{}, false
	}
	if s.in.Proven.answers(c.Path) {
		if rule, ok = s.in.Config.fullRuleBut(c.Path, butModuleFiles, s.in.Blocks, true); !ok {
			s.notes = append(s.notes, s.in.Proven.Notes(c.Path)...)
		}
	}
	return rule, ok
}

// EveryTest returns those of the changed files that alone make a plan of the
// change by this config one of every test, whatever the map holds: a rule of
// every test takes the file, and no tool does, which is read before it
// (Tooling). The built-in rules of a module's go.mod and go.sum do not count,
// for the versions of the two trees may answer for these. changes are all of
// the change, for a file may count for what else changed (onlyGrew); src reads
// the trees they lie between.
func (c *Config) EveryTest(changes []Change, src Source) map[string]bool {
	s := &selection{in: Input{Config: c, Source: src, Changes: changes, Blocks: true}, read: &reading{grew: map[string]kept[bool]{}}}
	files := map[string]bool{}
	for _, change := range changes {
		if _, tool := c.toolOf(change.Path); tool {
			continue
		}
		if _, every := s.everyTest(change, true); every {
			files[change.Path] = true
		}
	}
	return files
}
