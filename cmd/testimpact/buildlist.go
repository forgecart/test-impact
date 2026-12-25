// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/fail"
	"github.com/forgecart/test-impact/internal/workspace"
)

// The names of the files that say which modules, at which versions, the
// workspace is built from.
var moduleFiles = []string{"go.mod", "go.sum", "go.work", "go.work.sum"}

// buildList works out what a change of go.mod and go.sum files did to the
// versions every test binary is built from (testimpact.BuildList), nil
// when no such file changed.
//
// The go command resolves one version of each module for the whole
// workspace. So the versions of both trees are asked of it, "go list -m
// all" in a directory that holds the tree's module files and nothing else.
// The module cache answers, or else the proxy the job fetches from
// (resolveFiles). When neither can, or anything else stands in the way, the
// answer is a Problem and every test runs. What differs between the two
// answers is what moved.
//
// A go.mod also says things no list of versions shows: its go and
// toolchain lines, a replace, an exclude. A changed go.mod whose text
// differs in more than its requirements is a Problem too. The one replace
// let through is of a module by a directory the workspace file uses: in a
// workspace that module is built from that directory with or without it.
func buildList(g *git, src *trees, changes []testimpact.Change) *testimpact.BuildList {
	var changed []testimpact.Change
	for _, c := range changes {
		if saysVersions(c) {
			changed = append(changed, c)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	problem := func(why string) *testimpact.BuildList { return &testimpact.BuildList{Problem: why} }
	work, err := modfile.ParseWork("go.work", src.New("go.work"), nil)
	if err != nil {
		return problem("the workspace file of the tree under test does not parse")
	}
	uses := map[string]bool{}
	for _, use := range work.Use {
		uses[path.Clean(filepath.ToSlash(use.Path))] = true
	}
	// A module that decides nothing in the workspace is built on its own:
	// another run of the change may answer for all its files decide
	// (Config.Spared).
	decides := workspace.Decides(src.held)
	changed = slices.DeleteFunc(changed, func(c testimpact.Change) bool {
		return src.cfg.Spared(src.proven, c.Path) && !decides(path.Dir(c.Path))
	})
	if len(changed) == 0 {
		return &testimpact.BuildList{}
	}
	for _, c := range changed {
		if path.Base(c.Path) == "go.mod" && c.Status != 'M' {
			return problem("a go.mod was added or removed")
		}
		// A module the workspace file does not use is built on its own
		// (GOWORK=off: the pinned tools), from versions the workspace's
		// list does not hold.
		if dir := path.Dir(c.Path); !uses[dir] {
			return problem(dir + " is no module of the workspace file: it is built with versions of its own")
		}
		if path.Base(c.Path) == "go.sum" {
			if differs := otherSum(src.Old(c.Path), src.New(c.Path)); differs != "" {
				return problem("the sum of " + differs + " differs: the same version with other contents")
			}
			continue
		}
		before, err := beyondRequirements(c.Path, src.Old(c.Path), uses, src.Old)
		if err != nil {
			return problem("it did not parse before the change")
		}
		after, err := beyondRequirements(c.Path, src.New(c.Path), uses, src.New)
		if err != nil {
			return problem("it does not parse")
		}
		if before != after {
			return problem("more than its requirements: the go or toolchain line, a replace of anything but a module of the workspace by its own directory, an exclude, a retract, a godebug line, a comment")
		}
	}
	old, why := resolve(g, src, true)
	if why != "" {
		return problem("the versions before the change could not be resolved " + why)
	}
	head, why := resolve(g, src, false)
	if why != "" {
		return problem("the versions of the tree under test could not be resolved " + why)
	}
	build := &testimpact.BuildList{}
	for module, was := range old {
		now, still := head[module]
		switch {
		case was.main != now.main:
			return problem("the modules of the workspace differ: " + module)
		case !still:
			build.Moved = append(build.Moved, testimpact.Moved{Path: module, From: was.version})
		case was.version != now.version:
			build.Moved = append(build.Moved, testimpact.Moved{Path: module, From: was.version, To: now.version})
		}
	}
	for module, now := range head {
		if _, was := old[module]; !was {
			if now.main {
				return problem("the modules of the workspace differ: " + module)
			}
			build.Moved = append(build.Moved, testimpact.Moved{Path: module, To: now.version})
		}
	}
	sort.Slice(build.Moved, func(i, j int) bool { return build.Moved[i].Path < build.Moved[j].Path })
	return build
}

// held returns a file of the tree under test, but the target of a symbolic link
// where one leads to the file, for the tree has that file by another path. So
// does git; New reads the working tree through links.
func (t *trees) held(file string) []byte {
	for at := file; t.head == "" && at != "."; at = path.Dir(at) {
		if target, err := os.Readlink(filepath.Join(t.root, filepath.FromSlash(at))); err == nil {
			return []byte(target)
		}
	}
	return t.New(file)
}

// saysVersions reports whether a changed file is one that buildList reads.
func saysVersions(c testimpact.Change) bool {
	base := path.Base(c.Path)
	return base == "go.mod" || base == "go.sum"
}

// firstLine is the first line of an error's text.
func firstLine(err error) string {
	line, _, _ := strings.Cut(strings.TrimSpace(err.Error()), "\n")
	return line
}

// beyondRequirements returns a go.mod's text without its requirements and
// without the replaces of a module by a directory of the workspace (uses,
// from the workspace file): what is left must be the same in both trees.
//
// The replace that is left out is exactly this: the module replaced is the
// one whose go.mod (read) lies in the directory, and the workspace file
// uses that directory.
func beyondRequirements(file string, data []byte, uses map[string]bool, read func(string) []byte) (string, error) {
	f, err := modfile.Parse(file, data, nil)
	if err != nil {
		return "", fail.Wrap(err, codeRead, "parse "+file)
	}
	for _, require := range slices.Clone(f.Require) {
		if err := f.DropRequire(require.Mod.Path); err != nil {
			return "", fail.Wrap(err, codeRead, "read "+file)
		}
	}
	for _, replace := range slices.Clone(f.Replace) {
		target := path.Join(path.Dir(file), filepath.ToSlash(replace.New.Path))
		if replace.New.Version == "" && modfile.IsDirectoryPath(replace.New.Path) && uses[target] && modfile.ModulePath(read(target+"/go.mod")) == replace.Old.Path {
			if err := f.DropReplace(replace.Old.Path, replace.Old.Version); err != nil {
				return "", fail.Wrap(err, codeRead, "read "+file)
			}
		}
	}
	f.Cleanup()
	out, err := f.Format()
	if err != nil {
		return "", fail.Wrap(err, codeRead, "read "+file)
	}
	return string(out), nil
}

// resolved is a module as the workspace is built with it: its version,
// with what replaces it, or that it is a module of the workspace.
type resolved struct {
	version string
	main    bool
}

// resolve asks the go command for the versions a tree is built from: the
// map's commit (old) or the tree under test. It writes the tree's module
// files, and no other file, into a directory of their own and lists the
// modules there: no source is read, and none is needed. why says how that
// failed, "" where it did not.
func resolve(g *git, src *trees, old bool) (modules map[string]resolved, why string) {
	files, err := moduleFilesOf(g, src, old)
	if err != nil {
		return nil, "(" + firstLine(err) + ")"
	}
	return resolveFiles(g.ctx, g.programs, files, proxyLimit)
}

// moduleFilesOf returns the module files of a tree, the map's commit (old) or
// the tree under test, by their path.
func moduleFilesOf(g *git, src *trees, old bool) (map[string][]byte, error) {
	var listing [][]byte
	switch {
	case old:
		out, err := g.output("ls-tree", "-r", "--name-only", "-z", src.base)
		if err != nil {
			return nil, err
		}
		listing = append(listing, out)
	case src.head != "":
		out, err := g.output("ls-tree", "-r", "--name-only", "-z", src.head)
		if err != nil {
			return nil, err
		}
		listing = append(listing, out)
	default:
		for _, args := range [][]string{{"ls-files", "-z"}, {"ls-files", "--others", "--exclude-standard", "-z"}} {
			out, err := g.output(args...)
			if err != nil {
				return nil, err
			}
			listing = append(listing, out)
		}
	}
	files := map[string][]byte{}
	for _, out := range listing {
		for _, file := range splitZero(out) {
			if !slices.Contains(moduleFiles, path.Base(file)) {
				continue
			}
			data := src.New(file)
			if old {
				data = src.Old(file)
			}
			// Listed and not there: removed in the working tree.
			if data != nil {
				files[file] = data
			}
		}
	}
	return files, nil
}

// otherSum returns the "<module> <version>" that two go.sum files give a
// different sum for, "" when they agree on all they share. A line that
// came or went says which versions are in use, which the resolution
// answers; another sum for the same version says its contents changed,
// which nothing else would show.
func otherSum(before, after []byte) string {
	sums := func(data []byte) map[string]string {
		out := map[string]string{}
		for line := range strings.Lines(string(data)) {
			if fields := strings.Fields(line); len(fields) == 3 {
				out[fields[0]+" "+fields[1]] = fields[2]
			}
		}
		return out
	}
	was := sums(before)
	var differ []string
	for key, sum := range sums(after) {
		if old, both := was[key]; both && old != sum {
			differ = append(differ, key)
		}
	}
	sort.Strings(differ)
	if len(differ) == 0 {
		return ""
	}
	return differ[0]
}

// offline are the settings of the go command that answers from the module
// cache alone: the network off, and no settings or flags of the caller's
// (GOENV=off, as the release build has it).
var offline = []string{"GOENV=off", "GOPROXY=off", "GOFLAGS="}

// online are those of the go command that may fetch a module. Where from, with
// which sign-in and against which sums is the job's to say, in its environment
// or by go env -w. Its flags are not taken: the go command reads a workspace
// with this one anyway, and would take those of go env -w for an empty value.
var online = []string{"GOFLAGS=-mod=readonly"}

// proxyLimit is how long the go command may take where it may fetch. One module
// takes it a moment, and those of a large workspace some seconds. A proxy that
// is not there, or never answers, would hold up the plan for much longer.
const proxyLimit = 2 * time.Minute

// goInModules writes module files, by their path in the repository, into a
// directory of their own and runs the go command there, with this directory's
// workspace file. env are its other settings.
func goInModules(ctx context.Context, programs programs, files map[string][]byte, env []string, arguments ...string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "testimpact-build-")
	if err != nil {
		return nil, fail.Wrap(err, codeRead, "make a directory for the module files")
	}
	defer func() { _ = os.RemoveAll(dir) }()
	for file, data := range files {
		target := filepath.Join(dir, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return nil, fail.Wrap(err, codeRead, "write the module files")
		}
		if err := os.WriteFile(target, data, 0o600); err != nil {
			return nil, fail.Wrap(err, codeRead, "write the module files")
		}
	}
	args := append([]string{"GOWORK=" + filepath.Join(dir, "go.work")}, env...)
	return programs.output(ctx, dir, false, "env", append(append(args, "go"), arguments...)...)
}

// resolveFiles returns the versions the workspace of these module files is
// built from, or why they cannot be told.
//
// The module cache is asked first, without the network. It lacks a module that
// this machine has not fetched yet, such as one that the change adds, and it
// lacks part of what is asked here of a module that only a build fetched. So
// the go command is asked once more, now as the job's own would be: it may
// fetch, within limit. The go.mod files that this fetches lie in the module
// cache then, where the job's builds look for them, and the sums it notes go
// into the directory of the question (goInModules), not into the tree.
//
// Not so where the go.mod of a module of the workspace names a branch, or the
// like, in place of a version (moves). The proxy says which version that is
// today, for either tree, and nothing says which it was when the map was
// recorded.
func resolveFiles(ctx context.Context, programs programs, files map[string][]byte, limit time.Duration) (modules map[string]resolved, why string) {
	modules, err := listModules(ctx, programs, files, offline)
	if err == nil {
		return modules, ""
	}
	why = "without the network (" + printed(err) + ")"
	if file := moves(files); file != "" {
		return nil, why + ", and the job's own GOPROXY is not asked: " + file + " does not parse, or names in place of a version what may be another by now, such as a branch"
	}
	why += ", nor with the job's own GOPROXY ("
	asked, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	modules, err = listModules(asked, programs, files, online)
	switch {
	case err == nil:
		return modules, ""
	case asked.Err() != nil && ctx.Err() == nil:
		return nil, why + "no answer within " + limit.String() + ")"
	}
	return nil, why + printed(err) + ")"
}

// moves returns the go.mod of a module of the workspace that may name a version
// by something that moves, such as a branch or v1.2, "" where none does. The go
// command takes that there and in no other module file, not in go.work either.
func moves(files map[string][]byte) string {
	work, err := modfile.ParseWork("go.work", files["go.work"], nil)
	if err != nil {
		return "go.work"
	}
	asItStands := func(_, version string) (string, error) {
		if module.CanonicalVersion(version) != version {
			return "", fail.New(codeRead, version+" is no whole version")
		}
		return version, nil
	}
	for _, use := range work.Use {
		file := path.Join(filepath.ToSlash(use.Path), "go.mod")
		if _, err := modfile.Parse(file, files[file], asItStands); err != nil {
			return file
		}
	}
	return ""
}

// printed is what the go command printed as it failed, on one line. It prints
// one thing for each module that it lacks, and a line with a tab before it goes
// on from the last. Each thing stands here once, and of more than three the
// rest is counted.
func printed(err error) string {
	text := err.Error()
	// system.output puts the program's name before what it printed, and how it
	// ended behind.
	if _, after, found := strings.Cut(text, "env: "); found {
		text = strings.TrimSuffix(after, ": exit status 1")
	}
	var things []string
	for line := range strings.Lines(strings.ReplaceAll(text, "\n\t", " ")) {
		if line = strings.TrimSpace(line); line != "" && !slices.Contains(things, line) {
			things = append(things, line)
		}
	}
	if more := len(things) - 3; more > 0 {
		things = append(things[:3], fmt.Sprintf("and %d more", more))
	}
	return strings.Join(things, "; ")
}

// listModules asks the go command, with these settings, for the versions the
// workspace of these module files is built from.
func listModules(ctx context.Context, programs programs, files map[string][]byte, env []string) (map[string]resolved, error) {
	// No other toolchain is fetched.
	out, err := goInModules(ctx, programs, files, append([]string{"GOTOOLCHAIN=local"}, env...), "list", "-m", "-f", "{{.Path}}\t{{.Version}}\t{{with .Replace}}{{.Path}} {{.Version}}{{end}}\t{{.Main}}", "all")
	if err != nil {
		return nil, fail.Wrap(err, codeProgram, "go list -m all")
	}
	modules := map[string]resolved{}
	for line := range strings.Lines(string(out)) {
		fields := strings.Split(strings.TrimRight(line, "\n"), "\t")
		if len(fields) != 4 || fields[0] == "" {
			return nil, fail.Newf(codeProgram, "go list -m all answered %q", line)
		}
		version := fields[1]
		if fields[2] != "" {
			version += " => " + strings.TrimSpace(fields[2])
		}
		modules[fields[0]] = resolved{version: version, main: fields[3] == "true"}
	}
	if len(modules) == 0 {
		return nil, fail.New(codeProgram, "go list -m all answered nothing")
	}
	return modules, nil
}
