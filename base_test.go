// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"slices"
	"testing"

	"github.com/forgecart/test-impact"
)

// TestOnlyTheChangeFromItsBaseIsJudged holds the three commits of a
// selection apart: the map's, the change's base and the tree under test.
// The files that landed between the map and the base (Since) are no part
// of the change; they mark the records that are older than their code.
func TestOnlyTheChangeFromItsBaseIsJudged(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	const decide = "package gate\n\nimport \"example.com/repo/libs/host/api\"\n\nfunc Decide() int { return api.Limit + 1 }\n\nfunc Never() {}\n"
	cases := []struct {
		name string
		// since are the files that landed between the map and the base,
		// change those of the change; each with its body in the tree under
		// test and its status as from the map's commit.
		since, change map[string]string
		status        map[string]byte
		wantMode      string
		want          []string
		wantUnreached []string
	}{
		{
			name:     "a workflow changed only before the base runs no test by itself",
			since:    map[string]string{".github/workflows/ci.yml": "on: push"},
			change:   map[string]string{"libs/host/gate/decider.go": decide},
			wantMode: testimpact.ModePicked,
			want:     []string{"e2e/host TestHold"},
		},
		{
			name:     "a workflow the change itself touches runs every test",
			change:   map[string]string{".github/workflows/ci.yml": "on: push", "libs/host/gate/decider.go": decide},
			wantMode: testimpact.ModeFull,
		},
		{
			name:     "a module file changed only before the base runs no test by itself",
			since:    map[string]string{"libs/host/go.mod": "module m"},
			change:   map[string]string{"libs/host/gate/decider.go": decide},
			wantMode: testimpact.ModePicked,
			want:     []string{"e2e/host TestHold"},
		},
		{
			// TestTask's binary links libs/host/gate through apps/boot, and its
			// record, older than the board, does not reach Decide: it is
			// trusted as it stands.
			name:     "a test whose record is older than its code does not run for a change its record does not reach in a package its binary links",
			since:    map[string]string{"libs/team/board/board.go": "package board\n\nimport hostapi \"example.com/repo/libs/host/api\"\n\nfunc Board(h hostapi.Hold) int { return h.ID + 1 }\n"},
			change:   map[string]string{"libs/host/gate/decider.go": decide},
			wantMode: testimpact.ModePicked,
			want:     []string{"e2e/host TestHold"},
		},
		{
			name:          "a file of a package an older record's binary links that no record reaches stays unreached",
			since:         map[string]string{"libs/team/board/board.go": "package board\n\nimport hostapi \"example.com/repo/libs/host/api\"\n\nfunc Board(h hostapi.Hold) int { return h.ID + 1 }\n"},
			change:        map[string]string{"libs/host/gate/decider.go": "package gate\n\nimport \"example.com/repo/libs/host/api\"\n\nfunc Decide() int { return api.Limit }\n\nfunc Never() { println() }\n"},
			wantMode:      testimpact.ModeEmpty,
			wantUnreached: []string{"libs/host/gate/decider.go"},
		},
		{
			name:          "a test whose record is older than its code does not run for a change no binary links",
			since:         map[string]string{"libs/team/board/board.go": "package board\n\nimport hostapi \"example.com/repo/libs/host/api\"\n\nfunc Board(h hostapi.Hold) int { return h.ID + 1 }\n"},
			change:        map[string]string{"docs/notes.md": "another plan"},
			wantMode:      testimpact.ModeEmpty,
			wantUnreached: []string{"docs/notes.md"},
		},
		{
			name: "code of a package that came after the map counts as reached",
			since: map[string]string{
				"libs/team/board/board.go": "package board\n\nimport (\n\tholdapi \"example.com/repo/libs/host/api\"\n\t\"example.com/repo/libs/fresh\"\n)\n\nfunc Board(h hostapi.Hold) int { return h.ID + fresh.One() }\n",
				"libs/fresh/doc.go":        "// Package fresh is new.\npackage fresh\n",
			},
			change:   map[string]string{"libs/fresh/fresh.go": "package fresh\n\nfunc One() int { return 2 }\n"},
			status:   map[string]byte{"libs/fresh/doc.go": 'A', "libs/fresh/fresh.go": 'A'},
			wantMode: testimpact.ModePicked,
			want:     []string{"e2e/host TestHold", "e2e/team TestBoot", "e2e/team TestTask"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests, tree := fixture()
			updated := map[string]string{}
			for file, body := range tree {
				updated[file] = body
			}
			changes := func(files map[string]string) []testimpact.Change {
				var list []testimpact.Change
				for file, body := range files {
					updated[file] = body
					status := byte('M')
					if s, ok := c.status[file]; ok {
						status = s
					}
					list = append(list, testimpact.Change{Path: file, Status: status})
				}
				return list
			}
			in := testimpact.Input{Config: cfg, Map: m, Tests: tests, Since: changes(c.since), Changes: changes(c.change)}
			in.Source = source{old: tree, updated: updated}
			plan := testimpact.Select(in)
			if plan.Mode != c.wantMode {
				t.Fatalf("mode = %q (%v), want %q", plan.Mode, plan.Full, c.wantMode)
			}
			var got []string
			for _, pick := range plan.Picks {
				got = append(got, pick.Package+" "+pick.Name)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
			if !slices.Equal(plan.Unreached, c.wantUnreached) {
				t.Errorf("unreached = %q, want %q", plan.Unreached, c.wantUnreached)
			}
		})
	}
}
