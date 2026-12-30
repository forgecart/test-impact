// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"cmp"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"
)

// The tests related to a change.
//
// A test that starts a whole program executes the start of every service in it,
// so a change of one line there picks the end-to-end tests of all of them. Such
// a plan is right, and long. Where a later run of the change has to run every
// picked test before it lands, as a merge queue does, an earlier one may be
// narrowed to the tests that the change is about: those of the services it
// touches, and those that something else than common code reaches.
//
// What a service is the config says (Config.Related): its name stands in the
// paths of its code and of its tests. A change touches the services of its files.
// A picked test stays in a narrowed plan where one of these holds:
//
//   - its package is of a service that the change touches;
//   - its package holds a test file that came, changed or went;
//   - its package is one that always runs (Related.Always), or one of which no
//     pattern of the config says whose it is;
//   - one of its reasons is not common: fewer than Related.Share percent of all
//     tests are picked for it. A reason counts by what it says to each of its tests
//     alike (reasonMarks.cause): the start of the packages of a program is worded
//     for each test binary, and is one cause;
//   - one of its reasons says that the test's own record does not tell what the test
//     does (reasonMarks.unsure): it is new, it failed or skipped itself, or its record
//     is not whole. However many such tests there are, nothing says that they run
//     nothing but common code;
//   - it stands for others as Seed's stand-in (Plan.SeedStandIns).
//
// So of each test left out the plan knows every reason, and each is one for which
// that share of all tests is picked too.
//
// In doubt a plan stays as it is, byte for byte, and Relate says why: where a
// changed file that reaches a test lies in the folder of a service without a test in
// the module, where no file that reaches a test is of a service, where a package that
// always runs is not there, where the picked tests take little time
// (Related.WholeUpTo), and where nothing but what always runs would stay. A plan of
// every test stays one.

// Related is what a config says of the services of the repository, by which
// Plan.Relate narrows a plan (testimpact plan -related).
type Related struct {
	// Sources are the patterns of the files of the services, and Tests those of the
	// folders of their test packages. Each holds ServiceName once, where the
	// service's name stands: "libs/{name}/", "db/{name}.sql", "e2e/{name}/". A name is
	// one element of a path or a part of one, as short as the pattern lets it be.
	Sources, Tests []string
	// Except are names that stand in the place of a service's name and are none:
	// code that the services share.
	Except []string
	// Services are the services that the patterns do not say all of, by name.
	Services map[string]Service
	// Always are the directories of the packages whose picked tests always run.
	Always []string
	// Share is for how many of all tests a reason has to be one to be common, in
	// percent, 1 to 100; 0 stands for NeutralCommonShare.
	Share int
	// WholeUpTo is the recorded time of the picked tests up to which a plan stays as
	// it is; 0 stands for NeutralWholeUpTo.
	WholeUpTo time.Duration
}

// ServiceName is what stands for the name of a service in a pattern of Related.
const ServiceName = "{name}"

// NeutralWholeUpTo is the recorded time of the picked tests up to which a plan is
// not narrowed, where the config says none.
const NeutralWholeUpTo = 100 * time.Minute

// Service is what the patterns of Related do not say of a service: more of its
// files (patterns of a Rule) and more folders of its test packages.
type Service struct {
	Sources, Tests []string
}

// RelatedLeft is what the narrowing of a plan to the tests related to its change
// left out of it (Plan.Related).
type RelatedLeft struct {
	// Services are the services the change touches. Sorted.
	Services []string `json:"services"`
	// Picked is how many tests the plan picked before, and PickedMillis their time
	// as recorded. A later run of the change has to run them all.
	Picked       int   `json:"picked"`
	PickedMillis int64 `json:"pickedMillis"`
	// Common are the reasons that the tests left out were picked for, the most
	// common first.
	Common []CommonReason `json:"common"`
	// LeftOut are the tests that were picked and are left out, each "<package>
	// <name>". Sorted. This run says nothing of them.
	LeftOut []string `json:"leftOut"`
}

// CommonReason is a reason for which a large part of the tests was picked.
type CommonReason struct {
	Reason string `json:"reason"`
	// Tests is how many tests were picked for it.
	Tests int `json:"tests"`
}

// Holds reports whether the test, "<package> <name>", is one of those left out;
// false for a nil left.
func (l *RelatedLeft) Holds(id string) bool { return l != nil && slices.Contains(l.LeftOut, id) }

// leftOf reports whether a failure is of a test left out, or of a package that
// failed as a whole and has one.
func (l *RelatedLeft) leftOf(f Failure) bool {
	if l == nil || f.Name != "" {
		return l.Holds(f.String())
	}
	return slices.ContainsFunc(l.LeftOut, func(id string) bool { return strings.HasPrefix(id, f.Package+" ") })
}

// reasonMarks are what a selection says of its reasons beside their words, by the
// reason.
type reasonMarks struct {
	// cause is what a reason says to every test that it reaches, where its words
	// differ from one test to another.
	cause map[string]string
	// unsure holds the reasons that say that the record of the test does not tell
	// what the test does.
	unsure map[string]bool
}

// causeOf returns what a reason counts by (Related.Share).
func (m *reasonMarks) causeOf(reason string) string { return cmp.Or(m.cause[reason], reason) }

// forCause notes that the cause of a reason is one for all the tests it reaches,
// and returns the reason.
func (s *selection) forCause(cause, reason string) string {
	if s.marks.cause == nil {
		s.marks.cause = map[string]string{}
	}
	s.marks.cause[reason] = cause
	return reason
}

// unsure notes that a reason says that the test's record does not tell what the
// test does, and returns the reason.
func (s *selection) unsure(reason string) string {
	if s.marks.unsure == nil {
		s.marks.unsure = map[string]bool{}
	}
	s.marks.unsure[reason] = true
	return reason
}

// Relate narrows a picked plan to the tests related to its change, the rule above,
// and says in Plan.Related what it left out. in is what the plan was selected
// from. Where the plan stays as it was, Relate returns why. The plan is one that
// Select or OnLevels returned: one read from a file holds no more than the first
// reason of each pick, and stays as it is.
func (p *Plan) Relate(in Input) (whole string) {
	if in.Config == nil || in.Config.Related == nil {
		return "the config has no section related, which says what a service is"
	}
	r := in.Config.Related
	switch {
	case p.Mode != ModePicked:
		return "the plan is " + p.Mode
	case p.marks == nil || slices.ContainsFunc(p.Picks, func(pick Pick) bool { return len(pick.All) != pick.More+1 }):
		return "the plan does not hold every reason of its picks"
	}
	served := r.served(in.Tests)
	if len(served) == 0 {
		return "no test of " + p.Module + " is of a service"
	}
	for _, dir := range r.Always {
		if strings.HasPrefix(dir+"/", p.Module+"/") && len(in.Tests[dir]) == 0 {
			return dir + " of related.always has no test"
		}
	}
	touched, testsOf, reaches := map[string]bool{}, map[string]bool{}, false
	for _, c := range in.Changes {
		names, unknown := r.servicesOf(c.Path, served)
		// No test is picked for a file that reaches none.
		reached := !slices.Contains(p.Unreached, c.Path)
		if unknown != "" && reached {
			return c.Path + " is of the service " + unknown + ", which has no test in " + p.Module + ": related.services says where its tests lie, and related.except that it is no service"
		}
		for _, name := range names {
			touched[name], reaches = true, reaches || reached
		}
		if packageTestFile(c.Path) {
			testsOf[path.Dir(c.Path)] = true
		}
	}
	least := cmp.Or(r.WholeUpTo, NeutralWholeUpTo)
	switch {
	case !reaches:
		return "no changed file that reaches a test is of a service"
	case p.PickedMillis <= least.Milliseconds():
		return fmt.Sprintf("its tests took %.0f s when they were recorded, no more than related.wholeUpTo (%.0f s)", float64(p.PickedMillis)/1000, least.Seconds())
	}

	// How many tests are picked for each cause.
	pickedFor := map[string]int{}
	causes := make([]map[string]bool, len(p.Picks))
	for i, pick := range p.Picks {
		causes[i] = map[string]bool{}
		for _, at := range pick.All {
			causes[i][p.marks.causeOf(p.PickReasons[at])] = true
		}
		for cause := range causes[i] {
			pickedFor[cause]++
		}
	}
	common := func(cause string) bool {
		return pickedFor[cause]*100 >= cmp.Or(r.Share, NeutralCommonShare)*p.Tests
	}
	stays := func(i int, pick Pick) bool {
		if testsOf[pick.Package] || slices.Contains(p.SeedStandIns, pick.Package+" "+pick.Name) {
			return true
		}
		if names, known := r.testedBy(pick.Package); !known || slices.ContainsFunc(names, func(name string) bool { return touched[name] }) {
			return true
		}
		for cause := range causes[i] {
			if !common(cause) {
				return true
			}
		}
		return slices.ContainsFunc(pick.All, func(at int) bool { return p.marks.unsure[p.PickReasons[at]] })
	}
	left := &RelatedLeft{Services: slices.Sorted(maps.Keys(touched)), Picked: len(p.Picks), PickedMillis: p.PickedMillis}
	var kept []Pick
	var millis int64
	related, of := false, map[string]bool{}
	for i, pick := range p.Picks {
		always := slices.Contains(r.Always, pick.Package)
		if stay := stays(i, pick); stay || always {
			kept, millis = append(kept, pick), millis+pick.Millis
			related = related || stay
			continue
		}
		left.LeftOut = append(left.LeftOut, pick.Package+" "+pick.Name)
		maps.Copy(of, causes[i])
	}
	switch {
	case len(left.LeftOut) == 0:
		return "each picked test is related to the change"
	case !related:
		return "no picked test is related to the change alone"
	}
	slices.Sort(left.LeftOut)
	for cause := range of {
		left.Common = append(left.Common, CommonReason{Reason: cause, Tests: pickedFor[cause]})
	}
	slices.SortFunc(left.Common, func(a, b CommonReason) int {
		return cmp.Or(cmp.Compare(b.Tests, a.Tests), cmp.Compare(a.Reason, b.Reason))
	})
	p.Picks, p.PickedMillis, p.Related = kept, millis, left
	return ""
}

// served returns the names of the services that a test of tests, by package
// directory, is of.
func (r *Related) served(tests map[string][]string) map[string]bool {
	served := map[string]bool{}
	for dir, names := range tests {
		if len(names) == 0 {
			continue
		}
		services, _ := r.testedBy(dir)
		for _, name := range services {
			served[name] = true
		}
	}
	return served
}

// testedBy returns the services that a test package is of, by its directory, and
// whether the config says whose it is: that it is of no service among it
// (Related.Except).
func (r *Related) testedBy(dir string) (names []string, known bool) {
	return r.named(dir+"/", r.Tests, func(s Service) []string { return s.Tests }, nil)
}

// servicesOf returns the services that a file is of, by the patterns of their code
// and of their tests, and by the services' own sources: the folder that a service
// has tests in beside its own (Service.Tests) is one of another service too, whose
// files these are. unknown is the name of one that is not served, "" for none:
// one that lies in a folder of its name, or that Related.Services names. A name that
// is no more than a part of a file's own name is one of a service only where that is
// served: many a file is called by another word there.
func (r *Related) servicesOf(file string, served map[string]bool) (names []string, unknown string) {
	found, _ := r.named(file, slices.Concat(r.Sources, r.Tests), func(s Service) []string { return s.Sources }, func(name string, folder bool) bool {
		if !served[name] && folder {
			unknown = cmp.Or(unknown, name)
		}
		return served[name]
	})
	return found, unknown
}

// named returns the names under which patterns and the services' own patterns take
// file, those of Related.Except left out and known set for them too. of returns a
// service's own patterns. takes, where it is not nil, is asked of each name, and of
// whether a folder has it or the config itself, and leaves out those it does not
// take.
func (r *Related) named(file string, patterns []string, of func(Service) []string, takes func(name string, folder bool) bool) (names []string, known bool) {
	add := func(name string, folder bool) {
		known = true
		if !slices.Contains(r.Except, name) && !slices.Contains(names, name) && (takes == nil || takes(name, folder)) {
			names = append(names, name)
		}
	}
	for _, pattern := range patterns {
		if name, folder, ok := serviceIn(pattern, file); ok {
			add(name, folder)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(r.Services)) {
		if anyMatches(of(r.Services[name]), file) {
			add(name, true)
		}
	}
	return names, known
}

// serviceIn returns the name that stands at ServiceName where pattern takes file,
// and whether it is, or is a part of, the name of a folder. The rest of the pattern
// is the end of a file's path, a folder with its closing slash, or the start of the
// rest with a closing "*". The name is as short as that lets it be, and never empty.
func serviceIn(pattern, file string) (name string, folder, ok bool) {
	before, after, _ := strings.Cut(pattern, ServiceName)
	rest, under := strings.CutPrefix(file, before)
	if !under {
		return "", false, false
	}
	for at := 1; at <= len(rest) && rest[at-1] != '/'; at++ {
		switch start, open := strings.CutSuffix(after, "*"); {
		case rest[at:] == after,
			strings.HasSuffix(after, "/") && strings.HasPrefix(rest[at:], after),
			open && strings.HasPrefix(rest[at:], start):
			return rest[:at], strings.Contains(after, "/"), true
		}
	}
	return "", false, false
}

// relatedShown is how many of the common reasons the log names.
const relatedShown = 5

// printRelated writes what a narrowed plan left out, and to whom.
func (p Plan) printRelated(line func(format string, args ...any)) {
	left := p.Related
	if left == nil {
		return
	}
	line("%s", p.RelatedSays())
	byPackage := map[string]int{}
	for _, id := range left.LeftOut {
		pkg, _, _ := strings.Cut(id, " ")
		byPackage[pkg]++
	}
	of := make([]string, 0, len(byPackage))
	for _, pkg := range slices.Sorted(maps.Keys(byPackage)) {
		of = append(of, fmt.Sprintf("%s %d", pkg, byPackage[pkg]))
	}
	line("testimpact: %s: related: left out by package: %s", p.Module, strings.Join(of, ", "))
	for _, c := range left.Common[:min(len(left.Common), relatedShown)] {
		line("testimpact: %s: related: a common reason, of %d tests: %s", p.Module, c.Tests, c.Reason)
	}
	if more := len(left.Common) - relatedShown; more > 0 {
		line("testimpact: %s: related: %d more common reasons are in the plan", p.Module, more)
	}
}

// RelatedSays says in one line that the plan is narrowed to the tests related to its
// change, and how far; "" where it is not.
func (p Plan) RelatedSays() string {
	left := p.Related
	if left == nil {
		return ""
	}
	return fmt.Sprintf("testimpact: %s: the plan is narrowed to the tests related to the change, which touches %s: %d of the %d picked tests run (%.0f s of %.0f s as recorded), and %d are left to a later run of the change",
		p.Module, strings.Join(left.Services, ", "), len(p.Picks), left.Picked, float64(p.PickedMillis)/1000, float64(left.PickedMillis)/1000, len(left.LeftOut))
}
