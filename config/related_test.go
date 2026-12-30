// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package config_test

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/config"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// The related section is read as written, and has the neutral share and time where
// it says none; a config without the section has none.
func TestARelatedSectionIsReadAsWritten(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, file string
		want       *testimpact.Related
	}{
		{"none", "version: 1\n", nil},
		{"the least", "version: 1\nrelated: {sources: [\"libs/{name}/\"], tests: [\"e2e/{name}/\"]}\n", &testimpact.Related{
			Sources: []string{"libs/{name}/"}, Tests: []string{"e2e/{name}/"}, Share: 20, WholeUpTo: 100 * time.Minute,
		}},
		{"services alone", "version: 1\nrelated: {services: {orders: {sources: [shop/cart.go, \"**/orders.sql\"], tests: [e2e/desk/]}}}\n", &testimpact.Related{
			Services: map[string]testimpact.Service{"orders": {Sources: []string{"shop/cart.go", "**/orders.sql"}, Tests: []string{"e2e/desk/"}}}, Share: 20, WholeUpTo: 100 * time.Minute,
		}},
		{"all of it", `version: 1
related:
  sources: ["libs/{name}/", "db/{name}.sql", "app/setup_{name}_*"]
  tests: ["e2e/{name}/"]
  except: [platform, http-kit]
  services:
    payments: {tests: [e2e/billing/]}
    web: {sources: [web/], tests: [e2e/harness/web/, e2e/desk/]}
  always: [e2e/tenants, e2e/markers]
  share: 35
  wholeUpTo: 2h
`, &testimpact.Related{
			Sources: []string{"libs/{name}/", "db/{name}.sql", "app/setup_{name}_*"}, Tests: []string{"e2e/{name}/"}, Except: []string{"platform", "http-kit"},
			Services: map[string]testimpact.Service{"payments": {Tests: []string{"e2e/billing/"}}, "web": {Sources: []string{"web/"}, Tests: []string{"e2e/harness/web/", "e2e/desk/"}}},
			Always:   []string{"e2e/tenants", "e2e/markers"}, Share: 35, WholeUpTo: 2 * time.Hour,
		}},
	} {
		got, err := config.Parse([]byte(c.file), "x.yaml")
		if err != nil || !reflect.DeepEqual(got.Related, c.want) {
			t.Errorf("%s: %v, related = %+v, want %+v", c.name, err, got.Related, c.want)
		}
	}
}

// A related section is refused, naming its key, where a name cannot be read from a
// pattern, where a service is one and none, or says nothing, and where the section
// says of no code or of no test whose it is.
func TestARelatedSectionIsRefusedNamingTheKey(t *testing.T) {
	t.Parallel()
	const whole = `sources: ["libs/{name}/"], tests: ["e2e/{name}/"]`
	for _, c := range []struct{ name, related, says string }{
		{"an empty section", `{}`, "related.sources is empty"},
		{"no tests", `{sources: ["libs/{name}/"]}`, "related.tests is empty"},
		{"no sources", `{tests: ["e2e/{name}/"]}`, "related.sources is empty"},
		{"tests of a service and no sources", `{tests: ["e2e/{name}/"], services: {web: {tests: [e2e/web/]}}}`, "related.sources is empty"},
		{"a pattern without a name", `{sources: [libs/orders/], tests: ["e2e/{name}/"]}`, "related.sources[0] is \"libs/orders/\": a pattern of a service holds {name} once"},
		{"a pattern with two", `{sources: ["libs/{name}/{name}/"], tests: ["e2e/{name}/"]}`, "related.sources[0]"},
		{"a pattern with another word", `{sources: ["libs/{name}/", "{context}/{name}/"], tests: ["e2e/{name}/"]}`, "related.sources[1]"},
		{"a name that a star follows", `{sources: ["app/setup_{name}*"], tests: ["e2e/{name}/"]}`, "related.sources[0] is \"app/setup_{name}*\": nothing says where the name ends"},
		{"a star before the name", `{sources: ["app/*_{name}.go"], tests: ["e2e/{name}/"]}`, "related.sources[0]"},
		{"a pattern under any directory", `{sources: ["**/{name}.go"], tests: ["e2e/{name}/"]}`, "related.sources[0]"},
		{"an absolute pattern", `{sources: ["/libs/{name}/"], tests: ["e2e/{name}/"]}`, "related.sources[0]"},
		{"tests that are files", `{sources: ["libs/{name}/"], tests: ["e2e/{name}_test.go"]}`, "related.tests[0] is \"e2e/{name}_test.go\": the folder of the test packages is wanted"},
		{"tests of a star", `{sources: ["libs/{name}/"], tests: ["e2e/{name}_*"]}`, "related.tests[0]"},
		{"a name that is a path", `{` + whole + `, except: [platform/http]}`, "related.except[0]"},
		{"an empty name", `{` + whole + `, except: [""]}`, "related.except[0]"},
		{"a service called by a path", `{` + whole + `, services: {a/b: {tests: [e2e/a/]}}}`, "related.services.a/b"},
		{"a service that says nothing", `{` + whole + `, services: {web: {}}}`, "related.services.web names no sources and no tests"},
		{"a service without a value", "{" + whole + ", services: {web: }}", "related.services.web names no sources and no tests"},
		{"a service that is none", `{` + whole + `, except: [web], services: {web: {tests: [e2e/desk/]}}}`, "related.services.web is a name of related.except too"},
		{"a service's tests that are a file", `{` + whole + `, services: {web: {tests: [e2e/desk]}}}`, "related.services.web.tests[0]"},
		{"a service's tests under any directory", `{` + whole + `, services: {web: {tests: ["**/desk"]}}}`, "related.services.web.tests[0]"},
		{"an unknown key of a service", `{` + whole + `, services: {web: {source: [web/]}}}`, "related.services.web.source"},
		{"a package with ..", `{` + whole + `, always: [../e2e]}`, "related.always[0]"},
		{"a package with a closing slash", `{` + whole + `, always: [e2e/tenants/]}`, "related.always[0]"},
		{"a share of none", `{` + whole + `, share: 0}`, "related.share"},
		{"a share of more than all", `{` + whole + `, share: 101}`, "related.share is 101"},
		{"a time without a unit", `{` + whole + `, wholeUpTo: 100}`, "related.wholeUpTo"},
		{"no time", `{` + whole + `, wholeUpTo: 0m}`, "related.wholeUpTo"},
		{"an unknown key", `{` + whole + `, exclude: [x]}`, "related.exclude"},
	} {
		_, err := config.Parse([]byte("version: 1\nrelated: "+c.related+"\n"), "x.yaml")
		if !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want %s saying %q", c.name, err, entry.CodeUsage, c.says)
		}
	}
}

// The example of docs/config.md is valid.
func TestTheRelatedExampleIsValid(t *testing.T) {
	t.Parallel()
	guide, err := os.ReadFile("../docs/config.md")
	if err != nil {
		t.Fatalf("read the guide: %v", err)
	}
	_, after, found := strings.Cut(string(guide), "```yaml\nrelated:\n")
	example, _, closed := strings.Cut(after, "```\n")
	if !found || !closed {
		t.Fatal("docs/config.md holds no example of the related section")
	}
	got, err := config.Parse([]byte("version: 1\nrelated:\n"+example), "docs/config.md")
	if err != nil || len(got.Related.Sources) != 3 || !slices.Equal(got.Related.Services["payments"].Tests, []string{"e2e/billing/"}) || !slices.Equal(got.Related.Always, []string{"e2e/tenants"}) {
		t.Errorf("%v, related = %+v, want the example of the guide", err, got.Related)
	}
}
