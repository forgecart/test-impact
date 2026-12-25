// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/scanner"
	"go/token"
	"slices"
	"strconv"
	"strings"
)

// CommentsOnly reports whether two versions of a Go file differ in their
// comments and their spacing alone: the same tokens in the same order,
// with the semicolons the ends of lines put among them, so that a line
// split or joined counts. The go command compiles both to the same code.
//
// A comment the go command reads is no comment here, and is compared as a
// token: a //go: directive (a build constraint, an embed pattern, a
// linkname), a // +build line, a //line or /*line directive, and cgo's
// //export and //extern. So is where it stands (placeOf), for a directive
// that shares its line with code is none, and fails the build. Every
// comment of a file that imports "C" in either version counts, for its
// preamble is C code. A version that is missing, does not scan or does not
// parse is never only comments, nor is one whose tests go vet stops for a
// comment (oldConstraints).
func CommentsOnly(old, updated []byte) bool {
	if old == nil || updated == nil {
		return false
	}
	before, ok := codeTokens(old)
	if !ok {
		return false
	}
	after, ok := codeTokens(updated)
	return ok && slices.Equal(before, after)
}

// codeTokens returns the old build constraints of a Go file and its tokens,
// each its kind and its text, with the comments the go command does not
// read left out; false for a file that does not scan or parse, that imports
// "C", or that go vet refuses for a comment (oldConstraints).
func codeTokens(src []byte) ([]string, bool) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, false
	}
	for _, spec := range file.Imports {
		if p, err := strconv.Unquote(spec.Path.Value); err != nil || p == "C" {
			return nil, false
		}
	}
	out, refused := oldConstraints(src, file)
	if refused {
		return nil, false
	}
	scanned := fset.AddFile("", fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(scanned, src, nil, scanner.ScanComments)
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			return out, true
		}
		if tok == token.COMMENT {
			if !readComment(lit) {
				continue
			}
			lit = placeOf(src, scanned.Offset(pos)) + " " + lit
		}
		// A semicolon the end of a line puts in has the text "\n", one
		// written out ";": the same code either way, but kept apart so that
		// a change of lines is seen.
		out = append(out, tok.String()+" "+lit)
	}
}

// readComment reports whether the go command, or cgo, reads a comment
// wherever it stands. It reads an old build constraint only above
// constraintsEnd (oldConstraints).
func readComment(text string) bool {
	for _, prefix := range []string{"//go:", "//line ", "/*line ", "//export ", "//extern "} {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}

// oldConstraints returns the old build constraints of a Go file (// +build),
// each as who reads it and its words: the go command, or go vet alone,
// which holds one against the //go:build line beside it. refused says that
// go vet, which go test runs on the package under test, refuses the file
// for where another comment speaks of a constraint: an old one where none
// is looked for, a line comment that names +build where one is, or a
// constraint on a line of its own between /* and */ (go vet's check
// buildtag). The tests of the file's own package then do not run at all.
func oldConstraints(src []byte, file *ast.File) (constraints []string, refused bool) {
	end := constraintsEnd(src)
	// open is where go vet looks for an old constraint: above the comments
	// that adjoin the package clause, and above any between /* and */. The
	// go command looks for one no further.
	open := true
	for _, group := range file.Comments {
		open = open && group.End()+1 < file.Package
		for _, comment := range group.List {
			switch {
			case strings.HasPrefix(comment.Text, "/*"):
				open = false
				_, lines, _ := strings.Cut(comment.Text, "\n")
				for line := range strings.Lines(lines) {
					refused = refused || constraint.IsGoBuild(line) || constraint.IsPlusBuild(line)
				}
			case !constraint.IsPlusBuild(comment.Text):
				refused = refused || open && strings.Contains(comment.Text, "+build")
			case !open:
				refused = true
			default:
				reader := "go vet:"
				if int(comment.Pos()-file.FileStart) < end {
					reader = "the go command:"
				}
				constraints = append(constraints, reader+strings.Join(strings.Fields(comment.Text[len("//"):]), " "))
			}
		}
	}
	return constraints, refused
}

// vetMayRefuse reports whether go vet may refuse a Go file for a comment where
// no build of the tests holds the file: its checks buildtag and directive read
// such a file too, and go test then runs no test of the package. They find no
// fault where the build line above the package clause is the one comment that
// speaks of a constraint or of a directive, and holds no tag that may be meant
// for a release of Go, nor in a file that does not parse.
func vetMayRefuse(src []byte) bool {
	file, err := parser.ParseFile(token.NewFileSet(), "", src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return false
	}
	lines, release := 0, false
	for _, group := range file.Comments {
		for _, comment := range group.List {
			if !strings.Contains(comment.Text, "go:") && !strings.Contains(comment.Text, "+build") {
				continue
			}
			line, err := constraint.Parse(comment.Text)
			if err != nil || !constraint.IsGoBuild(comment.Text) || comment.Pos() > file.Package {
				return true
			}
			lines++
			line.Eval(func(tag string) bool {
				release = release || strings.HasPrefix(tag, "go") || strings.HasPrefix(tag, "g1.")
				return false
			})
		}
	}
	return lines > 1 || release
}

// byteOrderMark may start a Go file. The go command leaves it out; to the
// compiler what follows it does not start its line.
var byteOrderMark = []byte("\ufeff")

// afterCode is the place of a comment that shares its line with code before
// it (placeOf), where the compiler takes no directive.
const afterCode = "after code"

// placeOf says where the comment at an offset of a file stands, in so far
// as the go command asks: at the start of its line, after spaces alone, or
// after code.
func placeOf(src []byte, at int) string {
	before := src[bytes.LastIndexByte(src[:at], '\n')+1 : at]
	switch {
	case len(before) == 0:
		return "at the start of its line"
	case len(bytes.TrimSpace(bytes.TrimPrefix(before, byteOrderMark))) == 0:
		return "after spaces"
	}
	return afterCode
}

// constraintsEnd returns the offset up to which the go command looks for old
// build constraints: the end of the last blank line among the blank lines
// and line comments a file starts with. What follows it is the package's
// documentation or code, and a comment between /* and */ ends the search as
// code does.
func constraintsEnd(src []byte) int {
	at := 0
	if bytes.HasPrefix(src, byteOrderMark) {
		at = len(byteOrderMark)
	}
	end := 0
	for line := range bytes.Lines(src[at:]) {
		at += len(line)
		switch line = bytes.TrimSpace(line); {
		case len(line) == 0:
			end = at
		case !bytes.HasPrefix(line, []byte("//")):
			return end
		}
	}
	return end
}
