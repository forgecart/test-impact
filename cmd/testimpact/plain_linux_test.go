// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"maps"
	"testing"
)

// A variable that a plain calculation makes as every process starts, of the standard
// library, of the language or of a function of the workspace, reaches the tests of the
// code that reads it: no other can tell that it ran. What only looks like one does more
// than make its value, and tests that never read it fail for it: an append writes
// behind a slice that others hold, a constant runs code of its own to be printed, and
// a name in the initialiser moves two other variables of the package. Those reach
// every test that links it, and one that may fail as the process starts a test of each
// binary.
func TestAPlainCalculationReachesTheTestsThatReadIt(t *testing.T) {
	t.Parallel()
	plain := func(imports, value string) string {
		return "package plain\n\nimport (\n" + libsImport("reg") + "\t\"strings\"\n" + imports + ")\n\nvar whole = []string{\"a\", \"b\", \"c\"}\n\nvar head = whole[:1]\n\nvar V = " + value + "\n\n" +
			"func Read() string { return V }\n\nfunc Whole() string { return strings.Join(whole, \"\") }\n\nfunc text(of ...string) string {\n\tconst sep = \",\"\n\tall := strings.Join(of, sep)\n\treturn strings.TrimSpace(all)\n}\n\n" +
			"type kind string\n\nconst loud kind = \"loud\"\n\nfunc (k kind) String() string {\n\treg.Add(string(k))\n\treturn string(k)\n}\n"
	}
	// first hands on use, which names later: it waits for what the initialiser of later names.
	turn := func(imports, later string) string {
		return "package turn\n\nimport (\n" + libsImport("reg") + imports + ")\n\nvar later = " + later + "\n\nvar first = hand(\"first\", use)\n\nvar last = reg.Add(\"last\")\n\n" +
			"func hand(name string, _ func() string) int { return reg.Add(name) }\n\nfunc use() string { return later }\n"
	}
	lone := func(within string) string {
		return "package lone\n\nimport \"net/netip\"\n\nvar within = netip.MustParsePrefix(\"" + within + "\")\n\nfunc Bits() int { return within.Bits() }\n"
	}
	// held keeps the packages that the changes import in every binary of the recording.
	held := "package reg\n\nimport (\n\t_ \"fmt\"\n\t_ \"net/netip\"\n\t_ \"slices\"\n\t_ \"strconv\"\n\t_ \"strings\"\n\t_ \"time\"\n)\n"
	files := reachedModule("")
	maps.Copy(files, map[string]string{
		"libs/reg/held.go":          held,
		"libs/plain/plain.go":       plain("", "\"old\""),
		"libs/plain/read_test.go":   calls("plain", "", "TestRead", "Read()", "\"old\""),
		"libs/plain/whole_test.go":  calls("plain", "", "TestWhole", "Whole()", "\"abc\""),
		"libs/plain/other_test.go":  calls("plain", "", "TestOther", "1", "1"),
		"libs/desk/desk_test.go":    calls("desk", libsImport("reg")+libsImport("plain"), "TestDesk", "len(reg.Names()) + len(plain.Whole())", "3"),
		"libs/desk/through_test.go": calls("desk", libsImport("plain"), "TestThrough", "plain.Read()", "\"old\""),
		"libs/lone/lone.go":         lone("10.0.0.0/8"),
		"libs/lone/lone_test.go":    calls("lone", "", "TestLone", "1", "1"),
		"libs/turn/turn.go":         turn("", "\"later\""),
		"libs/turn/turn_test.go":    calls("turn", libsImport("reg"), "TestTurn", "reg.Names()[0]", "\"first\""),
	})
	w := newRealWorkspace(t, files)
	base, before, recorded := w.git("rev-parse", "HEAD"), w.results(), w.record()
	reads := []string{"libs/desk TestThrough", "libs/plain TestRead"}
	every := []string{"libs/desk TestDesk", "libs/desk TestThrough", "libs/plain TestOther", "libs/plain TestRead", "libs/plain TestWhole"}
	w.holds("text of numbers and of a time, by functions of the standard library and of the package",
		map[string]string{"libs/plain/plain.go": plain("\t\"fmt\"\n\t\"strconv\"\n\t\"time\"\n", "text(strconv.Itoa(len(whole)), fmt.Sprintf(\"%s-%03d\", strings.ToUpper(\"a\"), 7), time.Unix(0, 0).UTC().Format(time.RFC3339))")},
		before, recorded, base, reads, reads)
	w.holds("an append to a copy",
		map[string]string{"libs/plain/plain.go": plain("\t\"slices\"\n", "text(append(slices.Clone(head), \"z\")...)")}, before, recorded, base, reads, reads)
	w.holds("an append that writes behind a slice",
		map[string]string{"libs/plain/plain.go": plain("", "text(append(head, \"z\")...)")}, before, recorded, base,
		[]string{"libs/desk TestThrough", "libs/plain TestRead", "libs/plain TestWhole"}, every)
	w.holds("a constant that registers as it is printed",
		map[string]string{"libs/plain/plain.go": plain("\t\"fmt\"\n", "fmt.Sprint(loud)")}, before, recorded, base,
		[]string{"libs/desk TestDesk", "libs/desk TestThrough", "libs/plain TestRead"}, every)
	w.holds("a calculation with the variable that acts last",
		map[string]string{"libs/turn/turn.go": turn("\t\"strconv\"\n", "strconv.Itoa(last)")}, before, recorded, base,
		[]string{"libs/turn TestTurn"}, []string{"libs/turn TestTurn"})
	// The process ends before a test runs, and so none of them reports.
	w.holds("a constant that does not parse",
		map[string]string{"libs/lone/lone.go": lone("10.0.0.0/99")}, before, recorded, base, nil, []string{"libs/lone TestLone"})
}
