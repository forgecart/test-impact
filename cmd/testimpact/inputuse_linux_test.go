// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"fmt"
	"maps"
	"strings"
	"testing"
)

// A landing changes the code of six tests, and the next change adds an input to
// the project file of their module. The tests run whose code reads the file since: by
// its name, by a walk over the folder, by asking how large it is, or in an init
// function. The one that opens nothing does not, nor does the one whose init function
// only puts such code away.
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
	started := "package started\n\nimport (\n\t\"os\"\n\t\"strings\"\n)\n\nfunc init() {\n\tbody, _ := os.ReadFile(\"../project.json\")\n\ttext := string(body)\n\t_ = os.Setenv(\"ROOTS\", strings.Repeat(\"x\", " + count + "))\n}\n\nfunc Inputs() int { return len(os.Getenv(\"ROOTS\")) }\n"
	sized := fmt.Sprintf("package sized\n\nimport (\n\t\"os\"\n\t\"strings\"\n)\n\nfunc Inputs() int {\n\tfiles, _ := os.ReadDir(\"..\")\n\tsize := 1\n\tfor _, file := range files {\n\t\tif info, _ := file.Info(); strings.HasSuffix(file.Name(), \".json\") && info.Size() != %d {\n\t\t\tsize = 2\n\t\t}\n\t}\n\treturn size\n}\n", len(files["libs/project.json"]))
	kept := "package kept\n\nimport \"os\"\n\nvar all []func() ([]byte, error)\n\nfunc init() { all = append(all, read) }\n\nfunc read() ([]byte, error) { return os.ReadFile(\"../project.json\") }\n\nfunc Inputs() int { return 2 - 1 }\n"
	landed := map[string]string{"libs/named/named.go": named, "libs/walked/walked.go": walked, "libs/started/started.go": started, "libs/sized/sized.go": sized, "libs/kept/kept.go": kept, "libs/plain/plain.go": one("plain", "2 - 1")}
	for file := range landed {
		pkg := strings.Split(file, "/")[1]
		maps.Copy(files, map[string]string{file: one(pkg, "1"), "libs/" + pkg + "/" + pkg + "_test.go": calls(pkg, "", "TestInputs", "Inputs()", "1")})
	}
	w := newRealWorkspace(t, files)
	recorded := w.record()
	base := w.commit(landed)
	readers := []string{"libs/named TestInputs", "libs/sized TestInputs", "libs/started TestInputs", "libs/walked TestInputs"}
	w.holds("a new input", map[string]string{"libs/project.json": project("\"{projectRoot}/a\", \"{workspaceRoot}/b\"")}, w.results(), recorded, base, readers, readers)
}
