// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"path"
	"slices"
	"strings"
)

// A changed file, and the tests that a recording handed it because another test
// opened it while they ran.
//
// No notice of an opened file names the process that opened it. So a recording
// that runs tests side by side hands each of them all that any of them opened
// meanwhile (Test.ReadBeside), and what a test was seen to do only grows: with
// every recording the map says of more tests of a package that they may have
// opened what one of them opens. A change to a file that a single test reads, as
// the settings of a linter, would run them all.
//
// Two witnesses can speak against that, and neither hangs on the other:
//
//   - a recording: it ran the test whole, nobody opened the file meanwhile, and
//     another test of the package opened it in the same recording (Test.Handed,
//     handedReads);
//   - the code of the test, as it is now: it comes to nothing that may open the
//     file (mayOpen).
//
// Only where both do is the test left out. A recording alone is not enough, for a
// test may open a file in one run and not in another: by what a cache holds that
// another test has filled, by which of two goroutines comes first, by a number that
// it draws. Nor is the code alone, for not every way to a file shows in it.
//
// The code of a test is all that it comes to by name, whichever branch a recording saw
// it take (comesBy). One thing alone is left out of that: a method that only its type
// leads to, whose name nothing that the test comes to selects. Code outside the
// workspace may call such a one, as it does String or ServeHTTP, and for that the map is
// asked. The method counts where the test executed it, where some test executes it in one
// run and not in another (Map.Sometimes), where the test executed a function of its
// package that is gone (Test.Lost), and where code names the type that came since the
// map's commit, for of that no record knows.
//
// The code may open the file by a way of inputuse.go (to ask who may run a file counts
// here like to ask how large it is), or by one of two more, where it opens a file by its
// name:
//
//   - a file that the test opened, and that it was not merely handed, holds the
//     name;
//   - it names a folder that the processes of several tests share (sharedPlaces),
//     in which another may have left what it made of the file.
//
// So is judged a change to what a file holds, and nothing else. A test that only
// asks whether a file is there leaves no notice: one that came or went, since the
// map's commit or since the change's base, picks every test that the map says opened
// it. So does one that a symbolic link of the tree leads to, for the code may open it
// by another name. A test that asks how large a file is, or who may run it, leaves no
// notice either: for that its code alone speaks.
//
// The records hold this to account. Of each package some test that was not merely
// handed the file has to come to such a way, for one of these opened it, and so does
// every test that opened the file itself. Where none does, or one does not,
// something opens the file that no text shows, and the tests run as before.
//
// What is missed is a test that opens the file in some runs alone, or asks no more than
// how large it is, by a way that none of this shows: it takes the name from the
// environment, say (inputuse.go names the others).

// LinkSource is a Source that also says which files of the tree under test are
// symbolic links. Without it a file may have a name that nobody knows of, and every
// test that was handed a changed file runs.
type LinkSource interface {
	Source
	// Links returns the file or the folder that each of them leads to, both by their
	// paths from the root; ok is false where they could not be listed.
	Links() (to map[string]string, ok bool)
}

// sharedPlaces are the functions of the package os that name a folder that the
// processes of several tests share, and sharedFolders such folders by name.
var (
	sharedPlaces  = []string{"TempDir", "UserCacheDir", "UserConfigDir", "UserHomeDir"}
	sharedFolders = []string{"/tmp", "/var/tmp", "/dev/shm"}
)

// isHanded reports whether the recorded test at place at was only handed the file
// (Test.Handed).
func (s *selection) isHanded(at int, file string) bool {
	_, found := slices.BinarySearch(s.in.Map.Tests[at].Handed, file)
	return found
}

// openHanded says of each test that was only handed a changed file whether it may
// open it all the same: by its code, or because the records do not bear the code out. It
// holds no test where more changed than what the file holds.
func (s *selection) openHanded(c Change) map[int]bool {
	if _, ok := s.in.Source.(BaseSource); c.Status != 'M' || !ok && len(s.in.Since) > 0 {
		// Without the change's base nothing says whether that has the file.
		return nil
	}
	return once(s, "handed", c, func() map[int]bool {
		var handed, others []int
		for _, at := range s.ix.readers[c.Path] {
			switch {
			case !s.held[at]:
			case s.isHanded(at, c.Path):
				handed = append(handed, at)
			default:
				others = append(others, at)
			}
		}
		may := map[int]bool{}
		for _, at := range handed {
			may[at] = true
		}
		if len(handed) == 0 || s.linked(c.Path) {
			return may
		}
		o := s.handedCode()
		if o.problem != "" {
			return may
		}
		units := o.opens(c.Path)
		// shown are the packages of which another test comes to a way to the file.
		shown := map[string]bool{}
		for _, at := range others {
			dir, own := s.in.Map.Tests[at].Package, s.opened(at, c.Path)
			switch {
			case shown[dir] && !own:
			case s.mayOpen(o, units, c.Path, at):
				shown[dir] = true
			case own:
				return may
			}
		}
		for _, at := range handed {
			may[at] = !shown[s.in.Map.Tests[at].Package] || s.mayOpen(o, units, c.Path, at)
		}
		return may
	})
}

// linked reports whether a symbolic link of the tree under test may lead to the file.
func (s *selection) linked(file string) bool {
	source, ok := s.in.Source.(LinkSource)
	if !ok {
		return true
	}
	links, ok := source.Links()
	for _, to := range links {
		ok = ok && to != "." && file != to && !strings.HasPrefix(file, to+"/")
	}
	return !ok
}

// handedCode returns the code of the tests of every package of which a test may have
// opened a file that differs and that some test was handed: read once, for all of these.
func (s *selection) handedCode() *openers {
	if s.read.handed != nil {
		return s.read.handed
	}
	of := map[string]bool{}
	for _, c := range slices.Concat(s.in.Changes, s.in.Since) {
		readers := s.ix.readers[c.Path]
		if !slices.ContainsFunc(readers, func(at int) bool { return s.isHanded(at, c.Path) }) {
			continue
		}
		for _, at := range readers {
			if s.held[at] {
				of[s.in.Map.Tests[at].Package] = true
			}
		}
	}
	s.read.handed = s.openersOf(sortedKeys(of))
	return s.read.handed
}

// mayOpen reports whether the code of the recorded test at place at may open the file,
// of which units are the declarations that may.
func (s *selection) mayOpen(o *openers, units *openUnits, file string, at int) bool {
	t := s.in.Map.Tests[at]
	if _, ok := o.ix.roots(t.Package, t.Name); !ok || o.ix.unreadIn(t.Package) != "" {
		return true
	}
	by := &units.here
	if o.moves(t.Package) {
		by = &units.moved
	}
	comes := s.comesBy(o, at)
	come := func(units []*codeUnit) int {
		return slices.IndexFunc(units, func(u *codeUnit) bool { return comes[u.id] })
	}
	to := func(way int) *codeUnit {
		for u := range by[way] {
			if !comes[u.id] {
				continue
			}
			// The text of a file tells the name to who opened it; "" is one that the
			// binary holds.
			if way != wayTells || slices.ContainsFunc(units.tellers[u], func(by string) bool { return by == "" || slices.Contains(t.Read, by) }) {
				return u
			}
		}
		if i := come(o.modes); way == wayOpens && i >= 0 {
			// Who may run a file changes with it as what it holds does.
			return o.modes[i]
		}
		return nil
	}
	if by.why("", to) != "" {
		return true
	}
	return to(wayOpens) != nil && (come(o.shares) >= 0 ||
		slices.ContainsFunc(t.Read, func(other string) bool {
			return other != file && !s.isHanded(at, other) && strings.Contains(o.textOf(other), path.Base(file))
		}))
}

// comesBy returns, by the place of each declaration, whether the recorded test at place
// at comes to it.
func (s *selection) comesBy(o *openers, at int) []bool {
	if comes, ok := o.comes[at]; ok {
		return comes
	}
	if o.places == nil {
		o.places = make([]int, len(o.ix.units))
		for i, u := range o.ix.units {
			o.places[i] = -1
			if f, known := s.ix.place[FuncKey(u.file, u.name)]; known && u.kind == unitFunc {
				o.places[i] = f
			}
		}
	}
	t := s.in.Map.Tests[at]
	ran := make([]bool, len(s.in.Map.Funcs))
	for _, f := range t.Executed {
		ran[f] = true
	}
	// whole are the declarations of which every method of a type that they name counts.
	comes, whole, linked := make([]bool, len(o.ix.units)), make([]bool, len(o.ix.units)), o.ix.link(t.Package)
	var queue []*codeUnit
	add := func(u *codeUnit, all bool) {
		if !linked[u.dir] || u.test && u.dir != t.Package || comes[u.id] && (whole[u.id] || !all) {
			return
		}
		comes[u.id], whole[u.id] = true, all || o.anew(u)
		queue = append(queue, u)
	}
	roots, _ := o.ix.roots(t.Package, t.Name)
	for _, u := range roots {
		add(u, false)
	}
	for i, u := range o.ix.units {
		if f := o.places[i]; f >= 0 && ran[f] {
			add(u, false)
		}
	}
	// selected are the names that something it comes to selects of a value, and waiting the
	// methods, by name, to which no more than a type has led.
	selected, waiting := map[string]bool{}, map[string][]*codeUnit{}
	for i := 0; i < len(queue); i++ {
		u := queue[i]
		for _, m := range u.mentions {
			if !selected[m.name] {
				selected[m.name] = true
				for _, v := range waiting[m.name] {
					add(v, false)
				}
			}
		}
		for _, v := range u.next {
			_, name, _ := strings.Cut(v.name, ".")
			// Which function it executes in the place of a lost one is not known.
			if f := o.places[v.id]; u.kind != unitType || f < 0 || s.ix.sometimes[f] || whole[u.id] || selected[name] || slices.Contains(t.Lost, v.dir) {
				add(v, whole[u.id])
			} else {
				waiting[name] = append(waiting[name], v)
			}
		}
	}
	// What start code names it may only put away: of it counts what runs.
	for _, u := range o.atStart(t.Package) {
		comes[u.id] = true
	}
	o.comes[at] = comes
	return comes
}
