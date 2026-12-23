// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"encoding/json"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
)

// workspaceFile is the task runner's own file, at the workspace's root: the
// config names the project files alone (Config.Nx).
const workspaceFile = "nx.json"

// taskFile reports whether a file is one of the task runner's: nx.json, or a
// project file that is no test data.
func (s *selection) taskFile(file string) bool {
	cfg := s.in.Config
	return cfg.Nx != nil && file == workspaceFile || cfg.IsProjectFile(file) && !inTestdata(file)
}

// marksAsBefore notes whether a changed file of the task runner runs no test
// by itself, for the targets run as before (asBefore), and returns the same.
func (s *selection) marksAsBefore(file string, same bool) bool {
	if s.asBefore == nil {
		s.asBefore = map[string]bool{}
	}
	s.asBefore[file] = same
	return same
}

// onlyGrew reports whether a changed file of the task runner, nx.json or a
// project file, differs in comments and in inputs that only grew (grew). A
// rule of every test names such a file for how every target runs, or for what
// one of them leaves, as generated code: the inputs of each target count
// here, those of test and lint too.
//
// By its inputs the runner knows that a result it holds is of the same
// files. With more of them it takes a result again less often, and a target
// that runs, runs the same. With fewer it may take an old one for a file that
// changed, which no record of a test shows.
//
// But a target may read a file that no list names yet, as one that reads each
// file of a folder does. A change that names the file and brings or edits it
// too changes what the target leaves, and no record shows that either. So
// nothing that came to a list may be of the rest of the change (touched).
func (s *selection) onlyGrew(c Change) bool {
	if !s.taskFile(c.Path) {
		return false
	}
	now := s.in.Source.New
	projects, packages := []string{c.Path}, []string{path.Join(path.Dir(c.Path), "package.json")}
	if c.Path == workspaceFile {
		var files []string
		lister, ok := s.in.Source.(ListSource)
		if ok {
			files, ok = lister.List()
		}
		if !ok {
			return false
		}
		for _, file := range files {
			if file != workspaceFile && s.taskFile(file) {
				projects = append(projects, file)
			}
			// A package.json may be the project's file too (Nx.ProjectFile).
			if path.Base(file) == "package.json" && !inTestdata(file) {
				packages = append(packages, file)
			}
		}
	}
	if slices.ContainsFunc(packages, func(file string) bool { return ownLists(now(file)) }) {
		return false
	}
	return s.fromBoth(c, func(before func(file string) []byte) bool {
		older := func(file string) []byte {
			if file == c.Path || file == workspaceFile {
				return before(file)
			}
			return now(file)
		}
		came := map[arrival]bool{}
		return !slices.ContainsFunc(projects, func(project string) bool { return !grew(older, now, project, came) }) && !s.touched(c, came, before)
	})
}

// toldSince picks for a changed file of the task runner that runs no test by
// itself (asBefore) the tests that opened another file that a landing changed
// since the map's commit. A file may name others, as nx.json lists projects:
// a test that goes by it, its own code as it was, may open the changed one now.
func (s *selection) toldSince(c Change) bool {
	reached := false
	for _, landed := range s.in.Since {
		if landed.Path == c.Path {
			continue
		}
		for _, at := range s.ix.readers[landed.Path] {
			reached = s.pick(at, s.ix.opened(at, landed.Path)+", which changed since the map's commit, and may open "+c.Path+" by it now, which the change touches") || reached
		}
	}
	return reached
}

// ownLists reports whether a package.json gives its project sets or targets
// ("nx") beside those of a project file, or may: no list of it is read here.
func ownLists(src []byte) bool {
	var file struct {
		Nx struct{ NamedInputs, Targets any }
	}
	return src != nil && json.Unmarshal(src, &file) != nil || file.Nx.NamedInputs != nil || file.Nx.Targets != nil
}

// plainInput is the text of an entry of which it is known what it does to its
// list: a pattern of files under a root, one that leaves files out ("!"), a
// variable, and the version of the Go release. That one builds every test, so
// what decides it is for a rule of every test to name. What another command
// answers, any file of the change may decide.
var plainInput = regexp.MustCompile(`^(?:"(!?)(\{(?:project|workspace)Root\}/)(.*)"|\{"(?:env":"(\w+)|runtime":"go version)"\})$`)

// grew reports whether nx.json and a project's file say the same in two trees
// but for lists of inputs that take all they took, and adds what came to one
// to came. Such a list lost no entry but a pattern that leaves files out,
// beside one that takes some. It gained patterns that take files, variables
// and the Go version. An entry of another kind neither came nor went: with the
// first externalDependencies, say, the packages it names count in the place of
// every one.
func grew(older, now func(file string) []byte, project string, came map[arrival]bool) bool {
	runs, was, ok := readInputs(older, project)
	same, is, read := readInputs(now, project)
	if !ok || !read || !maps.Equal(runs, same) {
		return false
	}
	for at, list := range was {
		text := "\n" + strings.Join(slices.Collect(maps.Keys(list)), "\n")
		had := func(start string) bool { return strings.Contains(text, "\n\""+start) }
		for entry := range list {
			if is[at][entry] {
				continue
			}
			kind := plainInput.FindStringSubmatch(entry)
			if kind == nil || kind[1] == "" || !had(kind[2]) {
				return false
			}
			came[arrivalOf(kind, project)] = true
		}
		for entry := range is[at] {
			if list[entry] {
				continue
			}
			// A list that only leaves files of a root out takes every other
			// one of it, and with a first pattern those of the pattern alone.
			kind := plainInput.FindStringSubmatch(entry)
			if kind == nil || kind[1] == "!" || !had(kind[2]) && had("!"+kind[2]) {
				return false
			}
			came[arrivalOf(kind, project)] = true
		}
	}
	return true
}

// arrival is what came to a list of inputs: the files of a pattern, given
// from the workspace's root, or the value of a variable.
type arrival struct{ pattern, variable string }

// arrivalOf returns what an entry of a list, read as plainInput, is of, in the
// lists as a project's file has them. Those of nx.json are of every project,
// also of one without a file: its directory may be any.
func arrivalOf(kind []string, project string) arrival {
	root, glob := ".", kind[3]
	switch {
	case kind[2] == "":
		return arrival{variable: kind[4]}
	case kind[2] == "{projectRoot}/" && project == workspaceFile:
		root = "**"
	case kind[2] == "{projectRoot}/":
		root = path.Dir(project)
	}
	if !strings.ContainsAny(glob, "*?") || strings.HasSuffix(glob, "/") {
		// The name of a file, or of a directory with all that is in it.
		glob += "/**"
	}
	return arrival{pattern: root + "/" + glob}
}

// touched reports whether another file of the change c is of may change what
// came to a list: it lies under the pattern, or it names the variable and may
// set it. A test file sets none, for the go command builds it into its own
// package's test binary alone. Nor does a file of the task runner: what it
// sets for a target is no input, so it counts by itself.
func (s *selection) touched(c Change, came map[arrival]bool, before func(file string) []byte) bool {
	for a := range came {
		touches := func(file string) bool { return mayTake(strings.Split(a.pattern, "/"), strings.Split(file, "/")) }
		if a.variable != "" {
			names := regexp.MustCompile(`\b` + a.variable + `\b`)
			touches = func(file string) bool {
				return !packageTestFile(file) && !s.taskFile(file) && (names.Match(before(file)) || names.Match(s.in.Source.New(file)))
			}
		}
		if slices.ContainsFunc(s.in.Changes, func(other Change) bool { return other.Path != c.Path && touches(other.Path) }) {
			return true
		}
	}
	return false
}

// mayTake reports whether a pattern of inputs may take a file, both cut at
// each "/". The runner knows more signs than "*" and "?": from a part that
// holds another on, the pattern may take any file.
func mayTake(pattern, file []string) bool {
	switch {
	case len(pattern) == 0:
		return len(file) == 0
	case pattern[0] == "" || pattern[0] == ".":
		return mayTake(pattern[1:], file)
	case pattern[0] == ".." || strings.ContainsAny(pattern[0], `[{(\`):
		return true
	case pattern[0] == "**":
		return mayTake(pattern[1:], file) || len(file) > 0 && mayTake(pattern, file[1:])
	case len(file) == 0:
		return false
	}
	takes, _ := path.Match(pattern[0], file[0])
	return takes && mayTake(pattern[1:], file[1:])
}

// readInputs reads nx.json and a project's file: what they say beside their
// inputs (fileRuns), the names of the sets among it, and what each list of
// inputs takes, a target's, a default's or a set's, by where it stands. A set
// of the project stands over the one of its name in nx.json, in the lists of
// nx.json too. It returns false for files that cannot be compared.
func readInputs(read func(file string) []byte, project string) (runs map[[4]string]string, lists map[[4]string]map[string]bool, ok bool) {
	runs, lists = map[[4]string]string{}, map[[4]string]map[string]bool{}
	sets, all := map[string][]any{}, map[[4]string][]any{}
	for _, file := range slices.Compact([]string{workspaceFile, project}) {
		under := "targets"
		if file == workspaceFile {
			under = "targetDefaults"
		}
		said, ok := fileRuns(read(file), under)
		if !ok {
			return nil, nil, false
		}
		for at, text := range said {
			place := [4]string{file, at[0], at[1], at[2]}
			switch {
			case at == [3]string{"project", "extends"}:
				// Another file says what nx.json does not.
				return nil, nil, false
			case at == [3]string{"project", "namedInputs"}:
				if json.Unmarshal([]byte(text), &sets) != nil || sets == nil {
					return nil, nil, false
				}
			case at[2] == "inputs":
				var list []any
				if json.Unmarshal([]byte(text), &list) != nil || list == nil {
					return nil, nil, false
				}
				all[place] = list
			default:
				runs[place] = text
			}
		}
	}
	for name, list := range sets {
		all[[4]string{"set", name}] = list
	}
	for at, list := range all {
		runs[at], lists[at] = "", map[string]bool{}
		if !takes(list, sets, lists[at], "...") {
			return nil, nil, false
		}
	}
	return runs, lists, true
}

// otherwise finds a pattern of files that does not do to its list what its
// first character says. Nx asks all patterns under a root as one set of globs:
// a "!" further in, as in "!(vendor)", leaves files out for the others too. A
// "!" before a group at the root is the group's: "!{workspaceRoot}/(a|b)/**"
// takes every other folder. And Nx before 24 drops a pattern with a group whose
// first part ends in "?", "+" or "@": a list of such ones takes every file.
var otherwise = regexp.MustCompile(`(?s)^.+!|^!.*\}/\(|[?+@](?:/|$)`)

// takes adds to all what a list of inputs takes: the text of each entry and,
// in the place of a set's name, what the set takes. It returns false for a
// name that is open, that of a set that leads back to itself or "...", which
// stands for a list from elsewhere, for an object that names a set or files,
// and for a pattern that is read otherwise.
func takes(list []any, sets map[string][]any, all map[string]bool, open ...string) bool {
	for _, entry := range list {
		switch entry := entry.(type) {
		case string:
			if slices.Contains(open, entry) {
				return false
			}
			if set, named := sets[entry]; named {
				if !takes(set, sets, all, append(open, entry)...) {
					return false
				}
				continue
			}
			if otherwise.MatchString(entry) {
				return false
			}
		case map[string]any:
			if entry["input"] != nil || entry["fileset"] != nil {
				return false
			}
		}
		text, _ := json.Marshal(entry)
		all[string(text)] = true
	}
	return true
}
