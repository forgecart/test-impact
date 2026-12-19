// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

func TestCoverageFlagNamesWhatARecordingCannotBuildWith(t *testing.T) {
	t.Parallel()
	for goflags, want := range map[string]string{
		"":                                    "",
		"-count=1 -timeout=15m":               "",
		"-shuffle=on -tags=integration":       "",
		"-race":                               "-race",
		"--race":                              "--race",
		"-race=true":                          "-race=true",
		"-race=false":                         "",
		"-race=0 -cover=false":                "",
		"-count=1  -race":                     "-race",
		"-cover":                              "-cover",
		"-covermode=atomic":                   "-covermode=atomic",
		"-coverpkg=./...":                     "-coverpkg=./...",
		"-coverprofile=c.out":                 "-coverprofile=c.out",
		"-timeout=15m -covermode=count -race": "-covermode=count",
		// A value is no flag.
		"race cover": "",
		// Other flags whose names start alike are not the race detector's.
		"-racy": "",
	} {
		if got := coverageFlag(goflags); got != want {
			t.Errorf("coverageFlag(%q) = %q, want %q", goflags, got, want)
		}
	}
}

// TestRecordRefusesRaceAndCoverageInGOFLAGS: a recording builds each test
// binary with coverage of its own (-covermode=set), which go refuses beside
// -race and which a coverage flag of GOFLAGS would be overridden by. So
// record refuses such GOFLAGS as a usage error that names the flag, before
// it builds or starts anything.
func TestRecordRefusesRaceAndCoverageInGOFLAGS(t *testing.T) {
	t.Parallel()
	for _, goflags := range []string{"-race", "-shuffle=on -race", "-covermode=atomic", "-cover"} {
		t.Run(goflags, func(t *testing.T) {
			t.Parallel()
			var stdout bytes.Buffer
			getenv := func(name string) string {
				if name == "GOFLAGS" {
					return goflags
				}
				return ""
			}
			args := []string{"record", "-root", t.TempDir(), "-module", "services/hello", "-out", filepath.Join(t.TempDir(), "shard.json.gz")}
			// No programs and no budget: a refusal starts and reads nothing.
			err := command(t.Context(), args, world{getenv: getenv}, &stdout, &stdout)
			if !fail.Has(err, entry.CodeUsage) {
				t.Fatalf("record with GOFLAGS=%q: %v, want %s", goflags, err, entry.CodeUsage)
			}
			name := strings.Fields(goflags)[len(strings.Fields(goflags))-1]
			for _, words := range []string{"GOFLAGS holds " + name + ",", "-covermode=set", "leave it out of GOFLAGS for record"} {
				if !strings.Contains(err.Error(), words) {
					t.Errorf("record with GOFLAGS=%q refused with %q; want the words %q", goflags, err, words)
				}
			}
			if stdout.Len() != 0 {
				t.Errorf("record with GOFLAGS=%q printed %q; want nothing", goflags, stdout.String())
			}
		})
	}
}
