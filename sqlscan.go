// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import "strings"

// sqlKind is the kind of a token of SQL text.
type sqlKind int

const (
	// tokWord is an unquoted identifier or key word; text is lower case.
	tokWord sqlKind = iota
	// tokQuoted is a quoted identifier; text is the name as written.
	tokQuoted
	// tokString is a string constant, dollar-quoted ones included; text is
	// its content.
	tokString
	// tokNumber is a number.
	tokNumber
	// tokPunct is anything else: one character, or "::".
	tokPunct
)

// sqlToken is one token of SQL text.
type sqlToken struct {
	kind sqlKind
	text string
}

// is reports whether the token is the key word.
func (t sqlToken) is(word string) bool { return t.kind == tokWord && t.text == word }

// punct reports whether the token is the punctuation.
func (t sqlToken) punct(p string) bool { return t.kind == tokPunct && t.text == p }

// name reports whether the token can name an object.
func (t sqlToken) name() bool { return t.kind == tokWord || t.kind == tokQuoted }

// scanSQL splits SQL text into tokens, comments left out. It reports false
// for text it cannot read to its end: a string, a quoted identifier or a
// comment that does not close.
func scanSQL(src string) ([]sqlToken, bool) {
	var out []sqlToken
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f':
			i++
		case c == '-' && strings.HasPrefix(src[i:], "--"):
			end := strings.IndexByte(src[i:], '\n')
			if end < 0 {
				return out, true
			}
			i += end + 1
		case c == '/' && strings.HasPrefix(src[i:], "/*"):
			depth, j := 1, i+2
			for depth > 0 {
				switch {
				case j >= len(src):
					return out, false
				case strings.HasPrefix(src[j:], "/*"):
					depth++
					j += 2
				case strings.HasPrefix(src[j:], "*/"):
					depth--
					j += 2
				default:
					j++
				}
			}
			i = j
		case c == '\'':
			text, next, ok := sqlQuote(src, i, '\'', false)
			if !ok {
				return out, false
			}
			out = append(out, sqlToken{tokString, text})
			i = next
		case (c == 'e' || c == 'E') && i+1 < len(src) && src[i+1] == '\'':
			text, next, ok := sqlQuote(src, i+1, '\'', true)
			if !ok {
				return out, false
			}
			out = append(out, sqlToken{tokString, text})
			i = next
		case c == '"':
			text, next, ok := sqlQuote(src, i, '"', false)
			if !ok {
				return out, false
			}
			out = append(out, sqlToken{tokQuoted, text})
			i = next
		case c == '$':
			if tag, ok := dollarTag(src[i:]); ok {
				end := strings.Index(src[i+len(tag):], tag)
				if end < 0 {
					return out, false
				}
				out = append(out, sqlToken{tokString, src[i+len(tag) : i+len(tag)+end]})
				i += 2*len(tag) + end
				continue
			}
			// A parameter, $1.
			j := i + 1
			for j < len(src) && src[j] >= '0' && src[j] <= '9' {
				j++
			}
			out = append(out, sqlToken{tokPunct, src[i:j]})
			i = j
		case wordStart(c):
			j := i + 1
			for j < len(src) && (wordStart(src[j]) || (src[j] >= '0' && src[j] <= '9') || src[j] == '$') {
				j++
			}
			out = append(out, sqlToken{tokWord, strings.ToLower(src[i:j])})
			i = j
		case c >= '0' && c <= '9':
			j := i + 1
			for j < len(src) && ((src[j] >= '0' && src[j] <= '9') || src[j] == '.' || wordStart(src[j])) {
				j++
			}
			out = append(out, sqlToken{tokNumber, src[i:j]})
			i = j
		case c == ':' && strings.HasPrefix(src[i:], "::"):
			out = append(out, sqlToken{tokPunct, "::"})
			i += 2
		default:
			out = append(out, sqlToken{tokPunct, string(c)})
			i++
		}
	}
	return out, true
}

func wordStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

// sqlQuote reads the quoted text that starts at src[at], whose quote is
// doubled to stand for itself; with escapes set a backslash takes the next
// character with it. It returns the content and where the text ends.
func sqlQuote(src string, at int, quote byte, escapes bool) (string, int, bool) {
	var b strings.Builder
	for j := at + 1; j < len(src); j++ {
		switch {
		case escapes && src[j] == '\\' && j+1 < len(src):
			b.WriteByte(src[j+1])
			j++
		case src[j] == quote && j+1 < len(src) && src[j+1] == quote:
			b.WriteByte(quote)
			j++
		case src[j] == quote:
			return b.String(), j + 1, true
		default:
			b.WriteByte(src[j])
		}
	}
	return "", 0, false
}

// dollarTag returns the opening tag of a dollar-quoted string, "$$" or
// "$name$", at the start of src.
func dollarTag(src string) (string, bool) {
	for j := 1; j < len(src); j++ {
		digit := j > 1 && src[j] >= '0' && src[j] <= '9'
		switch {
		case src[j] == '$':
			return src[:j+1], true
		case !wordStart(src[j]) && !digit:
			return "", false
		}
	}
	return "", false
}

// splitStatements splits tokens at the semicolons outside parentheses; empty
// statements are left out.
func splitStatements(tokens []sqlToken) [][]sqlToken {
	var out [][]sqlToken
	depth, from := 0, 0
	for i, t := range tokens {
		switch {
		case t.punct("("):
			depth++
		case t.punct(")"):
			depth--
		case t.punct(";") && depth <= 0:
			if i > from {
				out = append(out, tokens[from:i])
			}
			from = i + 1
			depth = 0
		}
	}
	if from < len(tokens) {
		out = append(out, tokens[from:])
	}
	return out
}
