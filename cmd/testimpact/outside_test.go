// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unsafe"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/fail"
)

// goList is a clone whose go command lists packages outside the workspace.
type goList struct {
	*clone
	// answer says of an import path what the build with these tags holds, nil
	// for no word of it; asked are the builds and the import paths asked for.
	answer func(importPath string, cgo bool, tags []string) *outsidePackage
	asked  []string
	// beside is an import path that the command says nothing of when it is asked for
	// that alone, and lists with any other; "" for none.
	beside string
}

func (l *goList) output(ctx context.Context, dir string, both bool, name string, args ...string) ([]byte, error) {
	if !slices.Contains(args, "-deps") {
		return l.clone.output(ctx, dir, both, name, args...)
	}
	if _, err := os.Stat(filepath.Join(dir, "go.work")); err != nil || !slices.Contains(args, "GOWORK="+filepath.Join(dir, "go.work")) {
		return nil, fail.Newf(codeGit, "go list ran without the module files of the tree: %v", err)
	}
	cgo, tags, out := slices.Contains(args, "CGO_ENABLED=1"), "", []byte(nil)
	for _, arg := range args {
		if of, ok := strings.CutPrefix(arg, "-tags="); ok {
			tags = of
		}
	}
	paths := args[slices.Index(args, "--")+1:]
	l.asked = append(l.asked, map[bool]string{true: "cgo ", false: ""}[cgo]+"["+tags+"] "+strings.Join(paths, " "))
	if l.beside != "" && !slices.Contains(paths, l.beside) {
		paths = append(slices.Clone(paths), l.beside)
	} else {
		paths = slices.DeleteFunc(slices.Clone(paths), func(importPath string) bool { return importPath == l.beside })
	}
	for _, importPath := range paths {
		if p := l.answer(importPath, cgo, strings.Split(tags, ",")); p != nil {
			data, err := json.Marshal(p)
			if err != nil {
				return nil, err
			}
			out = append(append(out, data...), '\n')
		}
	}
	return out, nil
}

// A plan that works out the order of a binary has the go command list all that the
// binary links in one call for each build of the tests. A package that the Go at
// hand does not have costs no call more, and none asks for a package by itself.
func TestAPlanAsksForThePackagesOfABinaryInOneCallForEachBuild(t *testing.T) {
	t.Parallel()
	const (
		prefix = "example.com/repo/"
		fees   = "package fees\n\nimport \"errors\"\n\nfunc Of() error { return errors.New(\"none\") }\n"
	)
	asked := func(lacks ...string) []string {
		c := newClone(t)
		c.commits = []string{firstCommit}
		files := map[string]string{
			"go.work": "go 1.27\n", "libs/money/money.go": "package money\n\nimport \"strconv\"\n\nfunc Text(cents int) string { return strconv.Itoa(cents) }\n", "libs/fees/fees.go": fees,
			"e2e/a/a_test.go": "package a\n\nimport (\n\t\"testing\"\n\n\t_ \"" + prefix + "libs/fees\"\n\t_ \"" + prefix + "libs/money\"\n)\n\nfunc init() { println() }\n\nfunc TestOrder(t *testing.T) {}\n",
		}
		for name, text := range files {
			c.blobs[firstCommit+":"+name], c.tracked = text, c.tracked+name+"\x00"
			c.write(name, text)
		}
		c.write("libs/fees/fees.go", strings.Replace(fees, "import \"errors\"", "import (\n\t\"errors\"\n\n\t_ \""+prefix+"libs/money\"\n)", 1))
		dir, std := t.TempDir(), []string{"errors", "strconv", "testing"}
		for _, name := range std {
			if err := os.WriteFile(filepath.Join(dir, name+".go"), []byte("package "+name+"\n\nfunc init() { println() }\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		list := &goList{clone: c, answer: func(importPath string, _ bool, _ []string) *outsidePackage {
			if !slices.Contains(std, importPath) {
				return &outsidePackage{ImportPath: importPath, Incomplete: true}
			}
			return &outsidePackage{ImportPath: importPath, Dir: dir, GoFiles: []string{importPath + ".go"}}
		}}
		cfg := &testimpact.Config{ModulePrefix: prefix}
		cfg.Build.Constraints = testimpact.ConstraintsGate
		m := testimpact.Build(firstCommit, "e2e", nil, []testimpact.Recorded{{Test: testimpact.Test{Package: "e2e/a", Name: "TestOrder", Passed: true, Millis: 10}}}, map[string]testimpact.Package{"libs/fees": {}, "libs/money": {}})
		m.SetLinked(map[string][]string{"e2e/a": slices.Concat([]string{prefix + "e2e/a", prefix + "libs/fees", prefix + "libs/money"}, std, lacks)})
		plan := testimpact.Select(testimpact.Input{
			Module: "e2e", Config: cfg, Map: m, Tests: map[string][]string{"e2e/a": {"TestOrder"}, "e2e/new": {"TestNew"}},
			Source:  &trees{git: &git{ctx: t.Context(), root: c.root, programs: list}, root: c.root, base: firstCommit, cfg: cfg},
			Changes: []testimpact.Change{{Path: "libs/fees/fees.go", Status: 'M'}},
		})
		if len(plan.Picks) != 1 || plan.Picks[0].Package != "e2e/new" {
			t.Errorf("without %q the plan picks %v (%q), want the new test alone", lacks, plan.Picks, plan.PickReasons)
		}
		return list.asked
	}
	whole, lacking := asked(), asked("internal/gone")
	if want := []string{"[] errors strconv testing", "[race] errors strconv testing"}; !slices.Equal(whole, want) {
		t.Errorf("go list was asked %q, want %q", whole, want)
	}
	if want := []string{"[] errors internal/gone strconv testing", "[race] errors internal/gone strconv testing"}; !slices.Equal(lacking, want) {
		t.Errorf("without a package go list was asked %q, want %q", lacking, want)
	}
}

// Another module's package is read for every build that the tests may be run in:
// the files of all of them count, and where one cannot be told, none is.
func TestAnOutsidePackageIsReadForEveryBuildOfTheTests(t *testing.T) {
	t.Parallel()
	const kit = "example.com/kit"
	of := func(t *testing.T, change func(*testimpact.Config, *goList)) (*trees, *goList) {
		t.Helper()
		c := newClone(t)
		c.tracked = "go.work\x00libs/p/p.go\x00"
		c.write("go.work", "go 1.27\n")
		dir := t.TempDir()
		for _, name := range []string{"kit.go", "race.go"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("package kit // "+name+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		list := &goList{clone: c, answer: func(importPath string, cgo bool, tags []string) *outsidePackage {
			p := &outsidePackage{ImportPath: importPath, Dir: dir, GoFiles: []string{"kit.go"}, Deps: []string{"errors"}}
			if slices.Contains(tags, "race") {
				p.GoFiles, p.SFiles, p.Deps = append(p.GoFiles, "race.go"), []string{"race.s"}, append(p.Deps, "sync")
			}
			if slices.Contains(tags, "slow") {
				p.GoFiles = append(p.GoFiles, "slow.go")
			}
			if cgo {
				p.CgoFiles, p.CFiles = []string{"call.go"}, []string{"kit.c"}
			}
			return p
		}}
		cfg := &testimpact.Config{ModulePrefix: "example.com/repo/"}
		cfg.Build.Constraints, cfg.Build.Tags = testimpact.ConstraintsGate, []string{"gate"}
		if change != nil {
			change(cfg, list)
		}
		return &trees{git: &git{ctx: t.Context(), root: c.root, programs: list}, root: c.root, cfg: cfg}, list
	}
	for _, c := range []struct {
		name   string
		change func(*testimpact.Config, *goList)
		// asked are the builds, and files the kit's files; "" where nothing of it can be told.
		asked, files string
	}{
		{"with the race detector and without it", nil, "[gate], [gate,race]", "kit.go race.go race.s"},
		{"with cgo", func(cfg *testimpact.Config, _ *goList) { cfg.Build.Cgo = true }, "cgo [gate], cgo [gate,race]", "call.go kit.c kit.go race.go race.s"},
		{"with cgo and without it", func(cfg *testimpact.Config, _ *goList) { cfg.Build.Constraints = "" }, "[gate], cgo [gate], [gate,race], cgo [gate,race]", "call.go kit.c kit.go race.go race.s"},
		{"with the tags of a variant too", func(cfg *testimpact.Config, _ *goList) {
			cfg.Variants = []testimpact.Variant{{Name: "slow", Tags: []string{"slow"}}}
		}, "[gate], [gate,race], [gate,slow], [gate,slow,race]", "kit.go race.go race.s slow.go"},
		{"one build that cannot be told", func(_ *testimpact.Config, list *goList) {
			answer := list.answer
			list.answer = func(importPath string, cgo bool, tags []string) *outsidePackage {
				p := answer(importPath, cgo, tags)
				p.Incomplete = slices.Contains(tags, "race")
				return p
			}
		}, "[gate], [gate,race]", ""},
		{"no word of it", func(_ *testimpact.Config, list *goList) {
			list.answer = func(string, bool, []string) *outsidePackage { return nil }
		}, "[gate], [gate,race]", ""},
		{"a workspace that holds copies of the modules", func(_ *testimpact.Config, list *goList) {
			list.write("vendor/modules.txt", "## workspace\n")
		}, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			src, list := of(t, c.change)
			// The second time nothing is asked for again.
			for range 2 {
				linked, ok := src.Outside(kit)
				if want := []string{"errors", kit, "sync"}; ok != (c.files != "") || ok && !slices.Equal(linked, want) {
					t.Errorf("the kit links %q (%v), want %q", linked, ok, want)
				}
			}
			// Nor is the answer worked out again: a plan asks for the same package many times.
			first, _ := src.Outside(kit)
			if again, _ := src.Outside(kit); unsafe.SliceData(again) != unsafe.SliceData(first) {
				t.Errorf("what the kit links is worked out anew each time")
			}
			for _, one := range list.asked {
				if !strings.HasSuffix(one, "] "+kit) {
					t.Errorf("go list was asked %q, want for the kit alone", one)
				}
			}
			if got := strings.ReplaceAll(strings.Join(list.asked, ", "), "] "+kit, "]"); got != c.asked {
				t.Errorf("go list was asked for the builds %q, want %q", got, c.asked)
			}
			if c.files == "" {
				return
			}
			if got := strings.ReplaceAll(strings.Join(src.Files("/"+kit), " "), "/"+kit+"/", ""); got != c.files {
				t.Errorf("the kit holds %q, want %q", got, c.files)
			}
			if got := string(src.New("/" + kit + "/race.go")); got != "package kit // race.go\n" {
				t.Errorf("race.go of the kit reads %q", got)
			}
			if got := src.New("/" + kit + "/gone.go"); got != nil {
				t.Errorf("a file that is not there reads %q", got)
			}
		})
	}

	t.Run("until more are listed", func(t *testing.T) {
		t.Parallel()
		src, _ := of(t, func(_ *testimpact.Config, list *goList) { list.beside = kit })
		if linked, ok := src.Outside(kit); ok {
			t.Errorf("the kit links %q, want no answer yet", linked)
		}
		src.Outside("example.com/more")
		if linked, ok := src.Outside(kit); !ok || !slices.Equal(linked, []string{"errors", kit, "sync"}) {
			t.Errorf("the kit links %q (%v) once it is listed, want errors, the kit and sync", linked, ok)
		}
	})
}
