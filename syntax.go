// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"go/ast"
	"go/parser"
	"go/token"
)

// syntaxes keeps the Go files parsed last, by their text. What a selection
// asks of a package (the names it declares, its struct types, the methods of
// its interface types, what a pure initialiser may use) is read table by
// table, for the map's commit and for the tree under test, from the same
// files, of which nearly all have one text in both: each is parsed once for
// all of them.
//
// A tree of syntax takes many times the memory of its text, so only the files
// of the last packages asked for are kept: once the files of the current
// round hold roundBytes of text, those of the round before go, but for the
// ones asked for again. A file with more text than that is not kept: what is
// kept never holds more text than two rounds do, whatever the files are.
//
// A nil *syntaxes keeps nothing, and parses each file anew.
type syntaxes struct {
	round, before map[string]parsedGo
	bytes         int
}

// roundBytes is how much text one round of syntaxes holds.
const roundBytes = 2 << 20

// parsedGo is a parsed Go file, or why it does not parse.
type parsedGo struct {
	file *ast.File
	err  error
}

// parse parses a Go file, its comments and the resolution of its names left
// out. The file is shared by all who parse the same text: nobody may change
// it.
func (p *syntaxes) parse(src []byte) (*ast.File, error) {
	if p == nil || len(src) > roundBytes {
		return parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution)
	}
	if read, ok := p.round[string(src)]; ok {
		return read.file, read.err
	}
	read, ok := p.before[string(src)]
	if !ok {
		read.file, read.err = (*syntaxes)(nil).parse(src)
	}
	if p.bytes += len(src); p.round == nil || p.bytes > roundBytes {
		p.round, p.before, p.bytes = map[string]parsedGo{}, p.round, len(src)
	}
	p.round[string(src)] = read
	return read.file, read.err
}
