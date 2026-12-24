// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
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
// nothing that came to a list may be of the rest of the change (touched), or
// be what git does not name (unseen).
//
// And a target may write what the changed file itself says into what it leaves
// (retold). Any target of the workspace may, so every list has to be read, for
// the file of one project too.
func (s *selection) onlyGrew(c Change) bool {
	lister, ok := s.in.Source.(ListSource)
	if !ok || !s.taskFile(c.Path) {
		return false
	}
	files, ok := lister.List()
	if !ok {
		return false
	}
	now, projects := s.in.Source.New, []string{workspaceFile, c.Path}
	for _, file := range files {
		if inTestdata(file) {
			continue
		}
		// A package.json may be the project's file too (Nx.ProjectFile).
		if path.Base(file) == "package.json" && ownLists(now(file)) {
			return false
		}
		if s.in.Config.IsProjectFile(file) {
			projects = append(projects, file)
		}
	}
	is := map[string]said{}
	for _, project := range projects {
		if is[project], ok = readInputs(now, project); !ok {
			return false
		}
	}
	if c.Path != workspaceFile {
		projects = []string{c.Path}
	}
	if s.retoldBy(c.Path, is) {
		return false
	}
	came := map[arrival]bool{}
	grew := s.fromBoth(c, func(before func(file string) []byte) bool {
		older := func(file string) []byte {
			if file == c.Path || file == workspaceFile {
				return before(file)
			}
			return now(file)
		}
		return !slices.ContainsFunc(projects, func(project string) bool {
			was, ok := readInputs(older, project)
			return !ok || !was.grew(is[project], project, came)
		})
	})
	// What came to a list of nx.json came to that of every project: a pattern
	// under the project's root is asked under any folder alone. The same one
	// under the workspace's root ("") is another input.
	maps.DeleteFunc(came, func(a arrival, _ bool) bool {
		return a.root != "" && a.root != "**" && came[arrival{root: "**", glob: a.glob}]
	})
	return grew && !s.touched(c, came) && !s.unseen(came, files)
}

// retoldBy reports whether a generator has a changed file of the task runner
// among its inputs by name (retold), or had it before the change: the change may
// take the name out of a list, or the project away, and what the generator
// leaves holds what the file said all the same.
func (s *selection) retoldBy(changed string, is map[string]said) bool {
	reads := []func(file string) []byte{s.in.Source.Old}
	if base, ok := s.in.Source.(BaseSource); ok {
		reads = append(reads, base.Base)
	}
	return retold(changed, is) || slices.ContainsFunc(reads, func(before func(file string) []byte) bool {
		had := maps.Clone(is)
		for _, other := range s.in.Changes {
			manifest := path.Base(other.Path) == "package.json"
			if inTestdata(other.Path) || !manifest && !s.taskFile(other.Path) {
				continue
			}
			text := before(other.Path)
			if text != nil && manifest && ownLists(text) {
				return true
			}
			if text == nil || !s.taskFile(other.Path) {
				continue
			}
			was, ok := readInputs(before, other.Path)
			if !ok {
				return true
			}
			had[other.Path] = was
		}
		return retold(changed, had)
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
		may := s.openHanded(landed)
		for _, at := range s.ix.readers[landed.Path] {
			if opens, handed := may[at]; handed && !opens {
				continue
			}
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
	return json.Unmarshal(src, &file) != nil || file.Nx.NamedInputs != nil || file.Nx.Targets != nil
}

// plainInput is the text of an entry of which it is known what it does to its
// list: a pattern of files under a root, one that leaves files out ("!"), a
// variable, and the version of the Go release. That one builds every test, so
// what decides it is for a rule of every test to name. What another command
// answers, any file of the change may decide.
var plainInput = regexp.MustCompile(`^(?:"(!?)(\{(?:project|workspace)Root\}/)(.*)"|\{"(?:env":"(\w+)|runtime":"go version)"\})$`)

// said is what nx.json and a project's file say in one tree (readInputs). Each
// thing has its place: the file and what fileRuns gives, or "set" and the name of
// one of namedInputs.
type said struct {
	// runs is what they say beside their inputs, and "" for each list of these.
	runs map[[4]string]string
	// lists is what each list of inputs takes: a target's, a default's, a set's.
	lists map[[4]string]map[string]bool
}

// grew reports whether the files say in a later tree what they said but for
// lists of inputs that take all they took, and adds what came to one to came.
// Such a list lost no entry but a pattern that leaves files out, beside one that
// takes some. It gained patterns that take files, variables and the Go version.
// An entry of another kind neither came nor went: with the first
// externalDependencies, say, the packages it names count in the place of every
// one.
func (s said) grew(later said, project string, came map[arrival]bool) bool {
	if !maps.Equal(s.runs, later.runs) {
		return false
	}
	root := later.root(project)
	for at, list := range s.lists {
		text := "\n" + strings.Join(slices.Collect(maps.Keys(list)), "\n")
		had := func(start string) bool { return strings.Contains(text, "\n\""+start) }
		for entry := range list {
			if later.lists[at][entry] {
				continue
			}
			kind := plainInput.FindStringSubmatch(entry)
			if kind == nil || kind[1] == "" || !had(kind[2]) {
				return false
			}
			came[arrivalOf(kind, root)] = true
		}
		for entry := range later.lists[at] {
			if list[entry] {
				continue
			}
			// A list that only leaves files of a root out takes every other
			// one of it, and with a first pattern those of the pattern alone.
			kind := plainInput.FindStringSubmatch(entry)
			if kind == nil || kind[1] == "!" || !had(kind[2]) && had("!"+kind[2]) {
				return false
			}
			came[arrivalOf(kind, root)] = true
		}
	}
	return true
}

// root returns the folder of the project whose file is given, "**" for any. The
// key "root" of the file names another one than the file's. The lists of nx.json
// are of every project, also of one without a file.
func (s said) root(project string) string {
	if _, named := s.runs[[4]string{project, "project", "root"}]; named || project == workspaceFile {
		return "**"
	}
	return path.Dir(project)
}

// arrival is what came to a list of inputs: the files of a pattern under a
// root, "" for the workspace's and "**" for that of any folder, or the value of
// a variable.
type arrival struct{ root, glob, variable string }

// itself is the last part of the pattern that a name without a sign stands for:
// it takes the file of the name, or all that lies in the folder. No input that is
// read has such a part, for it holds "..".
const itself = "..."

// arrivalOf returns what an entry of a list, read as plainInput, is of, in the
// lists of a project in the folder root (said.root); nothing for the Go version.
func arrivalOf(kind []string, root string) arrival {
	glob := kind[3]
	switch {
	case kind[2] == "":
		return arrival{variable: kind[4]}
	case strings.Contains(glob, ".."):
		// A path that leads up may lead anywhere.
		return arrival{root: "**", glob: "**"}
	case kind[2] == "{workspaceRoot}/":
		root = ""
	}
	switch {
	case strings.HasSuffix("/"+glob, "/"):
		glob += "**"
	case !strings.ContainsAny(glob, "*?"):
		glob += "/" + itself
	}
	return arrival{root: root, glob: glob}
}

// covers reports whether the pattern may take a file, or where that may be a
// folder one that lies in it (mayTake).
func (a arrival) covers(file string, folder bool) bool {
	// git lists a repository that nobody added with a "/" behind its folder.
	return mayTake(strings.Split(a.root+"/"+a.glob, "/"), strings.Split(strings.TrimSuffix(file, "/"), "/"), folder, false)
}

// touched reports whether another file of the change c is of may change what
// came to a list: it lies under the pattern, or it names the variable in one of
// the trees and may set it. A test file sets none, for the go command builds it
// into its own package's test binary alone. Nor does a file of the task runner:
// what it sets for a target is no input, so it counts by itself.
//
// What git names as one file may be a folder (textsOf). It may hold any file then,
// and set any variable.
func (s *selection) touched(c Change, came map[arrival]bool) bool {
	return len(came) > 0 && slices.ContainsFunc(s.in.Changes, func(other Change) bool {
		if other.Path == c.Path {
			return false
		}
		texts, folder := s.textsOf(other.Path)
		// A folder may also have come in the place of a file, or gone for one.
		folder = folder || other.Status == 'M' && (s.in.Source.Old(other.Path) == nil) != (s.in.Source.New(other.Path) == nil)
		sets := !packageTestFile(other.Path) && !s.taskFile(other.Path)
		for a := range came {
			if a.covers(other.Path, folder) {
				return true
			}
			if a.variable != "" && sets && (folder || slices.ContainsFunc(texts, regexp.MustCompile(`\b`+a.variable+`\b`).Match)) {
				return true
			}
		}
		return false
	})
}

// unseen reports whether a pattern that came to a list takes no file of the
// tree under test. What it names may lie behind a link then, in a submodule or
// where git ignores it, and a change of it has another path or none. Of a
// pattern that came to a list of nx.json one project has to have the file.
func (s *selection) unseen(came map[arrival]bool, files []string) bool {
	for a := range came {
		if a.glob == "" {
			continue
		}
		patterns := alternatives(a.root + "/" + a.glob)
		if !slices.ContainsFunc(files, func(file string) bool {
			if !slices.ContainsFunc(patterns, func(pattern string) bool {
				return mayTake(strings.Split(pattern, "/"), strings.Split(file, "/"), false, true)
			}) {
				return false
			}
			_, folder := s.textsOf(file)
			return !folder
		}) {
			return true
		}
	}
	return false
}

// textsOf returns what the trees that the source reads hold of a file, and
// whether git may name a folder by it and none of its files: a submodule, of
// which no tree has a text, or a link, whose text is the path it leads to,
// without an end of line.
func (s *selection) textsOf(file string) (texts [][]byte, folder bool) {
	reads := []func(file string) []byte{s.in.Source.Old, s.in.Source.New}
	if base, ok := s.in.Source.(BaseSource); ok {
		reads = append(reads, base.Base)
	}
	for _, read := range reads {
		if text := read(file); text != nil {
			texts = append(texts, text)
			folder = folder || len(text) > 0 && !bytes.Contains(text, []byte("\n"))
		}
	}
	return texts, folder || texts == nil
}

// alternatives returns the patterns that one with lists of texts ("{a,b}")
// stands for, and the pattern itself where it has none or one in another.
func alternatives(pattern string) []string {
	before, rest, _ := strings.Cut(pattern, "{")
	list, after, closed := strings.Cut(rest, "}")
	if !closed || strings.Contains(list, "{") {
		return []string{pattern}
	}
	var all []string
	for _, text := range strings.Split(list, ",") {
		all = append(all, alternatives(before+text+after)...)
	}
	return all
}

// mayTake reports whether a pattern of inputs may take a file, both cut at
// each "/", or where the file may be a folder any that lies in it. The runner
// knows more signs than "*" and "?": from a part that holds another on, the
// pattern may take any file. Where sure is set it reports whether the pattern
// takes the file for certain, and one with a sign that is not read here takes
// none.
func mayTake(pattern, file []string, folder, sure bool) bool {
	switch {
	case len(pattern) == 0:
		return len(file) == 0
	case pattern[0] == "" || pattern[0] == ".":
		return mayTake(pattern[1:], file, folder, sure)
	case strings.ContainsAny(pattern[0], `{(\`) || !sure && strings.Contains(pattern[0], "["):
		return !sure
	case pattern[0] == itself:
		return true
	case pattern[0] == "**" && len(pattern) == 1:
		// A last one takes what lies in a folder. A file of the folder's name is
		// none that it takes for certain.
		return !sure || len(file) > 0
	case pattern[0] == "**":
		return mayTake(pattern[1:], file, folder, sure) || len(file) > 0 && mayTake(pattern, file[1:], folder, sure)
	case len(file) == 0:
		return folder
	}
	takes, _ := path.Match(pattern[0], file[0])
	return takes && mayTake(pattern[1:], file[1:], folder, sure)
}

// rooted finds each path under a root that an input gives, but for one that it
// leaves out ("!"). Behind "^" the root is that of each project that this one
// depends on.
var rooted = regexp.MustCompile(`"(\^?)\{(project|workspace)Root\}/([^"]*)"`)

// retold reports whether a target that leaves files (outputs) has a changed
// file of the task runner by its own name among its inputs, in one folder or in
// any: a generator may write what the file says into its code, the comments and
// the inputs too. is holds what each project's file says, and what nx.json does
// of a project without one. What a target does not say itself it may have from
// each default that may be its (mayDefault).
func retold(changed string, is map[string]said) bool {
	names := func(project string, list map[string]bool) bool {
		for entry := range list {
			for _, found := range rooted.FindAllStringSubmatch(entry, -1) {
				file, root := path.Join(found[3]), is[project].root(project)
				if found[1] == "^" {
					root = "**"
				}
				if found[2] == "project" {
					file = path.Join(root, file)
				}
				if slices.ContainsFunc(alternatives(file), func(file string) bool {
					return path.Base(file) == path.Base(changed) && mayTake(strings.Split(file, "/"), strings.Split(changed, "/"), false, false)
				}) {
					return true
				}
			}
		}
		return false
	}
	// named are the lists, a set's among them, that name the file in a project.
	named := map[[4]string]bool{}
	for project, its := range is {
		for at, list := range its.lists {
			named[at] = named[at] || names(project, list)
		}
	}
	for project, its := range is {
		reads := func(at [4]string) bool {
			for entry := range its.lists[at] {
				// "^" names a set of the projects that this one depends on.
				if named[[4]string{"set", strings.Trim(entry, `"^`)}] {
					return true
				}
			}
			return names(project, its.lists[at])
		}
		leaves := func(at [4]string) bool { return its.runs[at] != "[]" }
		says := func(target, key string, it func(at [4]string) bool) bool {
			own := [4]string{project, "key", target, key}
			if _, ok := its.runs[own]; ok {
				return it(own)
			}
			executor := strings.Trim(its.runs[[4]string{project, "key", target, "executor"}], `"`)
			for at := range its.runs {
				if at[0] == workspaceFile && at[3] == key && mayDefault(at[2], target, executor) && it(at) {
					return true
				}
			}
			return false
		}
		for at := range its.runs {
			if at[0] == project && at[1] == "target" && says(at[2], "inputs", reads) && says(at[2], "outputs", leaves) {
				return true
			}
		}
	}
	return false
}

// readInputs reads nx.json and a project's file. A set of the project stands
// over the one of its name in nx.json, in the lists of nx.json too. It returns
// false for files that cannot be compared.
func readInputs(read func(file string) []byte, project string) (said, bool) {
	is := said{runs: map[[4]string]string{}, lists: map[[4]string]map[string]bool{}}
	sets, all := map[string][]any{}, map[[4]string][]any{}
	for _, file := range []string{workspaceFile, project} {
		under := "targets"
		if file == workspaceFile {
			under = "targetDefaults"
		}
		runs, ok := fileRuns(read(file), under)
		if !ok {
			return said{}, false
		}
		for at, text := range runs {
			place := [4]string{file, at[0], at[1], at[2]}
			switch {
			case at == [3]string{"project", "extends"}:
				// Another file says what nx.json does not.
				return said{}, false
			case at == [3]string{"project", "namedInputs"}:
				if json.Unmarshal([]byte(text), &sets) != nil || sets == nil {
					return said{}, false
				}
			case at[2] == "inputs":
				var list []any
				if json.Unmarshal([]byte(text), &list) != nil || list == nil {
					return said{}, false
				}
				all[place] = list
			default:
				is.runs[place] = text
			}
		}
	}
	for name, list := range sets {
		all[[4]string{"set", name}] = list
	}
	for at, list := range all {
		is.runs[at], is.lists[at] = "", map[string]bool{}
		if !takes(list, sets, is.lists[at], "...") {
			return said{}, false
		}
	}
	return is, true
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
