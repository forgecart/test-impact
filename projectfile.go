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
// reads the file is picked as the reader of any file.
//
// Only these keys may differ:
//
//   - the inputs of a target that names no outputs: by them the runner
//     knows that a result it holds is of the same files, and may be used
//     again. A target that runs, runs the same;
//   - a key that starts with "//", of the project or of a target, the
//     comment of a format that has none.
//
// Everything else counts, a key this rule does not know too. A target that
// names outputs leaves files, and the tests may be built from them, as from
// generated code: which older result the runner takes for a new one, and
// what of it, decides what they are. So the inputs of such a target count,
// as every target's outputs and cache do, and the project's namedInputs,
// which any target's inputs may name. And so does each of the keys above in
// another place, where it is a target's or an option's name, and a target
// that came or went, though it holds nothing: the workspace may give a
// target of that name its options.
//
// A version that is not there, does not parse or is not laid out as a
// project file cannot be compared: SameRuns then answers false. The layout
// of the text and the order of the keys do not count, but for those within
// the value of a key that does.
func SameRuns(old, updated []byte) bool {
	was, ok := projectRuns(old)
	if !ok {
		return false
	}
	is, ok := projectRuns(updated)
	return ok && maps.Equal(was, is)
}

// projectRuns returns what a project file says of how the project's targets
// run: the text of each value that counts (SameRuns), by where it stands
// ("project" and its key, or "key", the target's name and its key), and the
// name of each target ("target"); false for a file that cannot be compared.
func projectRuns(src []byte) (map[[3]string]string, bool) {
	project, problem := objectKeys(src)
	if problem != "" || !json.Valid(src) {
		return nil, false
	}
	runs := map[[3]string]string{}
	for key, value := range project {
		if key == "targets" || strings.HasPrefix(key, "//") {
			continue
		}
		runs[[3]string{"project", key}] = string(value)
	}
	if _, has := project["targets"]; !has {
		return runs, true
	}
	targets, problem := objectKeys(project["targets"])
	if problem != "" {
		return nil, false
	}
	for name, target := range targets {
		runs[[3]string{"target", name}] = ""
		keys, problem := objectKeys(target)
		if problem != "" {
			return nil, false
		}
		_, leaves := keys["outputs"]
		for key, value := range keys {
			if key == "inputs" && !leaves || strings.HasPrefix(key, "//") {
				continue
			}
			runs[[3]string{"key", name, key}] = string(value)
		}
	}
	return runs, true
}

// sameRuns reports whether a changed project file says the same of how its
// targets run as before the change (SameRuns): as the map's commit has it,
// or, where a landing changed the file too, as the change's base does. What
// landed there was judged by the landing's own run, and what the change
// took back of it is the change's.
func (s *selection) sameRuns(c Change) bool {
	old := s.in.Source.Old(c.Path)
	if slices.ContainsFunc(s.in.Since, func(landed Change) bool { return landed.Path == c.Path }) {
		base, ok := s.in.Source.(BaseSource)
		if !ok {
			return false
		}
		old = base.Base(c.Path)
	}
	return c.Status == 'M' && SameRuns(old, s.in.Source.New(c.Path))
}
