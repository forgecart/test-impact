// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

// textFiles are a keyed file, its reader load, Text and Has, which ask for one
// key, All, which hands out every text, and Keys and Table.Names, which see every
// key: the config lists these two, and the functions given.
func textFiles(every ...string) map[string]string {
	files := reachedModule("keyedEmbeds:\n  - paths: [libs/text/data/]\n    every: [\"" + strings.Join(append(every, "libs/text/text.go#Keys", "libs/text/text.go#Table.Names"), "\", \"") + "\"]\n    why: \"the texts by key\"\n")
	files["libs/text/data/app.json"] = `{"kept.f": "F", "more.f": "F"}` + "\n"
	files["libs/text/text.go"] = `package text

import (
	"embed"
	"encoding/json"
	"maps"
	"slices"
)

//go:embed data
var files embed.FS

type Table struct{ texts map[string]string }

func load() Table {
	body, err := files.ReadFile("data/app.json")
	if err != nil {
		panic(err)
	}
	texts := map[string]string{}
	if err := json.Unmarshal(body, &texts); err != nil {
		panic(err)
	}
	return Table{texts}
}

func Load() Table { return load() }

func (t Table) Names() []string { return slices.Sorted(maps.Keys(t.texts)) }

func Text(key string) string { return load().texts[key] }

func Has(key string) bool { return load().texts[key] != "" }

func Keys() []string { return slices.Sorted(maps.Keys(load().texts)) }

func All() map[string]string { return load().texts }
`
	files["libs/text/text_test.go"] = "package text\n\nimport \"testing\"\n\nfunc TestRules(t *testing.T) {\n\tif Text(\"kept.f\") == \"\" {\n\t\tt.Fatal(\"no text\")\n\t}\n}\n"
	return files
}

// goFile is a Go file of a package: its imports, each a path or `name "path"`,
// and its body.
func goFile(pkg, body string, imports ...string) string {
	text := "package " + pkg + "\n"
	for _, path := range imports {
		if !strings.Contains(path, `"`) {
			path = `"` + path + `"`
		}
		text += "\nimport " + path + "\n"
	}
	return text + "\n" + body
}

// withKey is the keyed file of textFiles with one key more.
const withKey = `{"beta.f": "F", "kept.f": "F", "more.f": "F"}` + "\n"

// A key comes to a keyed file, and landings have changed the code of tests
// since they were recorded. Each package but the last two is one way by which such
// a test may see a key that nothing in its record asks for: it counts the keys, or
// asks for the new one by its name.
func TestAKeyThatCamePicksTheOlderRecordsThatMaySeeIt(t *testing.T) {
	t.Parallel()
	const lib = fixturePrefix + "libs/"
	const textPkg = lib + "text"
	const kept = "\treturn text.Text(\"kept.f\")"
	// sells is a package of one function, Sell.
	sells := func(pkg, body string, imports ...string) string {
		return goFile(pkg, "func Sell() string {\n"+body+"\n}\n", imports...)
	}
	// unless has Sell answer "" where the code that it comes to does not say so.
	unless := func(right string) string { return "\tif !(" + right + ") {\n\t\treturn \"\"\n\t}\n" + kept }
	// wants is a test that wants the text "F" of what is called.
	wants := func(call string) string {
		return "func TestSell(t *testing.T) {\n\tif got := " + call + "; got != \"F\" {\n\t\tt.Fatalf(\"got %q\", got)\n\t}\n}\n"
	}
	right := func(strict string) string {
		return goFile("size", "const strict = "+strict+"\n\nfunc Right() bool {\n\tif strict {\n\t\treturn list.Two()\n\t}\n\treturn true\n}\n", lib+"list")
	}
	files := textFiles("libs/word-list/words.go#Count")
	maps.Copy(files, map[string]string{
		// Code that lists the keys, or names the new one.
		"libs/list/list.go":  goFile("list", "func Two() bool { return len(text.Keys()) == 2 }\n", textPkg),
		"libs/size/size.go":  right("false"),
		"libs/count/seen.go": goFile("count", "var seen = len(text.Keys())\n\nfunc Seen() int { return seen }\n", textPkg),
		"libs/beta/beta.go":  goFile("beta", "const code = \"beta.f\"\n\nfunc Off() bool { return !text.Has(code) }\n\nfunc Name() string { return \"beta\" }\n", textPkg),
		// The directory of this package does not say its name, and its files do not
		// agree on one, for a program that no build holds stands beside it.
		"libs/word-list/words.go": goFile("words", "func Count() int { return len(text.All()) }\n", textPkg),
		"libs/word-list/gen.go":   "//go:build ignore\n\npackage main\n\nfunc main() {}\n",
		// The map knows a package that a test of it has it link.
		"libs/word-list/words_test.go": goFile("words", "func TestNone(t *testing.T) {}\n", "testing"),
		"libs/beta/beta_test.go":       goFile("beta", "func TestName(t *testing.T) {\n\tif Name() != \"beta\" {\n\t\tt.Fatal(Name())\n\t}\n}\n", "testing"),

		"libs/desk/desk.go":  sells("desk", unless("size.Right()"), textPkg, lib+"size"),
		"libs/gate/gate.go":  goFile("gate", "//go:embed mode.txt\nvar mode string\n\nfunc Sell() string {\n"+unless("mode == \"loose\\n\" || list.Two()")+"\n}\n", `_ "embed"`, textPkg, lib+"list"),
		"libs/gate/mode.txt": "loose\n",
		// This one lists the keys in another test.
		"libs/hall/keys_test.go": goFile("hall", "func TestKeys(t *testing.T) {\n\tif all := text.Load(); len(all.Names()) == 0 {\n\t\tt.Fatal(\"no key\")\n\t}\n}\n", "testing", textPkg),
		// The test of this one is of its external test package.
		"libs/calm/calm_test.go": goFile("calm_test", wants("calm.Sell()"), "testing", lib+"calm"),
	})
	for _, name := range []string{"till", "shop", "fair", "desk", "gate", "mart", "lane", "cart", "hall", "calm"} {
		if _, ok := files["libs/"+name+"/"+name+".go"]; !ok {
			files["libs/"+name+"/"+name+".go"] = sells(name, kept, textPkg)
		}
		if _, ok := files["libs/"+name+"/"+name+"_test.go"]; !ok {
			files["libs/"+name+"/"+name+"_test.go"] = goFile(name, wants("Sell()"), "testing")
		}
	}
	w := newRealWorkspace(t, files)
	recorded := w.record()
	landed := w.commit(map[string]string{
		// The test itself lists the keys now.
		"libs/till/till_test.go": goFile("till", strings.Replace(wants("Sell()"), "got != \"F\"", "got != \"F\" || !two()", 1)+"\nfunc two() bool {\n\tnames := text.Load().Names\n\treturn len(names()) == 2\n}\n", "testing", textPkg),
		// Its code comes to a function that stood and lists them.
		"libs/shop/shop.go": sells("shop", unless("list.Two()"), textPkg, lib+"list"),
		// It comes to one that named the key before the file had it.
		"libs/fair/fair.go": sells("fair", unless("beta.Off()"), textPkg, lib+"beta"),
		// A constant sends code that stood another way, and so does a file.
		"libs/size/size.go":  right("true"),
		"libs/gate/mode.txt": "strict\n",
		// Its binary links a package that lists the keys as it starts.
		"libs/mart/mart.go": sells("mart", unless("count.Seen() == 2"), textPkg, lib+"count"),
		// The function that its record holds names the key since.
		"libs/lane/lane.go": sells("lane", unless("!text.Has(\"beta.f\")"), textPkg),
		// It comes to a function that lists the keys itself.
		"libs/cart/cart.go": sells("cart", unless("words.Count() == 2"), textPkg, lib+"word-list"),
		// Another text is all that these two ask for.
		"libs/hall/hall.go": sells("hall", "\treturn text.Text(\"more.f\")", textPkg),
		"libs/calm/calm.go": sells("calm", "\treturn text.Text(\"more.f\")", textPkg),
	})
	see := []string{"libs/cart TestSell", "libs/desk TestSell", "libs/fair TestSell", "libs/gate TestSell", "libs/lane TestSell", "libs/mart TestSell", "libs/shop TestSell", "libs/till TestSell"}
	w.holds("a key came", map[string]string{"libs/text/data/app.json": withKey}, w.results(), recorded, landed,
		see, slices.Sorted(slices.Values(append([]string{"libs/hall TestKeys", "libs/text TestRules"}, see...))))
}

// A landing brings a test to a function that stood, and the change has that function
// ask for the new key: the test's record does not hold it, and no code named the key
// before.
func TestAKeyThatCamePicksTheOlderRecordsWhoseCodeTheChangeHasNameIt(t *testing.T) {
	t.Parallel()
	const lib = fixturePrefix + "libs/"
	const test = "func TestSell(t *testing.T) {\n\tif got := Sell(); got != \"F\" {\n\t\tt.Fatal(got)\n\t}\n}\n"
	off := func(key string) string {
		return goFile("beta", "func Name() string { return \"beta\" }\n\nfunc Off() bool { return !text.Has(\""+key+"\") }\n", lib+"text")
	}
	files := textFiles()
	maps.Copy(files, map[string]string{
		"libs/beta/beta.go":      off("gone.f"),
		"libs/beta/beta_test.go": goFile("beta", "func TestName(t *testing.T) {\n\tif Name() != \"beta\" {\n\t\tt.Fatal(Name())\n\t}\n}\n", "testing"),
		"libs/shop/shop.go":      goFile("shop", "func Sell() string { return text.Text(\"kept.f\") }\n", lib+"text"),
		"libs/shop/shop_test.go": goFile("shop", test, "testing"),
		"libs/calm/calm.go":      goFile("calm", "func Sell() string { return text.Text(\"kept.f\") }\n", lib+"text"),
		"libs/calm/calm_test.go": goFile("calm", test, "testing"),
	})
	w := newRealWorkspace(t, files)
	recorded := w.record()
	landed := w.commit(map[string]string{
		"libs/shop/shop.go": goFile("shop", "func Sell() string {\n\tif !beta.Off() {\n\t\treturn \"\"\n\t}\n\treturn text.Text(\"kept.f\")\n}\n", lib+"beta", lib+"text"),
		"libs/calm/calm.go": goFile("calm", "func Sell() string { return text.Text(\"more.f\") }\n", lib+"text"),
	})
	w.holds("a key came, and code asks for it", map[string]string{"libs/text/data/app.json": withKey, "libs/beta/beta.go": off("beta.f")}, w.results(), recorded, landed,
		[]string{"libs/shop TestSell"}, []string{"libs/shop TestSell", "libs/text TestRules"})
}

// A template calls a method, so that no name shows which tests come to it: one did
// when it was recorded, and another does since a landing, which changed the code of
// both. The first one's binary holds code that names the method, and which it did
// not execute.
func TestAKeyThatCamePicksEveryOlderRecordWhereATemplateReadsTheKeys(t *testing.T) {
	t.Parallel()
	const lib = fixturePrefix + "libs/"
	const page = "func Size() string {\n\tvar out strings.Builder\n\tif err := template.Must(template.New(\"\").Parse(\"{{len .Names}}\")).Execute(&out, text.Load()); err != nil {\n\t\tpanic(err)\n\t}\n\treturn out.String()\n}\n"
	files := textFiles()
	maps.Copy(files, map[string]string{
		"libs/page/page.go":      goFile("page", page, "strings", "text/template", lib+"text"),
		"libs/page/page_test.go": goFile("page", "func TestSize(t *testing.T) {\n\tif Size() == \"0\" {\n\t\tt.Fatal(\"no key\")\n\t}\n}\n\nfunc TestList(t *testing.T) {\n\tif len(list.Names()) == 0 {\n\t\tt.Fatal(\"no key\")\n\t}\n}\n", "testing", lib+"list"),
		"libs/list/list.go":      goFile("list", "func Names() []string { return text.Load().Names() }\n", lib+"text"),
		"libs/shop/shop.go":      goFile("shop", "func Sell() string { return text.Text(\"kept.f\") }\n", lib+"text"),
		"libs/shop/shop_test.go": goFile("shop", "func TestSell(t *testing.T) {\n\tif got := Sell(); got != \"F\" {\n\t\tt.Fatal(got)\n\t}\n}\n", "testing"),
	})
	w := newRealWorkspace(t, files)
	recorded := w.record()
	landed := w.commit(map[string]string{
		"libs/page/page.go": goFile("page", strings.Replace(page, "panic(err)", "panic(err.Error())", 1), "strings", "text/template", lib+"text"),
		"libs/shop/shop.go": goFile("shop", "func Sell() string {\n\tif page.Size() != \"2\" {\n\t\treturn page.Size()\n\t}\n\treturn text.Text(\"kept.f\")\n}\n", lib+"page", lib+"text"),
	})
	w.holds("a key came", map[string]string{"libs/text/data/app.json": withKey}, w.results(), recorded, landed,
		[]string{"libs/shop TestSell"}, []string{"libs/page TestList", "libs/page TestSize", "libs/shop TestSell", "libs/text TestRules"})
}

// The code that asks for a new key may lie in the library that holds the file, in a
// second library or in a program, each of a module of its own. A test with an older
// record runs where one of its processes may hold that code: its test binary, or a
// program that it may start now, of which its record knows nothing.
func TestAKeyThatCamePicksTheOlderRecordsWhoseProcessesMayAskForIt(t *testing.T) {
	t.Parallel()
	const textPkg, words, program = fixturePrefix + "libs/text", fixturePrefix + "more/words", fixturePrefix + "apps/"
	const kept, more = "text.Text(\"kept.f\")", "text.Text(\"more.f\")"
	// asks is a function that answers something else once the file has the new key.
	const asks = "func Word() string {\n\tif text.Has(\"beta.f\") {\n\t\treturn \"beta\"\n\t}\n\treturn " + kept + "\n}\n"
	const asking = "func main() { os.Stdout.WriteString(Word()) }\n\n" + asks
	returns := func(fn, call string) string { return "func " + fn + "() string { return " + call + " }\n" }
	wants := func(test, call string) string {
		return "func " + test + "(t *testing.T) {\n\tif got := " + call + "; got != \"F\" {\n\t\tt.Fatalf(\"got %q\", got)\n\t}\n}\n"
	}
	files := textFiles()
	maps.Copy(files, map[string]string{
		"go.work":     "go 1.27\n\nuse (\n\t./apps\n\t./libs\n\t./more\n)\n",
		"apps/go.mod": "module " + fixturePrefix + "apps\n\ngo 1.27\n",
		"more/go.mod": "module " + fixturePrefix + "more\n\ngo 1.27\n",
		// This program asks for the key before the file has it.
		"apps/early/main.go":     goFile("main", asking, "os", textPkg),
		"more/words/words.go":    goFile("words", returns("Word", kept), textPkg),
		"libs/till/till.go":      goFile("till", returns("Sell", kept), textPkg),
		"libs/till/till_test.go": goFile("till", wants("TestSell", "Sell()"), "testing"),
		"libs/desk/desk.go":      goFile("desk", returns("Title", kept)+"\n"+returns("Show", kept), textPkg),
		"libs/desk/desk_test.go": goFile("desk", wants("TestTitle", "Title()")+"\n"+wants("TestShow", "Show()"), "testing"),
	})
	w := newRealWorkspace(t, files)
	first, recorded := w.git("rev-parse", "HEAD"), w.record()
	// starts is desk.go whose Show starts a program, and whose Title is another too.
	starts := func(name string) string {
		return goFile("desk", returns("Title", more)+"\nfunc Show() string {\n\tout, err := exec.Command(\"go\", \"run\", \""+program+name+"\").Output()\n\tif err != nil {\n\t\treturn err.Error()\n\t}\n\treturn string(out)\n}\n", "os/exec", textPkg)
	}
	sells := func(call string, imports ...string) string { return goFile("till", returns("Sell", call), imports...) }
	const rules, sell, show = "libs/text TestRules", "libs/till TestSell", "libs/desk TestShow"
	for _, c := range []struct {
		name          string
		landed        map[string]string
		breaks, picks []string
	}{
		{"a program that no test starts", map[string]string{"apps/late/main.go": goFile("main", asking, "os", textPkg), "libs/till/till.go": sells(more, textPkg)}, nil, []string{rules}},
		{"the package of the file", map[string]string{"libs/text/word.go": goFile("text", strings.ReplaceAll(asks, "text.", "")), "libs/till/till.go": sells("text.Word()", textPkg)}, []string{sell}, []string{show, "libs/desk TestTitle", rules, sell}},
		{"a package that the code of a test imports since", map[string]string{"more/words/words.go": goFile("words", asks, textPkg), "libs/till/till.go": sells("words.Word()", words)}, []string{sell}, []string{rules, sell}},
		{"a package that a test file alone imports since", map[string]string{"more/words/words.go": goFile("words", asks, textPkg), "libs/till/till_test.go": goFile("till", wants("TestSell", "words.Word()"), "testing", words)}, []string{sell}, []string{rules, sell}},
		{"a program that landed, and that a test starts since", map[string]string{"apps/late/main.go": goFile("main", asking, "os", textPkg), "libs/desk/desk.go": starts("late")}, []string{show}, []string{show, rules}},
		{"a program that stood, and that a test starts since", map[string]string{"libs/desk/desk.go": starts("early")}, []string{show}, []string{show, rules}},
	} {
		w.git("reset", "-q", "--hard", first)
		landed := w.commit(c.landed)
		w.holds("the key is asked for by "+c.name, map[string]string{"libs/text/data/app.json": withKey}, w.results(), recorded, landed, c.breaks, c.picks)
	}
}
