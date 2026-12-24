// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package workspace_test

import (
	"maps"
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

// Each module is named with the paths it stands for by a replace, whatever its
// own go.mod says it is.
func TestBuiltNamesWhatAModuleStandsFor(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"go.work":        "go 1.27\n\nuse ./libs\n\nreplace example.org/lint => ./fork\n",
		"libs/go.mod":    "module example.com/libs\n\nreplace (\n\texample.org/other v1.0.0 => ../fork\n\texample.org/far => example.org/near v1.2.0\n)\n",
		"fork/go.mod":    "module example.net/fork\n",
		"unasked/go.mod": "module example.org/lint\n",
	}
	read := func(file string) []byte {
		if text, ok := files[file]; ok {
			return []byte(text)
		}
		return nil
	}
	built, known := workspace.Built(read)
	if want := map[string][]string{"libs": nil, "fork": {"example.org/lint", "example.org/other"}}; !known || !maps.EqualFunc(built, want, slices.Equal) {
		t.Errorf("Built = %q, %v; want %q, all known", built, known, want)
	}
	files["libs/go.mod"] += "\nreplace example.org/out => ../../out\n"
	if built, known = workspace.Built(read); known || !slices.Equal(built["fork"], []string{"example.org/lint", "example.org/other"}) {
		t.Errorf("with a replace that leaves the tree, Built = %q, %v; want what it says of fork, and that not all is known", built, known)
	}
}

// Every module the packages are built from, and no other that lies in the
// repository.
func TestDecidesNamesTheModulesThePackagesAreBuiltFrom(t *testing.T) {
	t.Parallel()
	const (
		work  = "go 1.27\n\nuse (\n\t./e2e\n\t./libs/\n)\n"
		mod   = "module example.com/m\n\ngo 1.27\n"
		takes = "\nreplace example.com/lint => "
	)
	every := []string{".", "deep", "e2e", "libs", "libs/example.com/pins/lint", "pins/lint", "tools"}
	cases := []struct {
		name string
		// files are those of the tree beside a go.mod in e2e, libs and pins/lint,
		// "" for one of these that is not there; modules are those given.
		files   map[string]string
		modules []string
		want    []string
	}{
		{"the workspace file's", map[string]string{"go.work": work}, nil, []string{"e2e", "libs"}},
		{"and one given", map[string]string{"go.work": work, "tools/go.mod": mod}, []string{"tools"}, []string{"e2e", "libs", "tools"}},
		{"one given that the workspace file uses", map[string]string{"go.work": work}, []string{"libs"}, []string{"e2e", "libs"}},
		{"a replace of the workspace file", map[string]string{"go.work": work + takes + "./pins/lint\n"}, nil, []string{"e2e", "libs", "pins/lint"}},
		{"of one version alone", map[string]string{"go.work": work + "\nreplace example.com/lint v1.0.0 => ./pins/lint\n"}, nil, []string{"e2e", "libs", "pins/lint"}},
		{"a replace of a module", map[string]string{"go.work": work, "libs/go.mod": mod + takes + "../pins/lint\n"}, nil, []string{"e2e", "libs", "pins/lint"}},
		{"a replace of the module given", map[string]string{"go.work": work, "tools/go.mod": mod + takes + "../pins/lint\n"}, []string{"tools"}, []string{"e2e", "libs", "pins/lint", "tools"}},
		{"a replace by the root", map[string]string{"go.work": work, "go.mod": mod, "libs/go.mod": mod + takes + "..\n"}, nil, []string{".", "e2e", "libs"}},
		{"a replace by another module's version", map[string]string{"go.work": work, "libs/go.mod": mod + takes + "example.com/pins/lint v1.0.0\n"}, nil, []string{"e2e", "libs"}},
		// The go command reads the replaces of the modules it builds alone.
		{"a replace of a module that a replace takes in", map[string]string{"go.work": work + takes + "./pins/lint\n", "pins/lint/go.mod": mod + "\nreplace example.com/deep => ../../deep\n"}, nil, []string{"e2e", "libs", "pins/lint"}},
		{"a replace of a module that nothing builds", map[string]string{"go.work": work, "tools/go.mod": mod + takes + "../pins/lint\n"}, nil, []string{"e2e", "libs"}},
		{"no workspace, a module at the root", map[string]string{"go.mod": mod, "tools/go.mod": mod}, []string{"."}, []string{"."}},
		{"no workspace, and a replace", map[string]string{"go.mod": mod + takes + "./pins/lint\n", "tools/go.mod": mod}, []string{"."}, []string{".", "pins/lint"}},
		{"no workspace, a module below the root", map[string]string{"go.mod": mod}, []string{"libs"}, []string{"libs"}},
		// Nothing says which modules there are.
		{"a workspace file that does not parse", map[string]string{"go.work": "use (\n"}, nil, every},
		{"a module that does not parse", map[string]string{"go.work": work, "libs/go.mod": mod + "\nreplace\n"}, nil, every},
		{"a module that is not there", map[string]string{"go.work": work, "libs/go.mod": ""}, nil, every},
		{"no workspace, and no module", map[string]string{"libs/go.mod": ""}, []string{"libs"}, every},
		// A replace may lead to one of the tree by another path. The text of a
		// symbolic link, as git holds it, is its target.
		{"a replace by an absolute path", map[string]string{"go.work": work + takes + "/pins/lint\n"}, nil, every},
		{"a replace by a path that leaves the tree", map[string]string{"go.work": work, "libs/go.mod": mod + takes + "../../repo/pins/lint\n"}, nil, every},
		{"a replace by a symbolic link to a directory", map[string]string{"go.work": work + takes + "./link\n", "link": "pins/lint"}, nil, every},
		{"a replace by a directory whose go.mod is a symbolic link", map[string]string{"go.work": work + takes + "./deep\n", "deep/go.mod": "../pins/lint/go.mod"}, nil, every},
		{"a module outside the tree", map[string]string{"go.work": work + "\nuse ../other\n"}, nil, every},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			decides := workspace.Decides(func(file string) []byte {
				if !filepath.IsLocal(file) {
					t.Errorf("asked for %s, a file outside the tree", file)
				}
				text, ok := c.files[file]
				if !ok && (file == "e2e/go.mod" || file == "libs/go.mod" || file == "pins/lint/go.mod") {
					text = mod
				}
				if text == "" {
					return nil
				}
				return []byte(text)
			}, c.modules...)
			if got := slices.DeleteFunc(slices.Clone(every), func(dir string) bool { return !decides(dir) }); !slices.Equal(got, c.want) {
				t.Errorf("the modules that decide = %q, want %q", got, c.want)
			}
		})
	}
}
