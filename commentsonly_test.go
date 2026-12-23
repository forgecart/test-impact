// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"testing"

	"github.com/forgecart/test-impact"
)

// Two versions of a Go file are only comments apart where the go command
// builds the same code from both: what it reads of a comment, a directive,
// a build constraint or cgo's preamble, counts, and so does where a line
// ends. So does a comment that go vet, which go test runs, may refuse.
func TestAGoFileIsOnlyCommentsApartWhenItsCodeIsTheSame(t *testing.T) {
	t.Parallel()
	const file = "// Package steps runs the steps.\npackage steps\n\n// Run runs one.\nfunc Run() int {\n\treturn 1\n}\n"
	cases := []struct {
		name    string
		updated string
		want    bool
	}{
		{"the same file", file, true},
		{"a comment changed", "// Package steps runs every step.\npackage steps\n\n// Run runs one.\nfunc Run() int {\n\treturn 1\n}\n", true},
		{"a comment came", "// Package steps runs the steps.\npackage steps\n\n// Run runs one.\nfunc Run() int {\n\t// One, always.\n\treturn 1 /* the one */\n}\n", true},
		{"a comment went", "package steps\n\nfunc Run() int {\n\treturn 1\n}\n", true},
		{"blank lines and spaces", "// Package steps runs the steps.\npackage steps\n\n\n// Run runs one.\nfunc   Run() int {\n\n\treturn  1\n}\n", true},
		{"a block comment across lines between two tokens of a line", "// Package steps runs the steps.\npackage steps\n\n// Run runs one.\nfunc Run() int {\n\treturn /* the\n\tone */ 1\n}\n", false},
		{"the code", "// Package steps runs the steps.\npackage steps\n\n// Run runs one.\nfunc Run() int {\n\treturn 2\n}\n", false},
		{"a line split where the end of a line puts in a semicolon", "// Package steps runs the steps.\npackage steps\n\n// Run runs one.\nfunc Run() int {\n\treturn\n\t1\n}\n", false},
		{"a build constraint came", "//go:build linux\n\n// Package steps runs the steps.\npackage steps\n\n// Run runs one.\nfunc Run() int {\n\treturn 1\n}\n", false},
		{"an old build constraint came", "// +build linux\n\n// Package steps runs the steps.\npackage steps\n\n// Run runs one.\nfunc Run() int {\n\treturn 1\n}\n", false},
		{"a directive came", "// Package steps runs the steps.\npackage steps\n\n// Run runs one.\n//\n//go:noinline\nfunc Run() int {\n\treturn 1\n}\n", false},
		{"a line directive came", "// Package steps runs the steps.\npackage steps\n\n// Run runs one.\nfunc Run() int {\n//line steps.go:90\n\treturn 1\n}\n", false},
		{"an export came", "// Package steps runs the steps.\npackage steps\n\n//export Run\nfunc Run() int {\n\treturn 1\n}\n", false},
		{"no longer parses", "// Package steps runs the steps.\npackage steps\n\nfunc Run() int {\n", false},
	}
	for _, c := range cases {
		if got := testimpact.CommentsOnly([]byte(file), []byte(c.updated)); got != c.want {
			t.Errorf("%s: CommentsOnly = %v, want %v", c.name, got, c.want)
		}
		if got := testimpact.CommentsOnly([]byte(c.updated), []byte(file)); got != c.want {
			t.Errorf("%s, the other way: CommentsOnly = %v, want %v", c.name, got, c.want)
		}
	}
	const embeds = "package steps\n\nimport \"embed\"\n\n//go:embed texts\nvar texts embed.FS\n"
	const constrained = "// +build linux\n\n// Package steps runs the steps.\npackage steps\n"
	const code = "package steps\n\nfunc Run() int { return 1 }\n"
	for _, c := range []struct {
		name, old, updated string
		want               bool
	}{
		{"a comment beside a directive", embeds, "package steps\n\nimport \"embed\"\n\n// texts are the texts.\n//\n//go:embed texts\nvar texts embed.FS // read once\n", true},
		{"a directive moved to the end of a line of code, where it is none", embeds, "package steps\n\nimport \"embed\" //go:embed texts\nvar texts embed.FS\n", false},
		{"a line directive that no longer starts its line, where it is none", "package steps\n\n//line steps.go:9\nvar texts int\n", "package steps\n\n\t//line steps.go:9\nvar texts int\n", false},
		{"a comment beside an old build constraint", constrained, "// Written by hand.\n// +build linux\n\n// Package steps runs all steps.\npackage steps\n", true},
		{"a blank line after a build constraint", "//go:build linux\npackage steps\n", "//go:build linux\n\npackage steps\n", true},
		{"an old build constraint that became documentation", constrained, "// +build linux\n// Package steps runs the steps.\npackage steps\n", false},
		{"an old build constraint that became documentation, below a blank line", "// Written by hand.\n\n// +build linux\n\npackage steps\n", "// Written by hand.\n\n// +build linux\npackage steps\n", false},
		{"an old build constraint a block comment came before, after which it is none", constrained, "/* Written by hand. */\n\n// +build linux\n\n// Package steps runs the steps.\npackage steps\n", false},
		{"an old build constraint written without its space", "//+build linux\n\npackage steps\n", "//+build darwin\n\npackage steps\n", false},
		{"a comment beside one written without its space", "//+build linux\n\npackage steps\n", "//+build linux\n\n// Package steps runs the steps.\npackage steps\n", true},
		{"a directive moved behind the parenthesis of a group, where it is none", "package steps\n\nimport _ \"embed\"\n\nvar (\n\t//go:embed texts\n\ttexts string\n)\n", "package steps\n\nimport _ \"embed\"\n\nvar ( //go:embed texts\n\ttexts string\n)\n", false},
		{"a build constraint a block comment came before on its line, where it is none", "//go:build linux\n\npackage steps\n", "/* Written by hand. */ //go:build linux\n\npackage steps\n", false},
		{"a line directive within a line", "package steps\n\nfunc Run() int { return /*line steps.go:9*/ 1 }\n", "package steps\n\nfunc Run() int { return /*line steps.go:90*/ 1 }\n", false},
		{"an extern of gccgo", "package steps\n\n//extern puts\nfunc puts(text *byte) int\n", "package steps\n\n//extern fputs\nfunc puts(text *byte) int\n", false},
		{"a comment that is no UTF-8, which does not compile", code, code + "\n// \xff\n", false},
		{"a comment beside an old build constraint behind a byte order mark", "\ufeff" + constrained, "\ufeff// +build linux\n\n// Package steps runs all steps.\npackage steps\n", true},
		{"an old build constraint behind a byte order mark that became documentation", "\ufeff// +build linux\n\npackage steps\n", "\ufeff// +build linux\npackage steps\n", false},
		{"a build constraint behind a byte order mark, then behind a block comment, where it is none", "\ufeff//go:build linux\n\npackage steps\n", "/* Written by hand. */ //go:build linux\n\npackage steps\n", false},
		{"a comment above the package clause that names an old build constraint, which go vet refuses", code, "// The +build line went.\n\n" + code, false},
		{"the same below a block comment, where go vet reads none", "/* Written by hand. */\n\n" + code, "/* Written by hand. */\n\n// The +build line went.\n\n" + code, true},
		{"the same below the package clause, where go vet reads none", code, code + "\n// The +build line went.\n", true},
		{"the package's comment names one, which go vet takes", code, "// Package steps reads +build lines.\n" + code, true},
		{"an old build constraint below the package clause, which go vet refuses", code, code + "\n// +build linux\n", false},
		{"a build constraint within a block comment, which go vet refuses", code, code + "\n/*\n//go:build linux\n*/\n", false},
		{"an old one within a block comment, which go vet refuses", code, code + "\n/*\n// +build linux\n*/\n", false},
		{"an old one above a block comment that became the package's, which go vet refuses", "// +build linux\n/* Written by hand. */\n\n" + code, "// +build linux\n/* Written by hand. */\n" + code, false},
	} {
		if got := testimpact.CommentsOnly([]byte(c.old), []byte(c.updated)); got != c.want {
			t.Errorf("%s: CommentsOnly = %v, want %v", c.name, got, c.want)
		}
		if got := testimpact.CommentsOnly([]byte(c.updated), []byte(c.old)); got != c.want {
			t.Errorf("%s, the other way: CommentsOnly = %v, want %v", c.name, got, c.want)
		}
	}
	const cgo = "package steps\n\n// #include <stdio.h>\nimport \"C\"\n\nfunc Run() int { return 1 }\n"
	for _, c := range []struct{ name, old, updated string }{
		{"a comment of a file that imports C, whose preamble is C code", cgo, "package steps\n\n// #include <stdlib.h>\nimport \"C\"\n\nfunc Run() int { return 1 }\n"},
		{"a file that came", "", file},
		{"a file that went", file, ""},
	} {
		var old, updated []byte
		if c.old != "" {
			old = []byte(c.old)
		}
		if c.updated != "" {
			updated = []byte(c.updated)
		}
		if testimpact.CommentsOnly(old, updated) {
			t.Errorf("%s: CommentsOnly = true, want false", c.name)
		}
	}
}
