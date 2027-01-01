// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

// Package config reads a repository's config of the selector, the file
// .testimpact.yaml at its root (testimpact.DefaultConfigFile), into a
// testimpact.Config: strictly, refusing what it does not know, and with the
// neutral defaults for what the file does not say. Resolve then holds the
// config's module prefix and module paths to the tree under test, or
// derives the prefix from there.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
	"golang.org/x/mod/modfile"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// CodeRead is a config file that cannot be read. A file that can be read
// and says what the selector does not take is refused with
// entry.CodeUsage.
const CodeRead fail.Code = "testimpact.config"

// Version is the one version of the file this package reads.
const Version = 1

// Neutral returns the config of a repository that says nothing: every
// default of the file's keys, and no module prefix (Resolve derives it).
func Neutral() testimpact.Config {
	return testimpact.Config{
		OtherFiles: testimpact.OtherFilesFull,
		Build:      testimpact.BuildSettings{Constraints: testimpact.ConstraintsAll},
		Database:   testimpact.Database{DefaultSchema: testimpact.NeutralSchema},
		GitHub: testimpact.GitHub{
			MapArtifact:       testimpact.NeutralMapArtifact,
			SelectionArtifact: testimpact.NeutralSelectionArtifact,
		},
		Names:  testimpact.Names{Gate: testimpact.NeutralGate},
		Record: testimpact.Record{MaxAutoLanes: testimpact.NeutralMaxAutoLanes},
		Trust:  neutralTrust(),
	}
}

// neutralTrust is the trust section of a config that says nothing of it,
// or leaves its keys out: mode off, levels per module, every rule locked at
// its widest, but for the rule common, which is judged only where it is named
// (testimpact.Trust.Rules), and the neutral values of what moves a level.
func neutralTrust() testimpact.Trust {
	ladders := map[testimpact.RuleID][]string{}
	for _, l := range (testimpact.Trust{}).Rules() {
		ladders[l.Rule] = l.Levels[:1:1]
	}
	return testimpact.Trust{
		Mode:    testimpact.TrustOff,
		Scope:   testimpact.ScopeModule,
		Ladders: ladders,
		Common:  testimpact.CommonTrust{Share: testimpact.NeutralCommonShare},
		Shared: testimpact.SharedTrust{
			Narrow: testimpact.Narrow{
				Window: testimpact.NeutralWindow, MaxReachMisses: testimpact.NeutralMaxReachMisses, FewRunners: testimpact.NeutralFewRunners,
				Step: testimpact.NeutralStep, Every: testimpact.NeutralEvery,
			},
			OnMiss: testimpact.MoveReset, Steps: testimpact.NeutralSteps, RuleGap: testimpact.MoveNone, Cooldown: testimpact.NeutralCooldown,
		},
		PR:     testimpact.PRTrust{Reds: testimpact.NeutralReds, OnRed: testimpact.MoveReset, Steps: testimpact.NeutralSteps, OnGreen: testimpact.MoveStay, Counts: []string{testimpact.CountTest}},
		Checks: testimpact.TrustChecks{Rerun: testimpact.NeutralRerun, Base: testimpact.BaseKnown},
	}
}

// Load reads the config file at file: one YAML document, every key known
// and none twice, each value of its key's type (a number or a boolean
// where a text is wanted is refused, not turned into one), every value
// valid, and the defaults of Neutral for what it leaves out. A config that
// is refused names the key; the module prefix and paths are not held to
// any tree here (Resolve).
func Load(file string) (testimpact.Config, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return testimpact.Config{}, fail.Wrap(err, CodeRead, "read the config "+file)
	}
	return Parse(data, file)
}

// Parse is Load of the file's bytes; name says the file in what is
// refused.
func Parse(data []byte, name string) (testimpact.Config, error) {
	loader, err := yaml.NewLoader(bytes.NewReader(data))
	if err != nil {
		return testimpact.Config{}, fail.Wrap(err, entry.CodeUsage, "read the config "+name)
	}
	var doc yaml.Node
	if err := loader.Load(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return testimpact.Config{}, fail.Newf(entry.CodeUsage, "the config %s is empty: it says version: %d at least", name, Version)
		}
		return testimpact.Config{}, fail.Wrap(err, entry.CodeUsage, "the config "+name+" is refused")
	}
	var more yaml.Node
	if err := loader.Load(&more); !errors.Is(err, io.EOF) {
		return testimpact.Config{}, fail.Newf(entry.CodeUsage, "the config %s holds more than one YAML document: it is one", name)
	}
	var f fileKeys
	if err := doc.Load(&f, yaml.WithKnownFields(), yaml.WithUniqueKeys()); err != nil {
		var problems *yaml.LoadErrors
		if errors.As(err, &problems) && len(problems.Errors) > 0 {
			first := problems.Errors[0]
			key := keyAt(&doc, first.Mark.Line, first.Mark.Column)
			if key == "" {
				key = "the file"
			}
			return testimpact.Config{}, fail.Newf(entry.CodeUsage, "the config %s is refused: %s, line %d: %s", name, key, first.Mark.Line, first.Message)
		}
		return testimpact.Config{}, fail.Wrap(err, entry.CodeUsage, "the config "+name+" is refused")
	}
	v := &validator{name: name}
	cfg := v.config(&f)
	if v.err != nil {
		return testimpact.Config{}, v.err
	}
	return cfg, nil
}

// keyAt names the deepest key of the file whose key or value starts at
// line and column of the document doc, as the refusals name keys
// ("fullRun[0].path"); else the deepest key of that line; "" for none.
func keyAt(doc *yaml.Node, line, column int) string {
	exact, onLine, exactDepth, depth := "", "", -1, -1
	var walk func(n *yaml.Node, key string, level int)
	walk = func(n *yaml.Node, key string, level int) {
		at := func(node *yaml.Node, name string) {
			if node.Line != line || name == "" {
				return
			}
			if node.Column == column && level > exactDepth {
				exact, exactDepth = name, level
			}
			if level > depth {
				onLine, depth = name, level
			}
		}
		switch n.Kind {
		case yaml.DocumentNode:
			for _, inner := range n.Content {
				walk(inner, key, level)
			}
		case yaml.MappingNode:
			for i := 0; i+1 < len(n.Content); i += 2 {
				name := n.Content[i].Value
				if key != "" {
					name = key + "." + name
				}
				at(n.Content[i], name)
				at(n.Content[i+1], name)
				walk(n.Content[i+1], name, level+1)
			}
		case yaml.SequenceNode:
			for i, inner := range n.Content {
				name := fmt.Sprintf("%s[%d]", key, i)
				at(inner, name)
				walk(inner, name, level+1)
			}
		}
	}
	walk(doc, "", 0)
	if exact != "" {
		return exact
	}
	return onLine
}

// Resolve holds cfg's module prefix and module paths to the workspace of
// the tree that read returns the files of (nil for a file it does not
// have): every module that go.work uses must be a directory under the root
// whose go.mod names the module prefix and the directory, or the path that
// cfg's ModulePaths gives the directory. Without a prefix, the one every
// other module fits is taken. A tree without go.work, a module at the root,
// a prefix no module or not every other module fits, and a module path that
// is not the module's go.mod's or of no module of go.work are refused: a
// wrong prefix or path leaves a module's every function out of the
// recordings, so that no change to it would reach a test. Where
// ModulePaths names a module, every other module is added to it, so that a
// package of modules that nest is the innermost module's.
func Resolve(cfg *testimpact.Config, read func(file string) []byte) error {
	data := read("go.work")
	if data == nil {
		return fail.New(entry.CodeUsage, "the tree has no go.work: the selector plans the modules of a go.work workspace, each a directory under the root")
	}
	work, err := modfile.ParseWork("go.work", data, nil)
	if err != nil {
		return fail.Wrap(err, entry.CodeUsage, "read go.work")
	}
	type module struct{ dir, path string }
	var modules []module
	for _, use := range work.Use {
		dir := path.Clean(filepath.ToSlash(use.Path))
		switch {
		case dir == ".":
			return fail.New(entry.CodeUsage, "go.work uses the module at the root: a module must be a directory under the root; the root module is not supported")
		case path.IsAbs(dir) || dir == ".." || strings.HasPrefix(dir, "../"):
			return fail.Newf(entry.CodeUsage, "go.work uses %s: a module must be a directory under the root", use.Path)
		}
		modPath := modfile.ModulePath(read(dir + "/go.mod"))
		if modPath == "" {
			return fail.Newf(entry.CodeUsage, "go.work uses %s, whose go.mod names no module", dir)
		}
		modules = append(modules, module{dir: dir, path: modPath})
	}
	if len(modules) == 0 {
		return fail.New(entry.CodeUsage, "go.work uses no module")
	}
	// The modules ModulePaths names are held to their go.mod, the others to
	// the prefix.
	var named, others []module
	for _, m := range modules {
		if _, ok := cfg.ModulePaths[m.dir]; ok {
			named = append(named, m)
		} else {
			others = append(others, m)
		}
	}
	for _, dir := range slices.Sorted(maps.Keys(cfg.ModulePaths)) {
		at := slices.IndexFunc(named, func(m module) bool { return m.dir == dir })
		if at < 0 {
			uses := make([]string, len(modules))
			for i, m := range modules {
				uses[i] = m.dir
			}
			return fail.Newf(entry.CodeUsage, "the config's module.paths names %s, which is no module of go.work: it uses %s", dir, strings.Join(uses, ", "))
		}
		if given := cfg.ModulePaths[dir]; given != named[at].path {
			return fail.Newf(entry.CodeUsage, "the config's module.paths gives the module at %s the path %s, and its go.mod names %s: a module's path is the one its go.mod names", dir, given, named[at].path)
		}
	}
	if cfg.ModulePrefix == "" {
		if len(others) == 0 {
			return fail.New(entry.CodeUsage, "the config's module.paths names every module of go.work, so no module prefix can be derived; set module.prefix in the config")
		}
		first := others[0]
		prefix, ok := strings.CutSuffix(first.path, first.dir)
		if !ok || !strings.HasSuffix(prefix, "/") {
			return fail.Newf(entry.CodeUsage, "no module prefix fits the module %s at %s: its path is not a prefix and its directory; set module.prefix in the config, or give the module its path under module.paths", first.path, first.dir)
		}
		for _, m := range others[1:] {
			if m.path != prefix+m.dir {
				return fail.Newf(entry.CodeUsage, "no module prefix fits every module: %s at %s takes %q, %s at %s does not; set module.prefix in the config, or give %s its path under module.paths", first.path, first.dir, prefix, m.path, m.dir, m.dir)
			}
		}
		cfg.ModulePrefix = prefix
	} else {
		for _, m := range others {
			if m.path != cfg.ModulePrefix+m.dir {
				return fail.Newf(entry.CodeUsage, "the config's module.prefix is %q, and the module at %s is %s, not %s: every module of go.work is the prefix and its directory, or has its path under module.paths", cfg.ModulePrefix, m.dir, m.path, cfg.ModulePrefix+m.dir)
			}
		}
	}
	if len(named) > 0 {
		paths := make(map[string]string, len(modules))
		for _, m := range modules {
			paths[m.dir] = m.path
		}
		cfg.ModulePaths = paths
	}
	return nil
}
