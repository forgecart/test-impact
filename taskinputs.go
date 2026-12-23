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
func (s *selection) onlyGrew(c Change) bool {
	cfg, now := s.in.Config, s.in.Source.New
	isProject := func(file string) bool { return cfg.IsProjectFile(file) && !inTestdata(file) }
	projects, packages := []string{c.Path}, []string{path.Join(path.Dir(c.Path), "package.json")}
	if cfg.Nx != nil && c.Path == workspaceFile {
		var files []string
		lister, ok := s.in.Source.(ListSource)
		if ok {
			files, ok = lister.List()
		}
		if !ok {
			return false
		}
		for _, file := range files {
			if isProject(file) {
				projects = append(projects, file)
			} else if path.Base(file) == "package.json" && !inTestdata(file) {
				packages = append(packages, file)
			}
		}
	} else if !isProject(c.Path) {
		return false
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
		return !slices.ContainsFunc(projects, func(project string) bool { return !grew(older, now, project) })
	})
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
// list: a pattern of files under a root, one that leaves files out ("!"), and
// a variable or a command whose value counts.
var plainInput = regexp.MustCompile(`^(?:"(!?)(\{(?:project|workspace)Root\}/)|\{"(?:env|runtime)":"[^"]*"\}$)`)

// grew reports whether nx.json and a project's file say the same in two trees
// but for lists of inputs that take all they took. Such a list lost no entry
// but a pattern that leaves files out, beside one that takes some. It gained
// patterns that take files, variables, and commands that another list ran, for
// what else a new one does is not known. An entry of another kind neither came
// nor went: with the first externalDependencies, say, the packages it names
// count in the place of every one.
func grew(older, now func(file string) []byte, project string) bool {
	runs, was, ok := readInputs(older, project)
	same, is, read := readInputs(now, project)
	if !ok || !read || !maps.Equal(runs, same) {
		return false
	}
	ran := map[string]bool{}
	for _, list := range was {
		maps.Copy(ran, list)
	}
	for at, list := range was {
		text := "\n" + strings.Join(slices.Collect(maps.Keys(list)), "\n")
		had := func(start string) bool { return strings.Contains(text, "\n\""+start) }
		for entry := range list {
			kind := plainInput.FindStringSubmatch(entry)
			if !is[at][entry] && (kind == nil || kind[1] == "" || !had(kind[2])) {
				return false
			}
		}
		for entry := range is[at] {
			// A list that only leaves files of a root out takes every other
			// one of it, and with a first pattern those of the pattern alone.
			kind := plainInput.FindStringSubmatch(entry)
			if !list[entry] && (kind == nil || kind[1] == "!" || !had(kind[2]) && had("!"+kind[2]) || strings.HasPrefix(entry, `{"runtime"`) && !ran[entry]) {
				return false
			}
		}
	}
	return true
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

// takes adds to all what a list of inputs takes: the text of each entry and,
// in the place of a set's name, what the set takes. It returns false for a
// name that is open, that of a set that leads back to itself or "...", which
// stands for a list from elsewhere, and for an object that names a set or
// files.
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
