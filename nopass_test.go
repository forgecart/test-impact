// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"cmp"
	"fmt"
	"go/build"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// A test file that no pass of the tests builds, for its build line or the system
// in its name, is in no test binary: what it holds reaches no test. Each of these
// files has an init function, which would reach every test of the package.
func TestATestFileThatNoPassBuildsReachesNoTest(t *testing.T) {
	t.Parallel()
	const (
		body  = "package shop\n\nimport \"testing\"\n\nfunc init() { println() }\n\nfunc TestWhole(t *testing.T) { t.Log() }\n"
		below = "package shop\n\n//go:build other\n\nfunc helper() {}\n"
		other = "package shop\n\nimport \"testing\"\n\nfunc init() { println(1) }\n\nfunc TestWhole(t *testing.T) { t.Log(1) }\n"
		whole = "//go:build whole\n\n"
	)
	later := fmt.Sprintf("//go:build go1.%d\n\n", len(build.Default.ReleaseTags)+1)
	cases := []struct {
		name string
		// file is whole_test.go where it is not given; old, base and updated
		// are its text at the map's commit, where a landing left it ("" for no
		// landing) and in the tree under test, "" where it is not there.
		file, old, base, updated string
		set                      func(cfg *testimpact.Config)
		// want says that every test of the package runs, and vet that the
		// cheapest does, for go vet may refuse the file.
		want, vet bool
	}{
		{name: "one that came", updated: whole + body},
		{name: "one that went", old: whole + body},
		{name: "one that changed", old: whole + body, updated: whole + other},
		{name: "one whose build line changed to another that no pass sets", old: whole + body, updated: "//go:build !linux && all\n\n" + body},
		{name: "one that a landing brought", base: whole + body, updated: whole + other},
		{name: "one for another system", file: "whole_plan9_test.go", updated: body},
		{name: "one that the go command leaves out", file: "_whole_test.go", updated: body},
		{name: "one with a helper of the name that another file has", updated: whole + "package shop\n\nfunc helper() int { return 3 }\n"},
		{name: "one that does not parse, which go vet passes over", updated: whole + "package shop\n\n//go:build other\n\nfunc helper( {}\n"},
		{name: "one that went, which go vet refused", old: whole + below},

		{name: "one with a build line below its package clause", updated: whole + below, vet: true},
		{name: "one for another system with such a line", file: "whole_plan9_test.go", updated: below, vet: true},
		{name: "one that got such a line", old: whole + body, updated: whole + body + "\n//go:build other\n", vet: true},
		{name: "one with an old build line beside the new", updated: "//go:build whole\n// +build other\n\n" + body, vet: true},
		{name: "one with a setting of the runtime below its package clause", updated: whole + body + "\n//go:debug panicnil=1\n", vet: true},
		{name: "one whose build line names a release that Go has not", updated: "//go:build whole && go1.27.1\n\n" + body, vet: true},

		{name: "one that every pass builds", updated: body, want: true},
		{name: "one that the tests' system builds", file: "whole_" + build.Default.GOOS + "_test.go", updated: body, want: true},
		{name: "one with a tag of the plain pass", updated: whole + body, set: func(cfg *testimpact.Config) { cfg.Build.Tags = []string{"whole"} }, want: true},
		{name: "one with a tag of a variant", updated: whole + body, set: func(cfg *testimpact.Config) {
			cfg.Variants = []testimpact.Variant{{Name: "whole", Tags: []string{"whole"}}}
		}, want: true},
		{name: "one with the tag of go test -race", updated: "//go:build race\n\n" + body, want: true},
		{name: "one with the tag of cgo", updated: "//go:build cgo\n\n" + body, want: true},
		{name: "one for a later release of Go", updated: later + body, want: true},
		{name: "one with the tag of an experiment of Go", updated: "//go:build goexperiment.none\n\n" + body, want: true},
		{name: "one with the tag of a kind of processor", updated: "//go:build whole || amd64.v9\n\n" + body, want: true},
		{name: "one that got its build line", old: body, updated: whole + body, want: true},
		{name: "one that lost its build line", old: whole + body, updated: body, want: true},
		{name: "one that a landing gave a build line, which the change took", old: whole + body, base: whole + other, updated: other, want: true},
		{name: "one that a landing took a build line from, which the change gave back", old: whole + body, base: body, updated: whole + other, want: true},
		{name: "one where every test file counts", updated: whole + body, set: func(cfg *testimpact.Config) { cfg.Build.Constraints = testimpact.ConstraintsAll }, want: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			file := "e2e/shop/" + cmp.Or(c.file, "whole_test.go")
			tree := func(text string) map[string]string { return treeWith(shopTree(), map[string]string{file: text}) }
			old, base, updated := tree(c.old), tree(cmp.Or(c.base, c.old)), tree(c.updated)
			in := shopInput(t, shopLinked, old, updated)
			in.Source = baseSource{source{old: old, updated: updated}, base}
			in.Changes, in.Since = differing(base, updated, old), differing(old, base, old)
			if c.set != nil {
				c.set(in.Config)
			}
			got, reasons, plan := shopPicks(t, in)
			note := slices.ContainsFunc(plan.Notes, func(note string) bool {
				return strings.HasPrefix(note, file+" changed, and no pass of the tests builds it, before the change or after it")
			})
			if c.want {
				if !slices.Equal(got, everyShopTest) || note {
					t.Errorf("picked %q (%q), notes %q, want every test of the package", got, reasons, plan.Notes)
				}
				return
			}
			if c.vet {
				why := "go vet, which go test runs on a package, may refuse " + file + " for a comment, though no pass of the tests builds it, and no test of the package runs then: the cheapest"
				if !slices.Equal(got, []string{"TestFour"}) || reasons["TestFour"] != why || !note {
					t.Errorf("picked %q (%q), notes %q, want TestFour because %q, and the note that no pass builds it", got, reasons, plan.Notes, why)
				}
				return
			}
			if len(got) != 0 || !note || !slices.Equal(plan.Unreached, []string{file}) {
				t.Errorf("picked %q (%q), notes %q, unreached %q; want none, and the note that no pass builds it", got, reasons, plan.Notes, plan.Unreached)
			}
		})
	}
}

// A test that listed the directory of such a file finds it, whichever build it
// is of.
func TestATestThatListsADirectoryFindsATestFileThatNoPassBuilds(t *testing.T) {
	t.Parallel()
	const file = "e2e/shop/whole_test.go"
	updated := treeWith(shopTree(), map[string]string{file: "//go:build whole\n\npackage shop\n\nfunc init() { println() }\n"})
	in := shopInput(t, shopLinked, shopTree(), updated)
	for i := range in.Map.Tests {
		if in.Map.Tests[i].Name == "TestBare" {
			in.Map.Tests[i].Read = []string{"e2e/shop/"}
		}
	}
	plan := besideNew(t, in)
	if got, reasons := picked(plan); !slices.Equal(got, []string{"TestBare"}) {
		t.Errorf("picked %q (%q), want the test that listed the directory alone", got, reasons)
	}
}
