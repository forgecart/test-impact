// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

// Proven is an earlier commit of the change that was tested in full and was
// green, as the caller says (testimpact plan -proven). A rule of every test
// marked Once says nothing of a file that the run of that commit answers for.
type Proven struct {
	// Commit is the commit.
	Commit string
	// Files are the files its run answers for: its own change touched each,
	// and for that its own config ran every test (Config.EveryTest). The tree
	// under test holds these, and every other file of that own change, as the
	// commit has them.
	Files map[string]bool
	// Problem says why the run answers for no file; "" where it may.
	Problem string
}

// answers reports whether the run of the commit answers for a file.
func (p *Proven) answers(file string) bool { return p != nil && p.Files[file] }

// provenNote starts every note of Proven.Notes, which the log of a plan of
// every test shows too (Plan.Print).
const provenNote = "-proven "

// Notes words, for a plan and for the log, why the commit is not used, or
// that its run answers for each of the files (Config.Spared).
func (p *Proven) Notes(files ...string) []string {
	if p == nil {
		return nil
	}
	if p.Problem != "" {
		return []string{provenNote + p.Commit + " is not used: " + p.Problem}
	}
	var notes []string
	for _, file := range files {
		notes = append(notes, provenNote+p.Commit+": "+file+" changed, but every test ran and passed at that commit with the file as it is now, which is enough for it (once): it is judged as any other file")
	}
	return notes
}

// Spared reports whether a rule of every test would take a changed file in
// a plan of the change, and none does for the run p speaks of: it answers for
// the file, and every such rule is marked Once. The built-in rules of a
// module's go.mod and go.sum are left out: Input.BuildList answers for those.
func (c *Config) Spared(p *Proven, file string) bool {
	if !p.answers(file) {
		return false
	}
	_, taken := c.fullRuleBut(file, true, true, false)
	_, still := c.fullRuleBut(file, true, true, true)
	return taken && !still
}

// everyTest returns the rule of every test that takes a changed file. None
// takes a Go file whose comments alone changed (commentsOnly), and one
// marked Once none that an earlier run of every test answers for
// (Input.Proven): the plan notes a file that no rule takes for that.
func (s *selection) everyTest(c Change, butModuleFiles bool) (Rule, bool) {
	rule, ok := s.in.Config.fullRuleBut(c.Path, butModuleFiles, s.in.Blocks, false)
	if !ok || s.commentsOnly(c) {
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
// for the versions of the two trees may answer for these. src reads the
// trees the changes lie between.
func (c *Config) EveryTest(changes []Change, src Source) map[string]bool {
	s := &selection{in: Input{Config: c, Source: src, Blocks: true}}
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
