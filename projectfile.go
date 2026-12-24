// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

// SameRuns reports whether two versions of the task runner's project file
// (Config.Nx) say the same of how the project's targets run, so that a
// change from the one to the other decides nothing of a test: a test that
// reads the file is picked as the reader of any file. workspace is the
// runner's own file, nx.json, in the tree under test, nil for none.
//
// Only these keys may differ:
//
//   - the inputs of the targets test and lint, where these leave no files:
//     by them the runner knows that a result it holds is of the same files,
//     and may be used again. A target that runs, runs the same;
//   - a key that starts with "//", of the project or of a target, the
//     comment of a format that has none.
//
// Everything else counts, a key this rule does not know too. The tests may
// be built from the files a target leaves, as from generated code: which
// older result the runner takes for a new one, and what of it, decides what
// they are. So the inputs of a target that may leave files count (leaves),
// as every target's outputs and cache do, and the project's namedInputs,
// which any target's inputs may name. And so does each of the keys above in
// another place, where it is a target's or an option's name, and a target
// that came or went, though it holds nothing: the workspace may give a
// target of that name its options.
//
// A version that is not there, does not parse or is not laid out as a
// project file cannot be compared, nor can one with a target whose keys count
// by their order (fileRuns), or beside a workspace that does not parse:
// SameRuns then answers false. The layout of the text and otherwise the
// order of the keys do not count, but for those within the value of a key
// that does.
func SameRuns(old, updated, workspace []byte) bool {
	var nx struct{ TargetDefaults map[string]nxDefaults }
	if workspace != nil && json.Unmarshal(workspace, &nx) != nil {
		return false
	}
	was, ok := projectRuns(old, nx.TargetDefaults)
	if !ok {
		return false
	}
	is, ok := projectRuns(updated, nx.TargetDefaults)
	return ok && maps.Equal(was, is)
}

// projectRuns returns what a project file says of how the project's targets
// run (fileRuns), without the inputs that do not count (SameRuns); false for
// a file that cannot be compared. defaults are the targetDefaults of nx.json.
func projectRuns(src []byte, defaults map[string]nxDefaults) (map[[3]string]string, bool) {
	runs, ok := fileRuns(src, "targets")
	var file struct{ Targets map[string]nxTarget }
	if !ok || json.Unmarshal(src, &file) != nil {
		return nil, false
	}
	for name := range file.Targets {
		if !leaves(name, file.Targets, defaults) {
			delete(runs, [3]string{"key", name, "inputs"})
		}
	}
	return runs, true
}

// fileRuns returns what a file of the task runner says, its comments left
// out: the text of each value, by where it stands ("project" and its key, or
// "key", the target's name and its key), and the name of each target
// ("target"); false for a file that cannot be compared. Its targets stand
// under the key given: "targets" in a project file, "targetDefaults", what a
// target of a name has where it says nothing else, in nx.json.
func fileRuns(src []byte, under string) (map[[3]string]string, bool) {
	file, problem := objectKeys(src)
	if problem != "" || !json.Valid(src) {
		return nil, false
	}
	runs := map[[3]string]string{}
	for key, value := range file {
		if key == under || strings.HasPrefix(key, "//") {
			continue
		}
		runs[[3]string{"project", key}] = string(value)
	}
	if _, has := file[under]; !has {
		return runs, true
	}
	targets, problem := objectKeys(file[under])
	if problem != "" {
		return nil, false
	}
	for name, target := range targets {
		runs[[3]string{"target", name}] = ""
		keys, problem := objectKeys(target)
		if _, order := keys["..."]; problem != "" || order {
			// "..." stands for what the target has from elsewhere. That of
			// a key before it counts, and of one behind it does not.
			return nil, false
		}
		for key, value := range keys {
			if !strings.HasPrefix(key, "//") {
				runs[[3]string{"key", name, key}] = string(value)
			}
		}
	}
	return runs, true
}

// nxTarget is what a target of a project file, or a default of nx.json,
// says of the files it leaves (leaves).
type nxTarget struct {
	Executor  string
	Outputs   json.RawMessage
	DependsOn []any
}

// nxDefaults are the defaults nx.json gives the targets of one name, one
// executor or one pattern: one of them, or a list, each for some projects.
type nxDefaults []nxTarget

// UnmarshalJSON reads one default as a list of one.
func (d *nxDefaults) UnmarshalJSON(text []byte) error {
	if json.Unmarshal(text, (*[]nxTarget)(d)) == nil {
		return nil
	}
	*d = make(nxDefaults, 1)
	return json.Unmarshal(text, &(*d)[0])
}

// leaves reports whether the target of a name may leave files for the
// tests, as a code generator does. Only test and lint are taken to leave
// none, where neither the project file nor nx.json names outputs for them
// or has another target run them first (dependsOn).
func leaves(name string, targets map[string]nxTarget, defaults map[string]nxDefaults) bool {
	if name != "test" && name != "lint" {
		// These two files need not tell of its outputs: the runner takes
		// them from a plugin too, from a package.json beside the project
		// file and from the option outputPath, and has its own for build
		// and prepare. And a cached generator may name none at all.
		return true
	}
	own := targets[name]
	if own.Outputs != nil {
		return true
	}
	for _, target := range targets {
		if target.runsFirst(name) {
			return true
		}
	}
	for of, list := range defaults {
		its := mayDefault(of, name, own.Executor)
		for _, target := range list {
			if its && target.Outputs != nil || target.runsFirst(name) {
				return true
			}
		}
	}
	return false
}

// runsFirst reports whether a target may run the one of a name before it.
func (t nxTarget) runsFirst(name string) bool {
	return slices.ContainsFunc(t.DependsOn, func(entry any) bool {
		if object, ok := entry.(map[string]any); ok {
			entry = object["target"]
		}
		text, _ := entry.(string)
		return mayName(strings.TrimPrefix(text, "^"), name)
	})
}

// mayDefault reports whether a default of nx.json, by its key, may be one of
// the target of a name with an executor, "" where the project's file names none.
func mayDefault(of, name, executor string) bool {
	return mayName(of, name) || of == executor || executor == "" && strings.Contains(of, ":")
}

// mayName reports whether text, an entry of dependsOn or a key of
// targetDefaults, may stand for the target of a name: it is the name, holds
// it after a project's, or is a pattern or nothing that can be read.
func mayName(text, name string) bool {
	return text == name || strings.HasSuffix(text, ":"+name) || text == "" || strings.ContainsAny(text, "*?[{!(")
}

// sameRuns reports whether a changed project file says the same of how its
// targets run as before the change (SameRuns, fromBoth).
func (s *selection) sameRuns(c Change) bool {
	updated, workspace := s.in.Source.New(c.Path), s.in.Source.New(workspaceFile)
	return s.fromBoth(c, func(before func(file string) []byte) bool { return SameRuns(before(c.Path), updated, workspace) })
}

// fromBoth reports whether same holds of a changed file of the task runner,
// asked with the older tree: as the map's commit has it and, where a landing
// changed the file or nx.json too, as the change's base does. What a landing
// changed of the runs no record knows, and what the change took back of it is
// the change's.
func (s *selection) fromBoth(c Change, same func(before func(file string) []byte) bool) bool {
	if slices.ContainsFunc(s.in.Since, func(landed Change) bool { return landed.Path == c.Path || landed.Path == workspaceFile }) {
		base, ok := s.in.Source.(BaseSource)
		if !ok || !same(base.Base) {
			return false
		}
	}
	return c.Status == 'M' && same(s.in.Source.Old)
}
