// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"slices"
	"testing"

	"github.com/forgecart/test-impact"
)

// A //go: directive acts on what it stands before, and an old build
// constraint (// +build) only where the go command looks for one: moving
// either changes what is built, though not a word of the file does. What
// leaves every directive on its declaration, and every constraint in effect
// as it was, changes nothing.
func TestDiffGoCountsADirectiveWithWhatItActsOn(t *testing.T) {
	t.Parallel()
	const (
		imports = "package p\n\nimport _ \"embed\"\n\n"
		read    = "\nfunc Names() string { return names }\n\nfunc Other() string { return other }\n"
		// embeds embeds a file into the first of two variables.
		embeds  = imports + "//go:embed names.txt\nvar names string\n\nvar other string\n" + read
		grouped = imports + "var (\n\t//go:embed names.txt\n\tnames string\n\tother string\n)\n" + read
		// twice embeds one file into each of two variables, and another into the second.
		twice = "package p\n\nimport \"embed\"\n\n//go:embed names.txt\nvar other embed.FS\n\n//go:embed names.txt\n//go:embed more.txt\nvar names embed.FS\n"
		// constrained is one build's alone.
		constrained = "// Written by hand.\n\n// +build linux\n\n// Package p is one.\npackage p\n\nfunc init() {}\n"
		both        = "//go:build linux\n// +build linux\n\npackage p\n\nfunc init() {}\n"
		noinline    = "package p\n\n//go:noinline\nfunc A() int { return 1 }\n\nfunc B() int { return 2 }\n"
		linkname    = "package p\n\nimport _ \"unsafe\"\n\nfunc A() int { return 1 }\n\nfunc B() int { return 2 }\n"
		plain       = "package p\n\nfunc A() int { return 1 }\n"
	)
	const nothing, directive, constraint = "nothing", "a directive", "a constraint"
	cases := []struct {
		name, old, new string
		want           string
	}{
		{"an embed directive moved to another variable", embeds, edit(t, embeds, "//go:embed names.txt\n", "", "var other", "//go:embed names.txt\nvar other"), directive},
		{"moved to another variable of a group", grouped, edit(t, grouped, "\t//go:embed names.txt\n", "", "\tother string", "\t//go:embed names.txt\n\tother string"), directive},
		{"moved to a new variable", embeds, edit(t, embeds, "var names string", "var fresh string\n\nvar names string"), directive},
		{"the variable below it went, and it stands before the next", embeds, edit(t, embeds, "var names string\n\n", "", "return names", "return other"), directive},
		{"one of two moved to a variable that has the same", twice, edit(t, twice, "names.txt\nvar other", "names.txt\n//go:embed names.txt\nvar other", "names.txt\n//go:embed more.txt", "more.txt"), directive},
		{"a second name joined its variable, where the compiler refuses it", embeds, edit(t, embeds, "var names string\n\nvar other string", "var names, other string"), directive},
		{"moved behind the parenthesis of its group, where the compiler refuses it", grouped, edit(t, grouped, "(\n\t//go:embed", "( //go:embed"), directive},
		{"moved above its group, where the compiler refuses it", grouped, edit(t, grouped, "var (\n\t//go:embed names.txt\n", "//go:embed names.txt\nvar (\n"), directive},
		{"moved to the end of a line of code, where the compiler refuses it", embeds, edit(t, embeds, "\"embed\"\n\n//go:embed", "\"embed\" //go:embed"), directive},
		{"moved into a function, where the compiler refuses it", embeds, edit(t, embeds, "//go:embed names.txt\n", "", "{ return names }", "{\n\t//go:embed names.txt\n\treturn names\n}"), directive},
		{"moved to the end of the file, where the compiler refuses it", embeds, edit(t, embeds, "//go:embed names.txt\n", "") + "\n//go:embed names.txt\n", directive},
		{"a function's directive moved to another function", noinline, edit(t, noinline, "//go:noinline\n", "", "func B()", "//go:noinline\nfunc B()"), directive},
		{"a build constraint moved below the package clause, where the compiler refuses it", "//go:build linux\n\n" + plain, edit(t, plain, "package p\n", "package p\n\n//go:build linux\n"), directive},
		{"a build constraint moved above a new function, where the compiler refuses it", "//go:build linux\n\n" + plain, plain + "\n//go:build linux\nfunc B() int { return 2 }\n", directive},
		{"a build constraint a block comment came before on its line, where the compiler refuses it", "//go:build linux\n\n" + plain, "/* One. */ //go:build linux\n\n" + plain, directive},
		{"a generator's call moved behind code, where the compiler refuses it", plain + "\n//go:generate true\n", edit(t, plain, "package p\n", "package p //go:generate true\n"), directive},

		{"a variable renamed below its directive", embeds, edit(t, embeds, "var names", "var texts", "return names", "return texts"), nothing},
		{"a variable that moved with its directive", embeds, edit(t, embeds, "//go:embed names.txt\nvar names string\n\n", "") + "\n//go:embed names.txt\nvar names string\n", nothing},
		{"a group dissolved", grouped, embeds, nothing},
		{"a comment and a blank line between a directive and its variable", embeds, edit(t, embeds, "names.txt\n", "names.txt\n\n// names are the names.\n\n"), nothing},
		{"a function renamed below its directive", noinline, edit(t, noinline, "func A()", "func C()"), nothing},
		{
			"two functions with the same directive that changed places",
			"package p\n\n//go:noinline\nfunc A() int { return 1 }\n\n//go:noinline\nfunc B() int { return 2 }\n",
			"package p\n\n//go:noinline\nfunc B() int { return 2 }\n\n//go:noinline\nfunc A() int { return 1 }\n", nothing,
		},
		{"a generator's call that moved", edit(t, noinline, "//go:noinline", "//go:generate true"), edit(t, noinline, "//go:noinline\n", "", "func B()", "//go:generate true\nfunc B()"), nothing},
		{"a link name that moved", edit(t, linkname, "func B()", "//go:linkname A\nfunc B()"), edit(t, linkname, "func A()", "//go:linkname A\nfunc A()"), nothing},

		{"an old build constraint changed", constrained, edit(t, constrained, "+build linux", "+build darwin"), constraint},
		{"it went", constrained, edit(t, constrained, "// +build linux\n\n", ""), constraint},
		{"it came", edit(t, constrained, "// +build linux\n\n", ""), constrained, constraint},
		{"it lost the blank line below it, and is documentation", constrained, edit(t, constrained, "// +build linux\n\n", "// +build linux\n"), constraint},
		{"it got one, and is a constraint", edit(t, constrained, "// +build linux\n\n", "// +build linux\n"), constrained, constraint},
		{"a block comment came before it, after which it is none", constrained, "/* A licence. */\n\n" + constrained, constraint},
		{"it lost its blank line behind a byte order mark", "\ufeff// +build linux\n\n" + plain, "\ufeff// +build linux\n" + plain, constraint},
		{"it lost the blank line above a block comment, and is none", "// +build linux\n\n/* A licence. */\n\n" + plain, "// +build linux\n/* A licence. */\n\n" + plain, constraint},
		{"one that builds the same, which go vet refuses", "// +build ignore\n\n" + plain, "// +build !!ignore\n\n" + plain, constraint},
		{"one that says otherwise than the //go:build line, which go vet refuses", both, edit(t, both, "+build linux", "+build darwin"), constraint},
		{"the same where go vet alone reads it", "//go:build linux\n// +build linux\n/* A licence. */\n\n" + plain, "//go:build linux\n// +build darwin\n/* A licence. */\n\n" + plain, constraint},
		{"one that adjoins the package clause, which go vet refuses", plain, "// +build linux\n" + plain, constraint},
		{"one below a block comment, which go vet refuses", "/* A licence. */\n\n" + plain, "/* A licence. */\n\n// +build linux\n\n" + plain, constraint},
		{"a comment that names one above the package clause, which go vet refuses", plain, "// The +build line went.\n\n" + plain, constraint},
		{"one below the package clause, which go vet refuses", plain, plain + "\n// +build linux\n", constraint},
		{"one within a block comment, which go vet refuses", plain, plain + "\n/*\n// +build linux\n*/\n", constraint},
		{"a build constraint within a block comment, which go vet refuses", plain, plain + "\n/*\n//go:build linux\n*/\n", constraint},

		{"an old build constraint written without its space", constrained, edit(t, constrained, "// +build", "//+build"), nothing},
		{"a comment beside it", constrained, edit(t, constrained, "is one.", "is the one."), nothing},
		{"one that went from beside the //go:build line that stands for it", both, edit(t, both, "// +build linux\n", ""), nothing},
		{"the package's comment, which may name one", plain, "// Package p reads +build lines.\n" + plain, nothing},
		{"a comment that names one below a block comment", "/* A licence. */\n\n" + plain, "/* A licence. */\n\n// The +build line went.\n\n" + plain, nothing},
		{"a comment that names one below the package clause", plain, plain + "\n// The +build line went.\n", nothing},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			change := testimpact.DiffGo([]byte(c.old), []byte(c.new))
			got := nothing
			switch {
			case change.Directives && !change.Constraints && change.File:
				got = directive
			case change.Constraints && !change.Directives && change.File:
				got = constraint
			case change.Directives || change.Constraints || change.File:
				got = "more than one"
			}
			if got != c.want {
				t.Errorf("what changed is %s, want %s: %+v", got, c.want, change)
			}
		})
	}
}

// Where a landing changed the file too, a directive or a constraint counts
// that both the map's commit and the change's base have otherwise. One the
// change left as the base has it is the landing's alone.
func TestDiffGoLeavesALandingItsDirectivesAndConstraints(t *testing.T) {
	t.Parallel()
	const code = "package p\n\nfunc A() int { return 1 }\n\nfunc B() int { return 2 }\n\nfunc C() int { return 3 }\n"
	on := func(name string) string { return edit(t, code, "func "+name, "//go:noinline\nfunc "+name) }
	under := func(tag string) string { return "// +build " + tag + "\n\n" + code }
	cases := []struct {
		name                    string
		old, base, new          string
		directives, constraints bool
		landed                  []string
	}{
		{"a directive the landing moved", on("A"), on("B"), on("B"), false, false, []string{"its //go: directives"}},
		{"a directive the change moved", on("A"), on("A"), on("B"), true, false, nil},
		{"a directive both moved", on("A"), on("B"), on("C"), true, false, nil},
		{"a constraint the landing changed", under("linux"), under("darwin"), under("darwin"), false, false, []string{"its build constraints"}},
		{"a constraint the change changed", under("linux"), under("linux"), under("darwin"), false, true, nil},
		{"a constraint both changed", under("linux"), under("darwin"), under("windows"), false, true, nil},
	}
	for _, c := range cases {
		change, landed := testimpact.DiffFromBase([]byte(c.old), []byte(c.base), []byte(c.new))
		if change.Directives != c.directives || change.Constraints != c.constraints || change.File != (c.directives || c.constraints) {
			t.Errorf("%s: directives %v, constraints %v, file %v; want %v, %v and what either is", c.name, change.Directives, change.Constraints, change.File, c.directives, c.constraints)
		}
		if !slices.Equal(landed, c.landed) {
			t.Errorf("%s: landed %q, want %q", c.name, landed, c.landed)
		}
	}
}
