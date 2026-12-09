// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/clock"
	"github.com/forgecart/test-impact/internal/fail"
)

// The commits of the trunk after the map's commit (firstCommit) in these
// tests, oldest first: the change's base lies three commits after the map's
// commit, and the tree's HEAD two commits past the base.
var (
	oneAfterMap   = strings.Repeat("6", 40)
	twoAfterMap   = strings.Repeat("7", 40)
	threeAfterMap = strings.Repeat("8", 40)
	onePastBase   = strings.Repeat("9", 40)
	theHead       = strings.Repeat("a", 40)
)

// mapRecordedAt is when the maps of these tests were recorded, as they hold
// it: three hours before the command's clock.
const mapRecordedAt = "2026-11-18T09:00:00Z"

// trunkHistory is the clone with git's answers about the trunk's history:
// a question names its commits, "git rev-list --count --first-parent
// <from>..<to>", and is answered by the trunk's first-parent history
// between them, never with one history whatever is asked. A question of the
// history it does not answer fails the test.
type trunkHistory struct {
	*clone
	// chain is the trunk's first-parent history, oldest first; head is the
	// tree's HEAD, the newest of it.
	chain []string
	head  string
	// asked are the ranges git was asked to count, "<from>..<to>", HEAD read
	// as the commit it names.
	asked []string
}

func (h *trunkHistory) output(ctx context.Context, dir string, both bool, name string, args ...string) ([]byte, error) {
	if name != "git" || len(args) == 0 || (args[0] != "rev-list" && args[0] != "log") {
		return h.clone.output(ctx, dir, both, name, args...)
	}
	line := name + " " + strings.Join(args, " ")
	h.calls = append(h.calls, line)
	refused := fail.New(codeGit, "refused: "+line)
	if len(args) != 4 || args[1] != "--count" || args[2] != "--first-parent" {
		h.t.Errorf("the command asked %q, a question of the trunk's history the test does not answer", line)
		return nil, refused
	}
	from, to, ok := strings.Cut(args[3], "..")
	if to == "HEAD" {
		to = h.head
	}
	if from == "HEAD" {
		from = h.head
	}
	older, newer := slices.Index(h.chain, from), slices.Index(h.chain, to)
	if !ok || older < 0 || newer < older {
		h.t.Errorf("the command asked %q, which names no range of the trunk's history %q", line, h.chain)
		return nil, refused
	}
	h.asked = append(h.asked, from+".."+to)
	return fmt.Appendf(nil, "%d\n", newer-older), nil
}

// newTrunkHistory is twoTests's clone and map, the map recorded at
// mapRecordedAt, on a trunk whose history runs from the map's commit
// through the change's base three commits after it to the tree's HEAD two
// commits past the base. The change from the map's commit and from the base
// is the library alone, and nothing landed between the two.
func newTrunkHistory(t *testing.T) (*trunkHistory, *testimpact.Map) {
	t.Helper()
	c, m := twoTests(t)
	// The first commit is what git rev-parse HEAD answers.
	c.commits = []string{theHead, onePastBase, threeAfterMap, twoAfterMap, oneAfterMap, firstCommit, "trunk", sideCommit}
	c.ancestors = []string{firstCommit + " trunk"}
	c.diffs = map[string]string{
		firstCommit:                       "M\x00libs/p/p.go\x00",
		threeAfterMap:                     "M\x00libs/p/p.go\x00",
		firstCommit + " " + threeAfterMap: "",
	}
	h := &trunkHistory{
		clone: c,
		chain: []string{firstCommit, oneAfterMap, twoAfterMap, threeAfterMap, onePastBase, theHead},
		head:  theHead,
	}
	return h, recordedAgo(m, 3*time.Hour)
}

// planned runs plan in the clone, git's questions of the trunk's history
// answered by the history.
func (h *trunkHistory) planned(stdout io.Writer, args ...string) error {
	h.clock = clock.NewFake(h.now)
	w := world{getenv: func(string) string { return "" }, programs: h, clock: h.clock, links: func() ([]string, bool) { return h.links, !h.blind }}
	args = withConfig(append([]string{"plan", "-root", h.root}, args...), h.config)
	h.workspace(args)
	return command(context.Background(), args, w, stdout, io.Discard)
}

// planFile runs plan with -out and returns the members of the file it wrote
// and what it printed.
func (h *trunkHistory) planFile(args ...string) (map[string]json.RawMessage, string) {
	h.t.Helper()
	out := filepath.Join(h.t.TempDir(), "plan.json")
	var stdout bytes.Buffer
	if err := h.planned(&stdout, append(args, "-out", out)...); err != nil {
		h.t.Fatalf("plan: %v", err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		h.t.Fatalf("read the plan: %v", err)
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(data, &members); err != nil {
		h.t.Fatalf("read the plan: %v", err)
	}
	return members, stdout.String()
}

// lineAfterTheMapLine is the line plan printed after its line "map of
// <commit>, ..."; empty when it printed no such line or none after it.
func lineAfterTheMapLine(printed string) string {
	lines := strings.Split(printed, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "testimpact: e2e: map of "+firstCommit+",") && i+1 < len(lines) {
			return lines[i+1]
		}
	}
	return ""
}

// A plan over a map it trusts says, after its map line, when the map was
// recorded, as the map holds it, and how many commits the map lies behind
// the change's base: 3 for a base three commits after the map's commit, 0
// for the base at the map's commit, and without a base the count to the
// tree's HEAD, 5. git is asked to count the commits the plan judges from,
// never HEAD's for a base.
func TestThePlanNamesWhenItsMapWasRecordedAndHowFarBehindItIs(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		base []string
		want string
		// asked are the ranges git is to be asked to count; orNone lets git
		// not be asked at all.
		asked  []string
		orNone bool
	}{
		{
			name:  "a_base_three_commits_after_the_map_commit_counts_3",
			base:  []string{"-base", threeAfterMap},
			want:  "testimpact: e2e: the map was recorded 2026-11-18T09:00:00Z, 3 commits before the change's base",
			asked: []string{firstCommit + ".." + threeAfterMap},
		},
		{
			name:   "the_base_at_the_map_commit_counts_0",
			base:   []string{"-base", firstCommit},
			want:   "testimpact: e2e: the map was recorded 2026-11-18T09:00:00Z, 0 commits before the change's base",
			asked:  []string{firstCommit + ".." + firstCommit},
			orNone: true,
		},
		{
			name:  "no_base_counts_to_the_tree_HEAD_5",
			want:  "testimpact: e2e: the map was recorded 2026-11-18T09:00:00Z, 5 commits before the change's base",
			asked: []string{firstCommit + ".." + theHead},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			h, m := newTrunkHistory(t)
			var stdout bytes.Buffer
			args := append([]string{"-module", "e2e", "-map", h.writeMap("e2e.json.gz", m), "-trunk", "trunk"}, c.base...)
			if err := h.planned(&stdout, args...); err != nil {
				t.Fatalf("plan: %v", err)
			}
			if got := lineAfterTheMapLine(stdout.String()); got != c.want {
				t.Errorf("the line after the map's = %q, want %q; plan printed %q", got, c.want, stdout.String())
			}
			if !slices.Equal(h.asked, c.asked) && (!c.orNone || len(h.asked) != 0) {
				t.Errorf("git was asked to count %q, want %q", h.asked, c.asked)
			}
		})
	}
}

// The plan file holds the map's recording time and the count of commits
// behind as members beside mapCommit, the count 0 among them; a plan with no
// map it trusts holds neither and prints no such line.
func TestThePlanFileCarriesItsMapsAge(t *testing.T) {
	t.Parallel()
	t.Run("a_trusted_map_three_commits_before_the_base", func(t *testing.T) {
		t.Parallel()
		h, m := newTrunkHistory(t)
		members, _ := h.planFile("-module", "e2e", "-map", h.writeMap("e2e.json.gz", m), "-trunk", "trunk", "-base", threeAfterMap)
		for _, c := range []struct{ member, want string }{
			{"mapCommit", `"` + firstCommit + `"`},
			{"mapRecordedAt", `"` + mapRecordedAt + `"`},
			{"mapCommitsBehind", "3"},
		} {
			if got := string(members[c.member]); got != c.want {
				t.Errorf("the plan's member %s = %q, want %q", c.member, got, c.want)
			}
		}
	})
	t.Run("a_trusted_map_at_the_base", func(t *testing.T) {
		t.Parallel()
		h, m := newTrunkHistory(t)
		members, _ := h.planFile("-module", "e2e", "-map", h.writeMap("e2e.json.gz", m), "-trunk", "trunk", "-base", firstCommit)
		for _, c := range []struct{ member, want string }{
			{"mapCommit", `"` + firstCommit + `"`},
			{"mapRecordedAt", `"` + mapRecordedAt + `"`},
			{"mapCommitsBehind", "0"},
		} {
			if got := string(members[c.member]); got != c.want {
				t.Errorf("the plan's member %s = %q, want %q", c.member, got, c.want)
			}
		}
	})
	t.Run("no_trusted_map", func(t *testing.T) {
		t.Parallel()
		for _, c := range []struct {
			name string
			// mapFile is the map plan is handed.
			mapFile func(h *trunkHistory, m *testimpact.Map) string
		}{
			{"no map", func(h *trunkHistory, _ *testimpact.Map) string {
				return filepath.Join(h.root, "none.json.gz")
			}},
			{"a map of a commit the trunk does not hold", func(h *trunkHistory, m *testimpact.Map) string {
				off := *m
				off.Commit = sideCommit
				return h.writeMap("m", &off)
			}},
		} {
			h, m := newTrunkHistory(t)
			members, printed := h.planFile("-module", "e2e", "-map", c.mapFile(h, m), "-trunk", "trunk", "-base", threeAfterMap)
			for _, member := range []string{"mapRecordedAt", "mapCommitsBehind"} {
				if got, ok := members[member]; ok {
					t.Errorf("%s: the plan holds %s = %s, want no such member", c.name, member, got)
				}
			}
			// A map off the trunk is "the map was recorded on" in the reason
			// to run every test: the line of the map's age names its time.
			if strings.Contains(printed, "the map was recorded "+mapRecordedAt) || strings.Contains(printed, "commits before the change's base") {
				t.Errorf("%s: plan printed %q, want no line of the map's age", c.name, printed)
			}
		}
	})
}
