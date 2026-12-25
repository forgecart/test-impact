// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The cases of this file are initialisers that a change adds to libs/v/v.go of
// pureTree: plain calculations, which reach no test for as long as none reads the
// variable but the cheapest of each binary where one may fail at start; and what
// only looks like one, which reaches every test.

// plainFile is libs/v/v.go with decls beside pattern, and with the imports, one to a
// word; plainMore are the files that it calls.
func plainFile(imports, decls string) string {
	lines := ""
	for at := range strings.FieldsSeq(imports) {
		name, importPath, named := strings.Cut(at, "=")
		if !named {
			name, importPath = "", at
		}
		lines += strings.TrimRight("\t"+name, " ") + strings.Repeat(" ", min(len(name), 1)) + "\"" + importPath + "\"\n"
	}
	return pureFile(lines, "var pattern = regexp.MustCompile(digits)\n\n"+decls)
}

var plainMore = map[string]string{
	"libs/g/plain.go": "package g\n\nimport (\n\t\"fmt\"\n\t\"slices\"\n\t\"strings\"\n\t\"time\"\n)\n\nvar kept = []string{\"a\", \"b\"}\n\n" +
		"func Kept(more ...string) []string { return append(slices.Clone(kept), more...) }\n\n" +
		"func Behind(more ...string) []string { return append(more, \"behind\") }\n\n" +
		"type Box struct{ texts func() *[]string }\n\nfunc Boxed(texts ...string) Box {\n\tconst sep = \",\"\n\tall := strings.Join(texts, sep)\n\theld := &[]string{all}\n\treturn Box{texts: func() *[]string { return held }}\n}\n\n" +
		"func Printed(what any) string { return fmt.Sprint(what) }\n\nfunc Counted(n int, wait time.Duration) string { return fmt.Sprintf(\"%d in %s\", n, wait) }\n\n" +
		"func Half(n int) int { return n / 2 }\n\nfunc Ratio(n, of int) int { return n / of }\n\nfunc Ran(f func() int) int { return f() }\n\n" +
		"func (c Code) String() string {\n\tkept = append(kept, string(c))\n\treturn string(c)\n}\n\n" +
		"type Wait time.Duration\n\ntype Alias = Code\n\ntype Kind Code\n\nfunc Looped(texts ...string) (all string) {\n\tfor _, text := range texts {\n\t\tall += text\n\t}\n\treturn all\n}\n",
}

func TestAPlainCalculationReachesOnlyWhoReadsIt(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, imports, decls string
		// fails is set where the cheapest test of each binary has to run.
		fails bool
	}{
		{"text, of a variable too", "strings", "var words = strings.Join(strings.Fields(strings.ToUpper(from)+digits), \",\")", false},
		{"bytes", "bytes", "var words = bytes.TrimSpace(bytes.Repeat([]byte(from), 3))", false},
		{"numbers as text", "strconv", "var words = strconv.FormatInt(int64(g.Year), 16) + strconv.Quote(from)", false},
		{"paths", "path path/filepath", "var file = filepath.Join(\"srv\", path.Base(from))", false},
		{"encodings", "encoding/base64 encoding/hex html net/url", "var key = base64.RawURLEncoding.Strict()\n\nvar words = html.EscapeString(url.QueryEscape(from)) + hex.EncodeToString([]byte(from)) + base64.StdEncoding.EncodeToString([]byte(from))", false},
		{"an encoding of an alphabet", "encoding/base64", "var key = base64.NewEncoding(digits)", true},
		{"a digest", "crypto/sha256", "var sum = sha256.Sum256([]byte(from))", false},
		{"addresses", "net net/netip", "var at = net.JoinHostPort(netip.AddrFrom4([4]byte{127, 0, 0, 1}).String(), \"80\")", false},
		{"an address of a constant text", "net/netip", "var at = netip.MustParsePrefix(\"10.0.0.0/8\").Masked()", true},
		{"a pattern of a quoted constant", "", "var quoted = regexp.MustCompile(regexp.QuoteMeta(digits) + \"$\")", true},
		{"times", "time", "var at = time.Date(2020, time.March, 1, 12, 0, 0, 0, time.UTC).Add(36 * time.Hour)\n\nvar words = at.Add(time.Minute).Sub(at).String() + time.Unix(0, 0).UTC().Format(time.RFC3339)", false},
		{"a time in a zone that is made there", "time", "var at = time.Date(2020, 3, 1, 12, 0, 0, 0, time.FixedZone(\"\", 3600)).Format(from)", false},
		{"a time that names its zone later", "time", "var at = time.Unix(0, 0)", false},
		{"text of numbers and of times", "fmt time", "var words = fmt.Sprintf(\"%s in %d, %v\", from, g.Year, 2*time.Minute)\n\nvar errBadly = fmt.Errorf(\"no %s\", from)", false},
		{"the language's own", "", "var words, size, most = append([]string{\"a\"}, from), len(from), max(g.Year, 1)\n\nvar table, list, at = make(map[string]int, 4), make([]string, 0, len(from)), new(int)", false},
		{"more room than there may be", "", "var list = make([]string, g.Year)", true},
		{"more of it than its length", "", "var list, some = make([]string, 2, 4), make([]string, 0, len(from))", false},
		{"a division by a constant", "time", "var half, over = len(from) / 2, len(from) > g.Year\n\nvar wait = time.Duration(len(from)) % time.Second", false},
		{"a list that is copied first", "slices", "var names = []string{\"a\"}\n\nvar more = append(slices.Clone(names), from)\n\nvar again = append(slices.Clip(names), from)", false},
		{"an element that is compared with a constant", "slices", "var names = []string{\"a\"}\n\nvar has = slices.Contains(names, digits)", false},
		{"types by another's name", "time", "var wait, name, kind = g.Wait(time.Second), g.Alias(from), g.Kind(from)", false},
		{"keys that are constants", "", "var table = map[g.Code]error{g.NotFound: errors.New(\"none\"), digits: nil}", false},
		{"a field of a type that no source shows", "example.org/tool", "var run = &tool.Tool{Name: digits, Run: errors.New(from)}", false},
		{"a function by its type and by its name", "reflect runtime", "var text = (*g.Error).Error\n\nvar names = runtime.FuncForPC(reflect.ValueOf((*g.Error).Error).Pointer()).Name() + runtime.FuncForPC(reflect.ValueOf(g.New).Pointer()).Name()\n\nvar typ = reflect.TypeFor[g.Error]()", false},
		{"a replacer that is used at once", "strings", "var words = strings.NewReplacer(\"a\", \"b\").Replace(from)", false},
		{"a function that reads a variable of its package", "", "var all = g.Kept(\"c\", from)\n\nvar errWrapped = g.Wrap(\"wrapped\")", false},
		{"a function that is passed a slice, and one that passes its own on", "", "var one, two = g.Joined([]string{\"a\"}...), g.Passed(\"a\")", false},
		{"a function that declares names for itself", "", "var box = g.Boxed(\"a\", from)", false},
		{"a function that is handed one", "", "var one, two = g.Hooked(g.NotFound, func() {}), g.HookedAll(g.NotFound, func() {})", false},
		{"a function that prints what it is handed", "time", "var words = g.Counted(len(from), time.Minute)", false},
		{"a function that divides by a constant", "", "var half = g.Half(len(from))", false},
		{"a function that divides constants", "", "var ratio = g.Ratio(g.Year, 0)", true},
		{"a pattern that a function compiles of a constant", "", "var form = compile(`^` + digits)", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			was, is := plainFile(c.imports, "var _ = errors.New"), plainFile(c.imports, c.decls)
			plan := purePlan(t, was, plainMore, map[string][2]string{"libs/v/v.go": {was, is}})
			got, reasons := picksOf(t, plan)
			var want []string
			if c.fails {
				want = []string{"e2e/a TestFast", "e2e/b TestQuick"}
			}
			if !slices.Equal(got, want) {
				t.Errorf("picked %q, want %q (reasons %q)", got, want, reasons)
			}
		})
	}
}

func TestWhatOnlyLooksLikeAPlainCalculationReachesEveryLinker(t *testing.T) {
	t.Parallel()
	const unknown = ", which is not known to act on its arguments alone"
	cases := []struct {
		name, imports, decls, why string
	}{
		{"an append to a list that others hold", "", "var names = make([]string, 1, 2)\n\nvar more = append(names, from)", "more is not pure: it calls append with names, and may write behind it, where others may look"},
		{"one by a conversion", "", "type texts []string\n\nvar names = make([]string, 1, 2)\n\nvar more = append(texts(names), from)", "more is not pure: it calls append with texts(names), and may write behind it, where others may look"},
		{"one by a function", "", "var names = make([]string, 1, 2)\n\nvar more = g.Behind(names...)", "more is not pure: it calls g.Behind, whose result is not pure: it calls append with more, and may write behind it, where others may look"},
		{"a constant whose type prints itself", "fmt", "var words = fmt.Sprint(g.NotFound)", "words is not pure: it calls fmt.Sprint with g.NotFound, which may run code of its own to print"},
		{"one that a function prints", "", "var words = g.Printed(g.NotFound)", "words is not pure: it calls g.Printed, whose result is not pure: it calls fmt.Sprint with what, which may run code of its own to print"},
		{"a list that is printed", "fmt", "var words = fmt.Sprint([]any{from}...)", "words is not pure: it calls fmt.Sprint with []any{…}, and what these are the text does not show"},
		{"the clock of a time in the zone of the system", "time", "var words = time.Unix(0, 0).String()", "words is not pure: it calls time.Unix(0, 0).String" + unknown},
		{"the clock of a time that a variable holds", "time", "var at = time.Date(2020, 3, 1, 12, 0, 0, 0, time.UTC)\n\nvar words = at.String()", "words is not pure: it calls at.String" + unknown},
		{"an encoding that a variable holds", "encoding/base64", "var key = base64.StdEncoding\n\nvar words = key.EncodeToString([]byte(from))", "words is not pure: it calls key.EncodeToString" + unknown},
		{"a pattern of a variable", "strings", "var form = regexp.MustCompile(strings.ToUpper(from))", "form is not pure: it calls regexp.MustCompile with strings.ToUpper(from), which is no constant"},
		{"a function that is handed to one", "strings", "var words = strings.Map(func(r rune) rune { return r }, from)", "words is not pure: it calls strings.Map" + unknown},
		{"a function that runs what it is handed", "", "var ran = g.Ran(func() int { return 1 })", "ran is not pure: it calls g.Ran, whose result is not pure: it calls f" + unknown},
		{"a function that loops", "", "var words = g.Looped(from)", "words is not pure: it calls g.Looped" + unknown},
		{"a division by a variable", "", "var of int\n\nvar half = len(from) / of", "half is not pure: it evaluates len(from) / of, which may fail or act at run time"},
		{"two variables that are compared", "", "var one, two any\n\nvar same = one == two || len(from) > 1", "same is not pure: it evaluates one == two, which may fail or act at run time"},
		{"what may fail for some processes", "", "var on = len(from) > 1\n\nvar short = on && compile(\"(\") == nil", "short is not pure: it evaluates on && compile(\"(\") == nil, which may fail or act at run time"},
		{"as much room as a variable says", "", "var size int\n\nvar list = make([]string, size)", "list is not pure: it calls make with size, which is no constant"},
		{"a length that may be more than the room", "", "var list = make([]string, 4, len(from))", "list is not pure: it calls make with len(from), which is no constant"},
		{"a key that may be of any type", "", "var kind any\n\nvar table = map[any]error{kind: errors.New(\"none\")}", "table is not pure: a key of its literal, kind, may fail to hash"},
		{"a name of the package that may be a key", "example.org/tool", "var Name any\n\nvar table = tool.Table{Name: errors.New(\"none\")}", "table is not pure: a key of its literal, Name, may fail to hash"},
		{"a field of what a call returns", "", "var code = g.New(g.NotFound, from).Text", "code is not pure: it selects g.New(g.NotFound, from).Text on a value"},
		{"the package's own len", "", "func len(string) int { return g.Register(nil) }\n\nvar size = len(from)", "size is not pure: it calls len, whose result is not pure: it calls g.Register" + unknown},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			was, is := plainFile(c.imports, "var _ = errors.New"), plainFile(c.imports, c.decls)
			plan := purePlan(t, was, plainMore, map[string][2]string{"libs/v/v.go": {was, is}})
			got, reasons := picksOf(t, plan)
			if !slices.Equal(got, everyPureTest) {
				t.Errorf("picked %q, want every test (reasons %q)", got, reasons)
			}
			if reason := reasons["e2e/b TestSlow"]; !strings.HasSuffix(reason, "the initialiser of "+c.why) {
				t.Errorf("reason %q, want one that ends %q", reason, "the initialiser of "+c.why)
			}
		})
	}
}

// What a package outside the workspace declares is read from the source that the tests
// are built from.
func TestAPlainCalculationMayNameWhatAnotherModuleDeclares(t *testing.T) {
	t.Parallel()
	const tool = "package tool\n\ntype Kind string\n\ntype Four [4]int\n\nconst Name = \"tool\"\n\nvar Now any = \"now\"\n"
	cases := []struct{ name, source, decls, why string }{
		{"a constant as a key", tool, "var table = map[any]error{tool.Name: errors.New(\"none\")}", ""},
		{"a variable as one", tool, "var table = map[any]error{tool.Now: errors.New(\"none\")}", "table is not pure: a key of its literal, tool.Now, may fail to hash"},
		{"a conversion", tool, "var kind = tool.Kind(from + digits)", ""},
		{"one that can fail", tool, "var four = tool.Four([]int{1})", "four is not pure: it calls tool.Four, which is not known to act on its arguments alone"},
		{"one whose source is not at hand", "", "var kind = tool.Kind(from + digits)", "kind is not pure: it calls tool.Kind, which is not known to act on its arguments alone"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			was, is := plainFile("example.org/tool", "var _ = errors.New"), plainFile("example.org/tool", c.decls)
			src := source{old: pureTree(was), updated: pureTree(is)}
			if c.source != "" {
				src.updated["/example.org/tool/tool.go"] = c.source
			}
			plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: pureMap(),
				Tests:   map[string][]string{"e2e/a": {"TestRead", "TestOther", "TestFast"}, "e2e/b": {"TestSlow", "TestQuick"}},
				Source:  beyond{src},
				Changes: []testimpact.Change{{Path: "libs/v/v.go", Status: 'M'}},
			})
			got, reasons := picksOf(t, plan)
			var want []string
			if c.why != "" {
				want = everyPureTest
			}
			if !slices.Equal(got, want) || c.why != "" && !strings.HasSuffix(reasons["e2e/b TestSlow"], "the initialiser of "+c.why) {
				t.Errorf("picked %q for %q, want %q for %q", got, reasons, want, c.why)
			}
		})
	}
}

// Go makes the variables of a package in the order of their declaration, each after
// those that its initialiser names, by itself or by the functions that it names. first
// hands on hook, which names later: where the initialiser of later names second, that
// one is made before first.
func TestAPlainCalculationThatMovesTwoOthersReachesEveryLinker(t *testing.T) {
	t.Parallel()
	const two = "\n\nvar first, second = g.Register(hook), g.Register(nil)\n\nfunc hook() { println(later) }\n\nfunc total() int { return second }"
	const moves = "it makes its value of what its own package holds, and what that names may decide which variable of the package acts first"
	cases := []struct {
		name, was, is, more, why string
	}{
		{"by a calculation", "1", "min(second, 2)", two, "the initialiser of later is not pure: " + moves},
		{"by one before the change", "min(second, 2)", "min(1, 2)", two, "the old initialiser of later is not pure: " + moves},
		{"by a function that reads it", "1", "total()", two, "the initialiser of later is not pure: " + moves},
		{"by a function that is handed on", "1", "g.Hooked(g.NotFound, func() { println(second) }) != nil", two, "the initialiser of later is not pure: it hands on a function that runs later, and what that names may decide which variable of the package acts first"},
		{"where one of them only reads a variable", "1", "min(seen, 2)", "\n\nvar names = []string{\"a\"}\n\nvar first, seen = add(hook), len(names)\n\nfunc add(func()) int {\n\tnames = nil\n\treturn 0\n}\n\nfunc hook() { println(later) }", "the initialiser of later is not pure: " + moves},
		{"where no function waits for it", "1", "min(second, 2)", "\n\nvar first, second = g.Register(nil), g.Register(nil)", ""},
		{"where only one of them can tell", "1", "min(second, 2)", "\n\nvar first, second = g.Register(hook), 2\n\nfunc hook() { println(later) }", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			was, is := plainFile("", "var later = "+c.was+c.more), plainFile("", "var later = "+c.is+c.more)
			got, reasons := picksOf(t, purePlan(t, was, plainMore, map[string][2]string{"libs/v/v.go": {was, is}}))
			var want []string
			if c.why != "" {
				want = everyPureTest
			}
			if !slices.Equal(got, want) {
				t.Errorf("picked %q, want %q (reasons %q)", got, want, reasons)
			}
			if reason := reasons["e2e/b TestSlow"]; !strings.HasSuffix(reason, c.why) {
				t.Errorf("reason %q, want one that ends %q", reason, c.why)
			}
		})
	}
}
