// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"fmt"
	"maps"
	"testing"
)

// A landing adds a code to a file of codes, or changes one, and the next change
// adds or changes its own in the same file: the tests of the code that landed ran
// when it did, and only those of the change's own run now. A test that takes
// another way by what landed, to the code of the change, runs too.
func TestACodeThatLandedIsNoneOfTheNextChange(t *testing.T) {
	t.Parallel()
	const data = "libs/codes/data/codes.json"
	codes := func(old, own, more string) string {
		return fmt.Sprintf("{\"old\": %q, \"own\": %q, \"way\": %s}\n", old, own, more)
	}
	files := reachedModule("keyedEmbeds:\n  - paths: [libs/codes/data/]\n    every: [\"libs/codes/codes.go#All\"]\n    why: the codes by name\n")
	maps.Copy(files, map[string]string{
		data: codes("a", "b", "\"off\""),
		"libs/codes/codes.go": "package codes\n\nimport (\n\t\"embed\"\n\t\"encoding/json\"\n)\n\n//go:embed data\nvar files embed.FS\n\nfunc load() map[string]string {\n\tbody, _ := files.ReadFile(\"data/codes.json\")\n\tall := map[string]string{}\n\t_ = json.Unmarshal(body, &all)\n\treturn all\n}\n\n" +
			"func Code(name string) string { return load()[name] }\n\nfunc All() int { return len(load()) }\n",
		"libs/codes/codes_test.go": calls("codes", "", "TestCodes", "All()", "All()"),
		"libs/old/old.go":          "package old\n\nimport \"" + fixturePrefix + "libs/codes\"\n\nfunc Old() string { return codes.Code(\"old\")[:1] }\n",
		"libs/old/old_test.go":     calls("old", "", "TestOld", "len(Old())", "1"),
		"libs/own/own.go":          "package own\n\nimport \"" + fixturePrefix + "libs/codes\"\n\nfunc Own() string { return codes.Code(\"own\") }\n",
		"libs/own/own_test.go":     calls("own", "", "TestOwn", "Own()", "\"b\""),
		"libs/way/way.go":          "package way\n\nimport (\n" + libsImport("codes") + libsImport("own") + ")\n\nfunc Way() string {\n\tif codes.Code(\"way\") == \"on\" {\n\t\treturn own.Own()\n\t}\n\treturn \"b\"\n}\n",
		"libs/way/way_test.go":     calls("way", "", "TestWay", "Way()", "\"b\""),
	})
	w := newRealWorkspace(t, files)
	first, recorded := w.git("rev-parse", "HEAD"), w.record()
	for _, c := range []struct {
		name, landed, change string
		breaks, picks        []string
	}{
		{
			"a value landed, and the change edits another", codes("a2", "b", "\"off\""), codes("a2", "c", "\"off\""),
			[]string{"libs/own TestOwn"}, []string{"libs/codes TestCodes", "libs/own TestOwn"},
		},
		{
			"a code landed, and the change edits another", codes("a", "b", "\"off\", \"new\": \"n\""), codes("a", "c", "\"off\", \"new\": \"n\""),
			[]string{"libs/own TestOwn"}, []string{"libs/codes TestCodes", "libs/own TestOwn"},
		},
		{
			"a value landed that leads a test to the code of the change", codes("a", "b", "\"on\""), codes("a", "c", "\"on\""),
			[]string{"libs/own TestOwn", "libs/way TestWay"}, []string{"libs/codes TestCodes", "libs/own TestOwn", "libs/way TestWay"},
		},
		{
			"the change edits the value that landed", codes("a2", "b", "\"off\""), codes("a3", "b", "\"off\""),
			nil, []string{"libs/codes TestCodes", "libs/old TestOld"},
		},
	} {
		w.git("reset", "-q", "--hard", first)
		base := w.commit(map[string]string{data: c.landed})
		w.holds(c.name, map[string]string{data: c.change}, w.results(), recorded, base, c.breaks, c.picks)
	}
}
