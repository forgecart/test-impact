// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"slices"
	"testing"
)

// The reader keeps a statement the kit wrote as its tokens one space
// apart, every constant replaced and the comments left out, whether or not
// the kit masked it; kept so, it reads to the same text again.
func TestAStatementIsKeptWithItsConstantsMasked(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, text, want string
	}{
		{"a string and a number", "SELECT * FROM t WHERE a = 'x' AND b = 42", "select * from t where a = $0 and b = $0"},
		{"comments, one nested", "SELECT 1 -- a note\n/* a block /* nested */ still */ FROM t", "select $0 from t"},
		{"quoted names", `SELECT "Odd ""Name""" FROM "Mixed"."Case"`, `select "Odd ""Name""" from "Mixed" . "Case"`},
		{"a DO block", "DO $body$ BEGIN PERFORM 1; END $body$", "do $0"},
		{"escapes and dollar quotes", `SELECT E'it\'s', $$a 'b' c$$`, "select $0 , $0"},
		{"bits, bytes, Unicode and a typed string", `SELECT B'1010', X'ff', U&'d\0061t', DATE '2024-01-01'`, "select b $0 , x $0 , u & $0 , date $0"},
		{"parameters stay", "SELECT $1::int, $2", "select $1 :: int , $2"},
		{"signs, fractions, exponents and hex", "SELECT -1.5e3, .5, 0x1F", "select - $0 , . $0 , $0"},
		{"two statements", "SELECT a FROM t;\n  SELECT b FROM u", "select a from t ; select b from u"},
		{"nothing", "", ""},
		{"a comment alone", "-- nothing to run", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, ok := maskStatement(c.text)
			if !ok || got != c.want {
				t.Errorf("maskStatement(%q) = %q, %v, want %q, true", c.text, got, ok, c.want)
			}
			if again, ok := maskStatement(got); !ok || again != got {
				t.Errorf("maskStatement(%q) = %q, %v, want the same text: what the reader keeps reads to itself", got, again, ok)
			}
		})
	}
	for _, text := range []string{"SELECT 'abc", `SELECT "abc`, "SELECT 1 /* a note", "SELECT $$abc", "SELECT $tag$abc$$"} {
		if got, ok := maskStatement(text); ok {
			t.Errorf("maskStatement(%q) = %q, true, want false: the text does not read to its end", text, got)
		}
	}
}

// A test's statements are kept each once over all its lines, masked and
// sorted, whatever the order, the spacing, the comments and the case of
// what the kit wrote.
func TestATestsStatementsAreKeptOnceEachMaskedAndSorted(t *testing.T) {
	t.Parallel()
	use := FoldUse([]UseLine{
		{Database: "test_1", Statements: []string{"TRUNCATE u", "SELECT * FROM t WHERE id = 7", "select *\n  from T where ID = 8 -- again"}},
		{Database: "shared_db", Shared: true, Statements: []string{"TRUNCATE u", "", "-- nothing"}},
	})
	if want := []string{"select * from t where id = $0", "truncate u"}; !slices.Equal(use.statements, want) {
		t.Errorf("the statements kept = %q, want %q", use.statements, want)
	}
	if use := FoldUse([]UseLine{{Database: "test_1", Statements: []string{"", "-- nothing"}}}); use.statements != nil {
		t.Errorf("the statements kept of texts that hold no token = %q, want none", use.statements)
	}
}
