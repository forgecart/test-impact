// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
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
// parse is never only comments.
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
// that does not scan or parse, or that imports "C".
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
	scanned := fset.AddFile("", fset.Base(), len(src))
	failed := false
	var s scanner.Scanner
	s.Init(scanned, src, func(token.Position, string) { failed = true }, scanner.ScanComments)
	var out []string
	for {
		pos, tok, lit := s.Scan()
		switch {
		case tok == token.EOF:
			return out, !failed
		case tok == token.COMMENT && !readComment(lit):
			continue
		case tok == token.COMMENT:
			lit = placeOf(src, scanned.Offset(pos)) + " " + lit
		}
		// A semicolon the end of a line puts in has the text "\n", one
		// written out ";": the same code either way, but kept apart so that
		// a change of lines is seen.
		out = append(out, tok.String()+" "+lit)
	}
}

// readComment reports whether the go command, or cgo, reads a comment.
func readComment(text string) bool {
	for _, prefix := range []string{"//go:", "// +build", "//line ", "/*line ", "//export ", "//extern "} {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}

// placeOf says where the comment at an offset of a file stands, in so far as
// the go command asks: at the start of its line, after spaces alone, or
// after code; and, for what an old build constraint is (// +build), whether
// a blank line follows the line comments it stands among, without which it
// is the package's documentation.
func placeOf(src []byte, at int) string {
	place := "at the start of its line"
	if before := src[bytes.LastIndexByte(src[:at], '\n')+1 : at]; len(bytes.TrimSpace(before)) > 0 {
		place = "after code"
	} else if len(before) > 0 {
		place = "after spaces"
	}
	if !bytes.HasPrefix(src[at:], []byte("// +build")) {
		return place
	}
	for line := range bytes.Lines(src[at:]) {
		switch line = bytes.TrimSpace(line); {
		case len(line) == 0:
			return place + ", before a blank line"
		case !bytes.HasPrefix(line, []byte("//")):
			return place
		}
	}
	return place
}
