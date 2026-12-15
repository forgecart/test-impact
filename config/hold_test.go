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
