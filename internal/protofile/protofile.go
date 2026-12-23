// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

// Package protofile reads a .proto file as far as test selection asks of
// one: the statements it is made of, the files it imports, and the Go
// package its generated code goes to.
//
// It knows the form of the language and not its meaning: it resolves no name
// and checks no rule of the compiler. A file whose form it does not know for
// certain is refused, never read in part, so that a caller takes its widest
// answer and not a wrong one.
package protofile

import (
	"bytes"
	"strings"
)

// File is a .proto file, read whole.
type File struct {
	// Statements are its statements, in order.
	Statements []Statement
	// Imports are the files it imports, however it does (public, weak,
	// option), by the names it gives them.
	Imports []string
	// GoPackage is the value of its option go_package, "<import path>" or
	// "<import path>;<name>"; "" where it has none.
	GoPackage string
}

// Statement is one statement, without its comments and its spacing. An
// empty one (";") is left out.
type Statement struct {
	// Tokens are its words, numbers, strings (as written, with their
	// quotes) and signs, up to the ";" that ends it or the "{" that opens
	// its body. The value of an option in braces is among them, braces and
	// all.
	Tokens []string
	// Body holds the statements between the braces of one that has a body;
	// Block is set for such a one, an empty body's too.
	Body  []Statement
	Block bool
}

// Parse reads a .proto file, and returns false for one it cannot read for
// certain: a character, a string or a comment that ends nowhere, braces that
// do not match, a statement of a kind it does not know at the top of the
// file, an import or a go_package that is no plain string.
func Parse(src []byte) (File, bool) {
	tokens, ok := scan(src)
	if !ok {
		return File{}, false
	}
	r := reader{tokens: tokens}
	var file File
	if file.Statements, ok = r.statements(true); !ok {
		return File{}, false
	}
	for _, s := range file.Statements {
		var body, known bool
		switch s.Tokens[0] {
		case "message", "enum", "service", "extend", "export", "local":
			body, known = true, true
		case "syntax", "edition", "package":
			known = true
		case "option":
			known = true
			if len(s.Tokens) > 2 && s.Tokens[1] == "go_package" && s.Tokens[2] == "=" {
				value, ok := text(s.Tokens[3:])
				if !ok || value == "" || file.GoPackage != "" {
					return File{}, false
				}
				file.GoPackage = value
			}
		case "import":
			names := s.Tokens[1:]
			if len(names) > 0 && (names[0] == "public" || names[0] == "weak" || names[0] == "option") {
				names = names[1:]
			}
			name, ok := text(names)
			known = ok && name != ""
			file.Imports = append(file.Imports, name)
		}
		if !known || s.Block != body {
			return File{}, false
		}
	}
	return file, true
}

// text returns the string that string tokens standing side by side make, and
// false for anything else, an escape among them.
func text(tokens []string) (string, bool) {
	var b strings.Builder
	for _, token := range tokens {
		if token[0] != '"' && token[0] != '\'' || strings.Contains(token, `\`) {
			return "", false
		}
		b.WriteString(token[1 : len(token)-1])
	}
	return b.String(), len(tokens) > 0
}

// scan splits a file into its tokens, and returns false for one that holds
// something that is no token.
func scan(src []byte) ([]string, bool) {
	src = bytes.TrimPrefix(src, []byte("\ufeff"))
	var out []string
	for i := 0; i < len(src); {
		start := i
		switch c := src[i]; {
		case strings.IndexByte(" \t\n\v\f\r", c) >= 0:
			i++
			continue
		case bytes.HasPrefix(src[i:], []byte("//")):
			end := bytes.IndexByte(src[i:], '\n')
			if end < 0 {
				return out, true
			}
			i += end
			continue
		case bytes.HasPrefix(src[i:], []byte("/*")):
			end := bytes.Index(src[i+2:], []byte("*/"))
			if end < 0 {
				return nil, false
			}
			i += 2 + end + 2
			continue
		case c == '"' || c == '\'':
			for i++; i < len(src) && src[i] != c; i++ {
				if src[i] == '\n' {
					return nil, false
				}
				if src[i] == '\\' {
					i++
				}
			}
			if i++; i > len(src) {
				return nil, false
			}
		case wordByte(c):
			for i < len(src) && wordByte(src[i]) {
				i++
			}
		case strings.IndexByte("{}()[]<>=;,.:+-/", c) >= 0:
			i++
		default:
			return nil, false
		}
		out = append(out, string(src[start:i]))
	}
	return out, true
}

// wordByte reports whether c is part of a name or a number.
func wordByte(c byte) bool {
	return c == '_' || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// reader reads the statements of a file from its tokens.
type reader struct {
	tokens []string
	at     int
}

// statements reads those of the file (top), or of the body it stands in, up
// to the "}" that closes it.
func (r *reader) statements(top bool) ([]Statement, bool) {
	var out []Statement
	for r.at < len(r.tokens) {
		switch r.tokens[r.at] {
		case ";":
			r.at++
			continue
		case "}":
			r.at++
			return out, !top
		}
		s, ok := r.statement()
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, top
}

// statement reads one. A "{" opens its body, but for one that follows an "="
// or stands in brackets, which opens the value of an option.
func (r *reader) statement() (Statement, bool) {
	var s Statement
	var closers []string
	for r.at < len(r.tokens) {
		token := r.tokens[r.at]
		r.at++
		closer := ""
		if len(closers) > 0 {
			closer = closers[len(closers)-1]
		}
		switch token {
		case ";":
			if closer == "" {
				return s, true
			}
			if closer != "}" {
				return s, false
			}
		case "(":
			closers = append(closers, ")")
		case "[":
			closers = append(closers, "]")
		case "{":
			if closer == "" && (len(s.Tokens) == 0 || s.Tokens[len(s.Tokens)-1] != "=") {
				s.Block = true
				var ok bool
				s.Body, ok = r.statements(false)
				return s, ok && len(s.Tokens) > 0
			}
			closers = append(closers, "}")
		case ")", "]", "}":
			if token != closer {
				return s, false
			}
			closers = closers[:len(closers)-1]
		}
		s.Tokens = append(s.Tokens, token)
	}
	return s, false
}
