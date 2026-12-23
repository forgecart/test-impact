// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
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
// preamble is C code, and so does every comment of a file that holds one go
// vet may refuse (vetReads). A version that is missing, does not scan or
// does not parse is never only comments.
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

// codeTokens returns a Go file's tokens, each its kind and its text, with
// the comments the go command does not read left out; false for a file
// that does not scan or parse, that imports "C", or that holds a comment go
// vet may refuse.
func codeTokens(src []byte) ([]string, bool) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", src, parser.ImportsOnly|parser.SkipObjectResolution)
	if err != nil {
		return nil, false
	}
	for _, spec := range file.Imports {
		if p, err := strconv.Unquote(spec.Path.Value); err != nil || p == "C" {
			return nil, false
		}
	}
	clause, constraints := int(file.Package-file.FileStart), constraintsEnd(src)
	scanned := fset.AddFile("", fset.Base(), len(src))
	failed := false
	var s scanner.Scanner
	s.Init(scanned, src, func(token.Position, string) { failed = true }, scanner.ScanComments)
	var out []string
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			return out, !failed
		}
		if tok == token.COMMENT {
			at := scanned.Offset(pos)
			switch {
			case readComment(lit), at < constraints && constraint.IsPlusBuild(lit):
				lit = placeOf(src, at) + " " + lit
			case vetReads(lit, at < clause):
				return nil, false
			default:
				continue
			}
		}
		// A semicolon the end of a line puts in has the text "\n", one
		// written out ";": the same code either way, but kept apart so that
		// a change of lines is seen.
		out = append(out, tok.String()+" "+lit)
	}
}

// readComment reports whether the go command, or cgo, reads a comment
// wherever it stands. An old build constraint (// +build) is one only above
// constraintsEnd.
func readComment(text string) bool {
	for _, prefix := range []string{"//go:", "//line ", "/*line ", "//export ", "//extern "} {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}

// vetReads reports whether go vet, which go test runs on the package under
// test, may refuse a comment that is no build constraint and that the go
// command does not read, for what it says of one: an old constraint where
// none is looked for, a line comment above the package clause that names
// +build, and a constraint on a line of its own between /* and */. Which of
// them it does refuse hangs on the comments around them and on its version.
func vetReads(text string, aboveClause bool) bool {
	if within, ok := strings.CutPrefix(text, "/*"); ok {
		for line := range strings.Lines(within) {
			if constraint.IsGoBuild(line) || constraint.IsPlusBuild(line) {
				return true
			}
		}
		return false
	}
	return constraint.IsPlusBuild(text) || aboveClause && strings.Contains(text, "+build")
}

// byteOrderMark may start a Go file. The go command leaves it out; to the
// compiler what follows it does not start its line.
var byteOrderMark = []byte("\ufeff")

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
	return "after code"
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
