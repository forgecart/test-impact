// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package config_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/config"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// A kit's hold is its variable, the value that asks a binary to hold and
// the start of the line that hands the fixture over, as written; a kit
// without one holds nothing.
func TestAKitsHoldIsReadAsWritten(t *testing.T) {
	t.Parallel()
	const file = `version: 1
kit:
  protocol: use-v1
  hold: {var: EXAMPLE_TEST_HELD, value: hold, linePrefix: "testdb held "}
`
	got, err := config.Parse([]byte(file), "x.yaml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	want := &testimpact.KitHold{Var: "EXAMPLE_TEST_HELD", Value: "hold", LinePrefix: "testdb held "}
	if got.Kit == nil || !reflect.DeepEqual(got.Kit.Hold, want) {
		t.Fatalf("kit = %+v, want the hold %+v", got.Kit, want)
	}
	if got.Kit.UseVar != testimpact.NeutralUseVar || got.Kit.CatalogVar != testimpact.NeutralCatalogVar {
		t.Errorf("the kit's variables = %q and %q, want the defaults beside the hold", got.Kit.UseVar, got.Kit.CatalogVar)
	}
	plain, err := config.Parse([]byte("version: 1\nkit: {protocol: use-v1}\n"), "x.yaml")
	if err != nil || plain.Kit == nil || plain.Kit.Hold != nil {
		t.Errorf("a kit without a hold = %+v, %v; want no hold", plain.Kit, err)
	}
}

// A hold is refused, naming its key, without any of its three keys, with a
// variable that is not one or that the kit names already, with a value no
// environment can hold, and with the start of a line that holds a line end.
func TestAKitsHoldIsRefusedNamingTheKey(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, hold, says string }{
		{"no variable", `{value: hold, linePrefix: "held "}`, "kit.hold.var"},
		{"a variable of lower case", `{var: held, value: hold, linePrefix: "held "}`, "kit.hold.var"},
		{"the variable of the use file", `{var: TESTIMPACT_DB_USE, value: hold, linePrefix: "held "}`, "kit.hold.var is \"TESTIMPACT_DB_USE\", the variable of kit.useVar too"},
		{"the variable of the catalog", `{var: TESTIMPACT_DB_CATALOG, value: hold, linePrefix: "held "}`, "kit.catalogVar too"},
		{"no value", `{var: HELD, linePrefix: "held "}`, "kit.hold.value is empty"},
		{"a blank value", `{var: HELD, value: " ", linePrefix: "held "}`, "kit.hold.value is empty"},
		{"a value with a NUL byte", `{var: HELD, value: "ho\0ld", linePrefix: "held "}`, "kit.hold.value holds a NUL byte"},
		{"no line", `{var: HELD, value: hold}`, "kit.hold.linePrefix is empty"},
		{"a line's start with a line end", `{var: HELD, value: hold, linePrefix: "held\n"}`, "kit.hold.linePrefix"},
		{"a number for the value", `{var: HELD, value: 1, linePrefix: "held "}`, "kit.hold.value"},
		{"an unknown key", `{var: HELD, value: hold, linePrefix: "held ", within: 5m}`, "kit.hold.within"},
	} {
		_, err := config.Parse([]byte("version: 1\nkit:\n  protocol: use-v1\n  hold: "+c.hold+"\n"), "x.yaml")
		if !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want %s saying %q", c.name, err, entry.CodeUsage, c.says)
		}
	}
	dir := "version: 1\nkit:\n  protocol: use-v1\n  dirVar: EXAMPLE_DIR\n  hold: {var: EXAMPLE_DIR, value: hold, linePrefix: \"held \"}\n"
	if _, err := config.Parse([]byte(dir), "x.yaml"); !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), "kit.dirVar too") {
		t.Errorf("a hold of the copy's variable: %v, want %s saying it is kit.dirVar's", err, entry.CodeUsage)
	}
}

// A hold's coverVar is read as written, and refused, naming the key, where
// it is no variable, is one the kit or the hold names already, or is the
// recorder's own GOCOVERDIR.
func TestAHoldsCoverVarIsReadAndRefusedNamingTheKey(t *testing.T) {
	t.Parallel()
	got, err := config.Parse([]byte("version: 1\nkit:\n  protocol: use-v1\n  hold: {var: HELD, value: hold, linePrefix: \"held \", coverVar: HELD_COVERAGE}\n"), "x.yaml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if want := (testimpact.KitHold{Var: "HELD", Value: "hold", LinePrefix: "held ", CoverVar: "HELD_COVERAGE"}); got.Kit.Hold == nil || *got.Kit.Hold != want {
		t.Errorf("the hold = %+v, want %+v", got.Kit.Hold, want)
	}
	for _, c := range []struct{ name, coverVar, says string }{
		{"a variable of lower case", "coverage", "kit.hold.coverVar"},
		{"the hold's own variable", "HELD", `kit.hold.coverVar is "HELD", the variable of kit.hold.var too`},
		{"the variable of the use file", "TESTIMPACT_DB_USE", "the variable of kit.useVar too"},
		{"the recorder's own", "GOCOVERDIR", "kit.hold.coverVar is GOCOVERDIR"},
	} {
		_, err := config.Parse([]byte("version: 1\nkit:\n  protocol: use-v1\n  hold: {var: HELD, value: hold, linePrefix: \"held \", coverVar: "+c.coverVar+"}\n"), "x.yaml")
		if !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want %s saying %q", c.name, err, entry.CodeUsage, c.says)
		}
	}
}

// A share says that it is the kit's held fixture with held, read as
// written; held is refused without kit.hold, which alone makes one.
func TestASharesHeldIsReadAndNeedsTheKitsHold(t *testing.T) {
	t.Parallel()
	const share = "shared: [{paths: [a/], package: a, entry: \"a/a.go#Take\", why: x, held: true}]\n"
	got, err := config.Parse([]byte("version: 1\n"+share+"kit:\n  protocol: use-v1\n  hold: {var: HELD, value: hold, linePrefix: \"held \"}\n"), "x.yaml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(got.Shared) != 1 || !got.Shared[0].Held {
		t.Errorf("the shares = %+v, want one held", got.Shared)
	}
	plain, err := config.Parse([]byte("version: 1\nshared: [{paths: [a/], package: a, entry: \"a/a.go#Take\", why: x}]\n"), "x.yaml")
	if err != nil || len(plain.Shared) != 1 || plain.Shared[0].Held {
		t.Errorf("a share without held = %+v, %v; want one not held", plain.Shared, err)
	}
	for _, kit := range []string{"", "kit: {protocol: use-v1}\n"} {
		if _, err := config.Parse([]byte("version: 1\n"+share+kit), "x.yaml"); !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), "shared[0].held is true without kit.hold") {
			t.Errorf("held without kit.hold (%q): %v, want %s naming shared[0].held", kit, err, entry.CodeUsage)
		}
	}
}
