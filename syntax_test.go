// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"bytes"
	"fmt"
	"go/build"
	"io"
	"testing"

	"github.com/forgecart/test-impact"
)

// The tables of a package ask for the same files, of both trees: a text is
// parsed once for all of them, while it is among the last asked for.
func TestATextIsParsedOnceForAllWhoAsk(t *testing.T) {
	t.Parallel()
	source := func(n int) []byte { return fmt.Appendf(nil, "package p\n\nvar V%d = %d\n", n, n) }
	parse := testimpact.KeptSyntaxes()
	first, err := parse(source(1))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if again, err := parse(source(1)); err != nil || again != first {
		t.Errorf("the same text was parsed again (%v)", err)
	}
	if other, err := parse(source(2)); err != nil || other == first || other.Scope != nil {
		t.Errorf("another text: %v, the first one's file %v", err, other == first)
	}
	// A file that does not parse is one for all, too.
	broken := []byte("package p\n\nfunc {\n")
	if _, err := parse(broken); err == nil {
		t.Error("a broken file parses")
	}
	if _, err := parse(broken); err == nil {
		t.Error("a broken file parses the second time")
	}
	// It is kept as long as it is asked for, whatever comes between, and goes
	// once enough others were asked for since.
	large := append(source(3), bytes.Repeat([]byte("// words\n"), testimpact.RoundBytes/18)...)
	for n := range 6 {
		if _, err := parse(append(large, source(100 + n)[10:]...)); err != nil {
			t.Fatalf("parse a large file: %v", err)
		}
		if again, _ := parse(source(1)); again != first {
			t.Fatalf("after %d large files a text that is asked for all along was parsed again", n+1)
		}
	}
	for n := range 6 {
		if _, err := parse(append(large, source(200 + n)[10:]...)); err != nil {
			t.Fatalf("parse a large file: %v", err)
		}
	}
	if again, _ := parse(source(1)); again == first {
		t.Error("a text that nobody asked for is still kept behind the files of several rounds")
	}
	// Only a file that fits in a round is kept.
	for _, c := range []struct {
		size int
		kept bool
	}{{testimpact.RoundBytes, true}, {testimpact.RoundBytes + 1, false}} {
		text := append(source(4), bytes.Repeat([]byte("\n"), c.size-len(source(4)))...)
		one, err := parse(text)
		if err != nil {
			t.Fatalf("parse a file of %d bytes: %v", c.size, err)
		}
		if again, _ := parse(text); (again == one) != c.kept {
			t.Errorf("a file of %d bytes is kept: %v, want %v", c.size, again == one, c.kept)
		}
	}
}

// What the go command says of a file for one system it says for each, but for
// what the file's name and a constraint tell. everyBuild asks it once where
// neither can, and says what asking for every system says.
func TestAFileIsBuiltForEverySystemAsTheGoCommandSays(t *testing.T) {
	t.Parallel()
	every := func(file string, src []byte) bool {
		for _, on := range testimpact.CountedBuilds {
			ctx := build.Default
			ctx.GOOS, ctx.GOARCH, ctx.CgoEnabled, ctx.BuildTags = on[0], on[1], false, nil
			ctx.OpenFile = func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(src)), nil }
			if match, err := ctx.MatchFile("libs/p", file); err != nil || !match {
				return false
			}
		}
		return true
	}
	texts := []string{
		"package p\n",
		"// Package p is one.\npackage p\n\nimport \"fmt\"\n\nfunc init() { fmt.Println() }\n",
		"//+build linux\n\npackage p\n",
		"// +build linux\n\npackage p\n",
		"// +build linux darwin windows\n\npackage p\n",
		"//+build !plan9\n\npackage p\n",
		"//+build arm64\n\npackage p\n",
		"/*\n+build linux\n*/\n\npackage p\n",
		"package p\n\n// +build linux\n",
		"package p\n\nconst text = \"+build linux\"\n",
		"//go:build linux\n\npackage p\n",
		"package p\n\nimport \"C\"\n",
		"package p\n\nimport _ \"embed\"\n\n//go:embed \"a\nvar A string\n",
		"package p\n\nimport (\n",
		"package\n",
		"\ufeffpackage p\n",
		"",
	}
	names := []string{"p.go", "linux.go", "p_linux.go", "p_windows.go", "p_arm64.go", "p_darwin_arm64.go", "p_unix.go", "p_linux_x.go", "a_b_c.go", "p.linux.go", "p_plan9.go", "_p.go", ".p.go"}
	built := 0
	for _, name := range names {
		for _, text := range texts {
			want := every(name, []byte(text))
			if got := testimpact.EveryBuild("libs/p/"+name, []byte(text)); got != want {
				t.Errorf("%s with %q: built everywhere %v, the go command says %v", name, text, got, want)
			}
			if want {
				built++
			}
		}
	}
	if built == 0 || built == len(names)*len(texts) {
		t.Fatalf("%d of %d are built everywhere: the cases tell nothing apart", built, len(names)*len(texts))
	}
}
