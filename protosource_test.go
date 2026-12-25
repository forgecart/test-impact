// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"slices"
	"testing"

	"github.com/forgecart/test-impact"
)

// A proto file under a testdata directory is a fixture, which the go
// command leaves out, and with generated.proto.root set so is any proto
// file outside the root: no code is generated from it, whatever its
// go_package says. It is judged as any file is, by the tests that opened it,
// as the sqlc rules leave a config of sqlc under testdata to them. A proto
// file code is generated from whose go_package names no directory of the
// workspace still runs every test.
func TestAProtoFileNoCodeIsGeneratedFromIsJudgedAsAnyFile(t *testing.T) {
	t.Parallel()
	example := exampleConfig(t)
	neutral := fixtureConfig(t)
	full := *example
	full.OtherFiles = testimpact.OtherFilesFull
	const (
		fixture    = "tools/lint/testdata/valid/proto/shop.proto"
		noGo       = "syntax = \"proto3\";\npackage shop.v1;\nmessage Order { int64 id = 1; }\n"
		otherGo    = "syntax = \"proto3\";\npackage shop.v1;\noption go_package = \"example.com/shop/gen/v1;shopv1\";\nmessage Order { int64 id = 1; }\n"
		generating = "option go_package = \"example.com/repo/libs/host/api/gen/v1;hostv1\";\nmessage Hold { int64 id = 1; }\n"
	)
	cases := []struct {
		name       string
		cfg        *testimpact.Config
		file, body string
		status     byte
		wantMode   string
		want       []string
		wantReason string
		wantFull   []string
	}{
		{
			name: "a fixture a test opened, without go_package", cfg: example, file: fixture, body: noGo,
			wantMode: testimpact.ModePicked, want: []string{"tools/lint TestValid"}, wantReason: "opened " + fixture + ", which changed",
		},
		{
			name: "a fixture a test opened, with a go_package of no directory of the workspace", cfg: example, file: fixture, body: otherGo,
			wantMode: testimpact.ModePicked, want: []string{"tools/lint TestValid"}, wantReason: "opened " + fixture + ", which changed",
		},
		{
			name: "a fixture a test opened, without the root", cfg: neutral, file: fixture, body: noGo,
			wantMode: testimpact.ModePicked, want: []string{"tools/lint TestValid"}, wantReason: "opened " + fixture + ", which changed",
		},
		{
			name: "a new fixture under a package no recorded test opened", cfg: example, file: "tools/lint/testdata/new/shop.proto", body: noGo, status: 'A',
			wantMode: testimpact.ModePicked, want: []string{"tools/lint TestOther", "tools/lint TestValid"},
			wantReason: "tools/lint/testdata/new/shop.proto under its package changed, and no recorded test opened it",
		},
		{
			name: "a fixture under testdata of the root", cfg: example, file: "proto/testdata/bad.proto", body: noGo, status: 'A',
			wantMode: testimpact.ModeEmpty,
		},
		{
			name: "a proto file outside the root", cfg: example, file: "api/shop.proto", body: noGo, status: 'A',
			wantMode: testimpact.ModeEmpty,
		},
		{
			name: "a fixture outside the module, where a file no rule names runs every test", cfg: &full, file: "api/testdata/shop.proto", body: noGo, status: 'A',
			wantMode: testimpact.ModeFull,
			wantFull: []string{"api/testdata/shop.proto changed: no rule of the config says what it reaches (otherFiles: full)"},
		},
		{
			name: "a proto file of the root without go_package", cfg: example, file: "proto/shop.proto", body: noGo, status: 'A',
			wantMode: testimpact.ModeFull,
			wantFull: []string{"proto/shop.proto changed: a proto file whose go_package names no directory of the workspace"},
		},
		{
			name: "a proto file outside testdata, without the root", cfg: neutral, file: "api/shop.proto", body: noGo, status: 'A',
			wantMode: testimpact.ModeFull,
			wantFull: []string{"api/shop.proto changed: a proto file whose go_package names no directory of the workspace"},
		},
		{
			name: "a proto file of the root with its go_package", cfg: example, file: "proto/host.proto", body: generating,
			wantMode: testimpact.ModePicked, want: []string{"e2e/host TestHold"},
			wantReason: "executed libs/host/api/gen/v1/host.pb.go Hold.GetID, generated from proto/host.proto, which changed in Hold",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m := testimpact.Build("c0", "tools", nil, []testimpact.Recorded{
				{Test: testimpact.Test{Package: "tools/lint", Name: "TestValid", Passed: true, Read: []string{fixture}}},
				{Test: testimpact.Test{Package: "tools/lint", Name: "TestOther", Passed: true}},
				{Test: testimpact.Test{Package: "e2e/host", Name: "TestHold", Passed: true}, Funcs: []string{"libs/host/api/gen/v1/host.pb.go#Hold.GetID"}},
			}, map[string]testimpact.Package{"tools/lint": {}, "libs/host/api/gen/v1": {}})
			tests := map[string][]string{"tools/lint": {"TestOther", "TestValid"}, "e2e/host": {"TestHold"}}
			tree := map[string]string{
				fixture:            "syntax = \"proto3\";\npackage shop.v1;\nmessage Order {}\n",
				"proto/host.proto": "option go_package = \"example.com/repo/libs/host/api/gen/v1;hostv1\";\nmessage Hold {}\n",
			}
			updated := map[string]string{}
			for file, body := range tree {
				updated[file] = body
			}
			updated[c.file] = c.body
			status := c.status
			if status == 0 {
				status = 'M'
			}
			plan := selectPlan(t, testimpact.Input{Config: c.cfg,
				Map: m, Tests: tests, Blocks: true,
				Source:  source{old: tree, updated: updated},
				Changes: []testimpact.Change{{Path: c.file, Status: status}},
			})
			if plan.Mode != c.wantMode {
				t.Fatalf("mode %q (%v), want %q", plan.Mode, plan.Full, c.wantMode)
			}
			if c.wantFull != nil && !slices.Equal(plan.Full, c.wantFull) {
				t.Errorf("full = %q, want %q", plan.Full, c.wantFull)
			}
			var got []string
			for _, pick := range plan.Picks {
				got = append(got, pick.Package+" "+pick.Name)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
			if len(plan.Picks) > 0 && plan.Picks[0].Reason != c.wantReason {
				t.Errorf("reason = %q, want %q", plan.Picks[0].Reason, c.wantReason)
			}
		})
	}
}
