// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bufio"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/forgecart/test-impact/internal/fail"
)

// Block is one block of a coverage profile: where it starts and ends in its
// file, and whether the test executed it.
type Block struct {
	// File is the file's path under the root.
	File string
	// Line and Column are where the block starts; EndLine and EndColumn
	// where it ends, the end itself left out.
	Line, Column       int
	EndLine, EndColumn int
	// Executed is whether its count is above zero.
	Executed bool
}

// ReadProfile reads a coverage profile as go test writes it ("mode: set",
// then "<import path>/<file>:<line>.<column>,<line>.<column> <statements>
// <count>") and hands each block of the workspace, whose import paths are
// cfg's (Config.PackageDir), to visit. A block of a package outside the
// workspace is left out.
func ReadProfile(r io.Reader, cfg *Config, visit func(Block)) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "mode:") || line == "" {
			continue
		}
		block, ok := parseBlock(line, cfg)
		if !ok {
			return fail.Newf(CodeProfile, "the coverage profile holds a line that is no block: %q", line)
		}
		if block.File == "" {
			continue
		}
		visit(block)
	}
	if err := scanner.Err(); err != nil {
		return fail.Wrap(err, CodeProfile, "read the coverage profile")
	}
	return nil
}

func parseBlock(line string, cfg *Config) (Block, bool) {
	colon := strings.LastIndexByte(line, ':')
	if colon < 0 {
		return Block{}, false
	}
	name, rest := line[:colon], line[colon+1:]
	fields := strings.Fields(rest)
	if len(fields) != 3 {
		return Block{}, false
	}
	start, end, ok := strings.Cut(fields[0], ",")
	if !ok {
		return Block{}, false
	}
	lineNo, column, ok1 := parsePlace(start)
	endLine, endColumn, ok2 := parsePlace(end)
	count, err := strconv.ParseInt(fields[2], 10, 64)
	if !ok1 || !ok2 || err != nil {
		return Block{}, false
	}
	file, inWorkspace := cfg.PackageDir(name)
	if !inWorkspace {
		return Block{}, true
	}
	return Block{File: file, Line: lineNo, Column: column, EndLine: endLine, EndColumn: endColumn, Executed: count > 0}, true
}

// parsePlace reads "<line>.<column>".
func parsePlace(text string) (line, column int, ok bool) {
	lineText, columnText, ok := strings.Cut(text, ".")
	if !ok {
		return 0, 0, false
	}
	line, err1 := strconv.Atoi(lineText)
	column, err2 := strconv.Atoi(columnText)
	return line, column, err1 == nil && err2 == nil
}

// span is a function's extent in its file.
type span struct {
	name                 string
	fromLine, fromColumn int
	toLine, toColumn     int
	// from and to are the same extent as offsets into the file.
	from, to int
}

// FileFuncs are the functions of one Go file by where they stand, so that a
// block of a coverage profile finds the function it belongs to, and the
// tokens of the function it spans (Place).
type FileFuncs struct {
	spans []span
	// src is the file; lines and tokens are read from it when the first
	// block is placed (layout).
	src    []byte
	lines  []int
	tokens tokens
	laid   bool
}

// ParseFuncs reads the functions of a Go file. A file that does not parse
// has none: its blocks then all belong to VarsFunc.
func ParseFuncs(src []byte) *FileFuncs {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", src, parser.SkipObjectResolution)
	if err != nil || file == nil {
		return &FileFuncs{}
	}
	funcs := &FileFuncs{src: src}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		from, to := fset.Position(fn.Pos()), fset.Position(fn.End())
		funcs.spans = append(funcs.spans, span{
			name: funcName(fn), fromLine: from.Line, fromColumn: from.Column, toLine: to.Line, toColumn: to.Column,
			from: from.Offset, to: to.Offset,
		})
	}
	sort.Slice(funcs.spans, func(i, j int) bool { return funcs.spans[i].fromLine < funcs.spans[j].fromLine })
	return funcs
}

// Names returns the names of the file's functions, VarsFunc among them: a
// function literal of a package-level variable may be executed too.
func (f *FileFuncs) Names() []string {
	names := []string{VarsFunc}
	for _, s := range f.spans {
		names = append(names, s.name)
	}
	return names
}

// At returns the name of the function that holds the position, or VarsFunc
// for a position outside every function.
func (f *FileFuncs) At(line, column int) string {
	for _, s := range f.spans {
		after := line > s.fromLine || line == s.fromLine && column >= s.fromColumn
		before := line < s.toLine || line == s.toLine && column <= s.toColumn
		if after && before {
			return s.name
		}
	}
	return VarsFunc
}

// funcName names a function declaration: "Name", or "Type.Name" for a
// method, the receiver's type without its pointer or its type parameters.
func funcName(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return fn.Name.Name
	}
	return typeName(fn.Recv.List[0].Type) + "." + fn.Name.Name
}

func typeName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return typeName(t.X)
	case *ast.ParenExpr:
		return typeName(t.X)
	case *ast.IndexExpr:
		return typeName(t.X)
	case *ast.IndexListExpr:
		return typeName(t.X)
	case *ast.Ident:
		return t.Name
	}
	return "?"
}
