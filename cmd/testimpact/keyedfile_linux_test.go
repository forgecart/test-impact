// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"maps"
	"slices"
	"testing"
)

// A keyed file comes to a directory that holds others. Each package but calm is one
// way by which a test may see it: it asks for a key of it, or for the file by its
// name, in vain so far, or it counts the files. The function that counts them
// stands under every in the config.
func TestAKeyedFileThatCamePicksTheTestsThatMaySeeIt(t *testing.T) {
	t.Parallel()
	const lib = fixturePrefix + "libs/"
	const textPkg = lib + "text"
	files := reachedModule("keyedEmbeds:\n  - paths: [libs/text/data/]\n    every: [\"libs/text/text.go#Files\"]\n    why: \"the texts by key\"\n")
	maps.Copy(files, map[string]string{
		"libs/text/data/app.json": `{"kept.f": "F", "more.f": "F"}` + "\n",
		"libs/text/text.go": `package text

import (
	"embed"
	"encoding/json"
)

//go:embed data
var files embed.FS

func Files() int {
	entries, err := files.ReadDir("data")
	if err != nil {
		panic(err)
	}
	return len(entries)
}

func load() map[string]string {
	entries, err := files.ReadDir("data")
	if err != nil {
		panic(err)
	}
	texts := map[string]string{}
	for _, entry := range entries {
		body, err := files.ReadFile("data/" + entry.Name())
		if err != nil {
			panic(err)
		}
		if err := json.Unmarshal(body, &texts); err != nil {
			panic(err)
		}
	}
	return texts
}

func Text(key string) string { return load()[key] }

func Has(part string) bool {
	_, err := files.ReadFile("data/" + part + ".json")
	return err == nil
}

func Raw(path string) string {
	body, _ := files.ReadFile(path)
	return string(body)
}
`,
		"libs/text/text_test.go": goFile("text", "func TestRules(t *testing.T) {\n\tif Text(\"kept.f\") != \"F\" || Files() == 0 || !Has(\"app\") || Raw(\"data/app.json\") == \"\" {\n\t\tt.Fatal(\"no text\")\n\t}\n}\n", "testing"),
	})
	// sells is a package of one function, Sell, with a test that wants "F" of it.
	sells := func(pkg, body string, imports ...string) map[string]string {
		return map[string]string{
			"libs/" + pkg + "/" + pkg + ".go":      goFile(pkg, "func Sell() string {\n"+body+"\n}\n", imports...),
			"libs/" + pkg + "/" + pkg + "_test.go": goFile(pkg, "func TestSell(t *testing.T) {\n\tif got := Sell(); got != \"F\" {\n\t\tt.Fatalf(\"got %q\", got)\n\t}\n}\n", "testing"),
		}
	}
	const kept = "\treturn text.Text(\"kept.f\")"
	unless := func(right string) string { return "\tif !(" + right + ") {\n\t\treturn \"\"\n\t}\n" + kept }
	maps.Copy(files, sells("key", unless("text.Text(\"web.f\") == \"\""), textPkg))
	maps.Copy(files, sells("name", unless("!text.Has(\"web\")"), textPkg))
	maps.Copy(files, sells("path", unless("text.Raw(\"data/web.json\") == \"\""), textPkg))
	maps.Copy(files, sells("sum", unless("text.Raw(dir()+\"/web.json\") == \"\"")+"\n}\n\nfunc dir() string {\n\treturn \"data\"", textPkg))
	maps.Copy(files, sells("count", unless("text.Files() == 1"), textPkg))
	maps.Copy(files, sells("calm", kept, textPkg))
	// The records of the tests of these two are older than their code: a landing
	// brings the one to a function that stood and names the file, and has the other
	// ask for another text.
	maps.Copy(files, sells("shop", kept, textPkg))
	maps.Copy(files, sells("till", kept, textPkg))
	w := newRealWorkspace(t, files)
	recorded := w.record()
	landed := w.commit(map[string]string{
		"libs/shop/shop.go": sells("shop", unless("name.Sell() == \"F\""), textPkg, lib+"name")["libs/shop/shop.go"],
		"libs/till/till.go": sells("till", "\treturn text.Text(\"more.f\")", textPkg)["libs/till/till.go"],
	})
	see := []string{"libs/count TestSell", "libs/key TestSell", "libs/name TestSell", "libs/path TestSell", "libs/shop TestSell", "libs/sum TestSell"}
	picks := slices.Sorted(slices.Values(append([]string{"libs/text TestRules"}, see...)))
	const file = "libs/text/data/web.json"
	w.holds("a file came", map[string]string{file: `{"web.f": "F"}` + "\n"}, w.results(), recorded, landed, see, picks)

	// The file lands, and the next change edits it: its name is the landing's.
	landed = w.commit(map[string]string{file: `{"other.f": "F"}` + "\n"})
	w.holds("a file that landed changes", map[string]string{file: `{"other.f": "F", "web.f": "F"}` + "\n"}, w.results(), recorded, landed,
		[]string{"libs/key TestSell"}, []string{"libs/count TestSell", "libs/key TestSell", "libs/text TestRules"})
}
