// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package workspace_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/forgecart/test-impact/internal/fail"
	"github.com/forgecart/test-impact/internal/workspace"
)

// writeWork writes a go.work of the text into a directory of its own and
// returns the directory.
func writeWork(t *testing.T, text string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.work"), []byte(text), 0o600); err != nil {
		t.Fatalf("write go.work: %v", err)
	}
	return root
}

func TestUsesListsEachUseLineCleanedWithForwardSlashesInSortedOrder(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, work string
		want       []string
	}{
		{"a block", "go 1.27\n\nuse (\n\t./libs/host\n\t./e2e\n\t./apps/fleetd\n)\n", []string{"apps/fleetd", "e2e", "libs/host"}},
		{"single lines and a block", "go 1.27\n\nuse ./tools\nuse (\n\t./db\n)\nuse ./apps/edgy\n", []string{"apps/edgy", "db", "tools"}},
		{"paths that clean", "go 1.27\n\nuse (\n\t./libs/rules/\n\tlibs/team\n\t./libs/x/../host\n\t.\n)\n", []string{".", "libs/host", "libs/rules", "libs/team"}},
		{"a quoted path", "go 1.27\n\nuse \"./libs/a b\"\n", []string{"libs/a b"}},
		{"the same module twice", "go 1.27\n\nuse (\n\t./b\n\t./a\n\t./b/\n)\n", []string{"a", "b", "b"}},
		{"no use line", "go 1.27\n", []string{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, err := workspace.Uses(writeWork(t, c.work))
			if err != nil || got == nil || !slices.Equal(got, c.want) {
				t.Errorf("Uses = %q, %v; want %q, nil", got, err, c.want)
			}
		})
	}
}

func TestUsesOfARootWithoutGoWorkFailsAsARead(t *testing.T) {
	t.Parallel()
	got, err := workspace.Uses(t.TempDir())
	if code := fail.CodeOf(err); code != "workspace.read" || got != nil {
		t.Errorf("Uses of a root without go.work = %q, %v (code %q); want nil and the code workspace.read", got, err, code)
	}
}

func TestUsesOfAGoWorkThatDoesNotParseFailsAsTheWorkspaces(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, work string }{
		{"an unknown directive", "go 1.27\n\nrequire example.com/m v1.0.0\n"},
		{"a block left open", "go 1.27\n\nuse (\n\t./a\n"},
		{"a use line without a path", "go 1.27\n\nuse\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, err := workspace.Uses(writeWork(t, c.work))
			if code := fail.CodeOf(err); code != "workspace.parse" || got != nil {
				t.Errorf("Uses = %q, %v (code %q); want nil and the code workspace.parse", got, err, code)
			}
		})
	}
}
