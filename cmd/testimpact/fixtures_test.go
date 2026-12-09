// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/forgecart/test-impact"
)

// The fixtures are the files under the config's database.fixturesDir; a
// config without one lists none.
func TestTheFixturesOfTheTreeUnderTestAreListed(t *testing.T) {
	t.Parallel()
	cfg := &testimpact.Config{}
	cfg.Database.FixturesDir = "db/fixtures"
	root := t.TempDir()
	for _, file := range []string{"db/fixtures/team/2.sql", "db/fixtures/host/1.sql", "db/migrations/team/1.sql"} {
		full := filepath.Join(root, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatalf("write %s: %v", file, err)
		}
		if err := os.WriteFile(full, []byte("SELECT 1;\n"), 0o600); err != nil {
			t.Fatalf("write %s: %v", file, err)
		}
	}
	files, ok := (&trees{root: root, cfg: cfg}).Fixtures()
	if want := []string{"db/fixtures/host/1.sql", "db/fixtures/team/2.sql"}; !ok || !slices.Equal(files, want) {
		t.Errorf("the fixtures = %q, listed %v, want %q", files, ok, want)
	}
	// A tree without fixtures has none; that is an answer.
	files, ok = (&trees{root: t.TempDir(), cfg: cfg}).Fixtures()
	if !ok || len(files) != 0 {
		t.Errorf("the fixtures of a tree without any = %q, listed %v, want none, listed", files, ok)
	}
	if files, ok = (&trees{root: root, cfg: &testimpact.Config{}}).Fixtures(); ok || len(files) != 0 {
		t.Errorf("the fixtures by a config without database.fixturesDir = %q, listed %v, want none, not listed", files, ok)
	}
}
