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

// The sqlc section takes sqlc's config files, the keys of the fixed
// layout, or both; each pair of the layout whole or not at all.
func TestTheSqlcSectionTakesConfigFilesOrALayout(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, section string
		want          testimpact.Sqlc
	}{
		{
			"config files alone", `{configFiles: ["**/sqlc.yaml", "**/sqlc.json", db/sqlc/, tools/sqlc.yml]}`,
			testimpact.Sqlc{ConfigFiles: []string{"**/sqlc.yaml", "**/sqlc.json", "db/sqlc/", "tools/sqlc.yml"}},
		},
		{
			"the query layout alone", `{queries: queries, gen: gen}`,
			testimpact.Sqlc{Queries: "queries", Gen: "gen"},
		},
		{
			"config files and every key of the layout", `{configFiles: ["**/sqlc.yaml"], queries: queries, gen: gen, configs: db/sqlc, configOut: "libs/{name}/gen", queriesPackage: {from: /queries/, to: /gen}}`,
			testimpact.Sqlc{ConfigFiles: []string{"**/sqlc.yaml"}, Queries: "queries", Gen: "gen", Configs: "db/sqlc", ConfigOut: "libs/{name}/gen", QueriesPackage: testimpact.Replace{From: "/queries/", To: "/gen"}},
		},
	} {
		cfg, err := config.Parse([]byte("version: 1\ngenerated:\n  sqlc: "+c.section+"\n"), "x.yaml")
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got := cfg.Generated.Sqlc; got == nil || !reflect.DeepEqual(*got, c.want) {
			t.Errorf("%s: sqlc = %+v, want %+v", c.name, got, c.want)
		}
	}
}

// A sqlc section is refused, naming the key, for a config file of another
// kind, half a pair of the layout, or nothing at all.
func TestASqlcSectionIsRefusedNamingTheKey(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, section, says string }{
		{"nothing", `{}`, "generated.sqlc sets nothing"},
		{"a config file of another kind", `{configFiles: [db/sqlc.toml]}`, "generated.sqlc.configFiles[0] is \"db/sqlc.toml\": a config of sqlc is a .yaml, .yml or .json file"},
		{"a name of another kind", `{configFiles: ["**/sqlc"]}`, "generated.sqlc.configFiles[0]"},
		{"an absolute config file", `{configFiles: [/sqlc.yaml]}`, "generated.sqlc.configFiles[0]"},
		{"queries without gen", `{queries: queries}`, "generated.sqlc sets one of queries and gen"},
		{"configOut without configs", `{configOut: "libs/{name}/gen"}`, "generated.sqlc sets one of configs and configOut"},
		{"a configOut without {name}", `{configs: db/sqlc, configOut: libs/gen}`, "generated.sqlc.configOut"},
		{"half the queries package", `{queriesPackage: {from: /queries/}}`, "generated.sqlc sets one of queriesPackage.from and queriesPackage.to"},
		{"a query directory of two elements", `{queries: a/queries, gen: gen}`, "generated.sqlc.queries"},
	} {
		_, err := config.Parse([]byte("version: 1\ngenerated:\n  sqlc: "+c.section+"\n"), "x.yaml")
		if !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want %s saying %q", c.name, err, entry.CodeUsage, c.says)
		}
	}
}
