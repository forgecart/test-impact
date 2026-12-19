// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The sources of the generated packages, as the tree under test has them:
// two proto packages, one importing the other and a well-known type, a
// fixture under testdata that names a package of its own, and a sqlc file whose overrides name two packages of the workspace, in both
// forms of go_type.
var genSources = map[string]string{
	"proto/example/a/v1/a.proto":   "syntax = \"proto3\";\npackage example.a.v1;\n\nimport \"example/b/v1/b.proto\";\nimport \"google/protobuf/timestamp.proto\";\n\noption go_package = \"example.com/repo/libs/a/api/gen/example/a/v1;av1\";\n",
	"proto/example/b/v1/b.proto":   "syntax = \"proto3\";\npackage example.b.v1;\n\noption go_package = \"example.com/repo/libs/b/api/gen/example/b/v1;bv1\";\n",
	"proto/testdata/fixture.proto": "syntax = \"proto3\";\npackage fixture.v1;\n\nimport \"example/b/v1/b.proto\";\n\noption go_package = \"example.com/repo/libs/c/api/gen/fixture/v1;fixturev1\";\n",
	"db/sqlc/a.yaml": "version: \"2\"\nsql:\n  - engine: postgresql\n    gen:\n      go:\n        package: gen\n        out: ../../libs/a/internal/store/gen\n        overrides:\n" +
		"          - column: \"*.actor_id\"\n            go_type: example.com/repo/libs/pkg/ids.ActorID\n" +
		"          - column: \"t.kind\"\n            go_type:\n              import: example.com/repo/libs/a/api\n              type: Kind\n" +
		"          - column: \"t.at\"\n            go_type: time.Time\n",
}

func TestTheImportsOfGeneratedCodeAreReadFromItsSources(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for file, body := range genSources {
		full := filepath.Join(root, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatalf("write %s: %v", file, err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", file, err)
		}
	}
	cfg := exampleConfig(t)
	gen := readGenerated(&trees{root: root, cfg: cfg})
	cases := []struct {
		name, dir string
		want      []string
		known     bool
	}{
		{"a proto package imports the packages of the proto files it imports", "libs/a/api/gen/example/a/v1", []string{"libs/b/api/gen/example/b/v1"}, true},
		{"a proto package that imports none", "libs/b/api/gen/example/b/v1", []string{}, true},
		{"a service package imports its package and what that imports", "libs/a/api/gen/example/a/v1/av1connect", []string{"libs/a/api/gen/example/a/v1", "libs/b/api/gen/example/b/v1"}, true},
		{"typed queries import the packages their overrides name", "libs/a/internal/store/gen", []string{"libs/a/api", "libs/pkg/ids"}, true},
		{"fleetctl's compiled contract imports every proto package", cfg.Generated.Proto.ImportsEvery[0], []string{"libs/a/api/gen/example/a/v1", "libs/b/api/gen/example/b/v1"}, true},
		{"a generated package no source answers for", "libs/c/internal/store/gen", nil, false},
		{"the package a fixture under testdata names, which nothing generates", "libs/c/api/gen/fixture/v1", nil, false},
		{"a package that is not a service package of a proto package", "libs/a/api/gen/example/a/v1/other", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, known := gen.importsOf(c.dir)
			if known != c.known || !slices.Equal(got, c.want) {
				t.Errorf("imports of %s = %q, %v; want %q, %v", c.dir, got, known, c.want, c.known)
			}
		})
	}
}

// A package of the workspace that a module builds with only through
// generated code, which is not there when the matrix is made, reaches the
// module: a change to it keeps the job.
func TestAPackageReachedThroughGeneratedCodeKeepsTheJob(t *testing.T) {
	t.Parallel()
	sourceRules := exampleConfigFile(t)
	const sqlc = "version: \"2\"\nsql:\n  - gen:\n      go:\n        out: ../../libs/b/internal/store/gen\n        overrides:\n          - column: \"*.id\"\n            go_type: example.com/repo/libs/c/other.ID\n"
	cases := []struct {
		name string
		sqlc bool
		want string
		why  string
	}{
		{"the typed queries name the package", true, "", "libs/c/other changed, and the typed queries libs/a builds with import it"},
		{"nothing names the package", false, "libs/a\n", "nothing of libs/a builds with libs/c/other"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := skipClone(t)
			r.config = sourceRules
			if c.sqlc {
				r.blobs[secondCommit+":db/sqlc/b.yaml"] = sqlc
				r.tracked += "db/sqlc/b.yaml\x00"
			}
			r.changed = "M\x00libs/c/other/o.go\x00"
			matrix := filepath.Join(t.TempDir(), "matrix.json")
			if err := os.WriteFile(matrix, []byte(`[{"project":"a","dir":"libs/a"}]`), 0o600); err != nil {
				t.Fatalf("write the matrix: %v", err)
			}
			var stdout bytes.Buffer
			if err := r.do(&stdout, "prune", "-candidates", "-root", r.root, "-matrix", matrix, "-mode", "on", "-base", firstCommit, "-head", secondCommit); err != nil {
				t.Fatalf("prune -candidates: %v", err)
			}
			if got := stdout.String(); got != c.want {
				t.Errorf("candidates = %q, want %q: %s", strings.TrimSpace(got), strings.TrimSpace(c.want), c.why)
			}
		})
	}
}
