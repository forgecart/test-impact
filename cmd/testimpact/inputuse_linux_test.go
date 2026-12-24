// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"maps"
	"strings"
	"testing"
)

// A landing changes the code of three tests, and the next change adds an input to
// the project file of their module. The test that reads the file since runs, by
// its name or by a walk over the folder, and the one that opens nothing does not.
func TestANewInputRunsAnOlderRecordOnlyWhereItsCodeMayOpenTheFile(t *testing.T) {
	t.Parallel()
	project := func(inputs string) string {
		return "{\"name\": \"libs\", \"targets\": {\"test\": {\"executor\": \"nx:run-commands\", \"options\": {\"command\": \"go test ./...\"}, \"inputs\": [" + inputs + "]}}}\n"
	}
	const count = "strings.Count(text, \"Root}\")"
	named := "package named\n\nimport (\n\t\"os\"\n\t\"strings\"\n)\n\nfunc Inputs() int {\n\tbody, _ := os.ReadFile(\"../project.json\")\n\ttext := string(body)\n\treturn " + count + "\n}\n"
	walked := "package walked\n\nimport (\n\t\"os\"\n\t\"path/filepath\"\n\t\"strings\"\n)\n\nfunc Inputs() int {\n\tfiles, _ := filepath.Glob(\"../*.json\")\n\tbody, _ := os.ReadFile(files[0])\n\ttext := string(body)\n\treturn " + count + "\n}\n"
	one := func(pkg, value string) string {
		return "package " + pkg + "\n\nfunc Inputs() int { return " + value + " }\n"
	}
	files := reachedModule("nx: {projectFile: project.json}\n")
	files["libs/project.json"] = project("\"{projectRoot}/a\"")
	landed := map[string]string{"libs/named/named.go": named, "libs/walked/walked.go": walked, "libs/plain/plain.go": one("plain", "2 - 1")}
	for file := range landed {
		pkg := strings.Split(file, "/")[1]
		maps.Copy(files, map[string]string{file: one(pkg, "1"), "libs/" + pkg + "/" + pkg + "_test.go": calls(pkg, "", "TestInputs", "Inputs()", "1")})
	}
	w := newRealWorkspace(t, files)
	recorded := w.record()
	base := w.commit(landed)
	readers := []string{"libs/named TestInputs", "libs/walked TestInputs"}
	w.holds("a new input", map[string]string{"libs/project.json": project("\"{projectRoot}/a\", \"{workspaceRoot}/b\"")}, w.results(), recorded, base, readers, readers)
}
