// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// A change brings a module that this machine has not fetched, and code that uses
// it. Every test runs where the job has no proxy, and what the change reaches
// where it has one with the module, and from then on where it has none too, for
// the module lies in the cache. The tree stays as it is.
func TestAPlanAsksTheJobsProxyForAModuleThatTheChangeBrings(t *testing.T) {
	t.Parallel()
	const text = "package %\n\nfunc One() int { return 1 }\n"
	const test = "package %\n\nimport \"testing\"\n\nfunc TestOne(t *testing.T) {\n\tif One() != 1 {\n\t\tt.Error(\"not one\")\n\t}\n}\n"
	files := reachedModule("")
	for _, name := range []string{"a", "b"} {
		maps.Copy(files, map[string]string{
			"libs/" + name + "/one.go":      strings.ReplaceAll(text, "%", name),
			"libs/" + name + "/one_test.go": strings.ReplaceAll(test, "%", name),
		})
	}
	w := newRealWorkspace(t, files)
	recorded, base := w.record(), w.git("rev-parse", "HEAD")
	proxy, sums := fileProxy(t, map[string]string{"example.org/dep@v1.0.0": "module example.org/dep\n\ngo 1.27\n"})
	w.commit(map[string]string{
		"libs/go.mod":   files["libs/go.mod"] + "\nrequire example.org/dep v1.0.0\n",
		"libs/go.sum":   sums,
		"libs/b/one.go": "package b\n\nimport \"example.org/dep\"\n\nfunc One() int { return dep.One() }\n",
	})
	none := w.world.programs.(cacheHolePrograms)
	has := cacheHolePrograms{system: none.system, env: append(slices.Clone(none.env), "GOPROXY="+proxy)}

	w.world.programs = none
	plan := w.plan(recorded, base)
	if said := strings.Join(plan.Full, "\n"); plan.Mode != testimpact.ModeFull || !strings.HasPrefix(said, "libs/go.mod changed: the versions of the tree under test could not be resolved without the network (") {
		t.Errorf("without a proxy the plan is %s for %q, want every test, for the versions cannot be told", plan.Mode, said)
	}
	for _, job := range []struct {
		name     string
		programs programs
	}{{"with a proxy", has}, {"without one, the module fetched", none}} {
		w.world.programs = job.programs
		if plan := w.plan(recorded, base); plan.Mode != testimpact.ModePicked || len(plan.Picks) != 1 || plan.Picks[0].Package != "libs/b" {
			t.Errorf("%s the plan is %s %+v (%q), want the test of libs/b alone", job.name, plan.Mode, plan.Picks, plan.Full)
		}
	}
	if left := w.git("status", "--porcelain", "--ignored"); left != "" {
		t.Errorf("the plans left in the tree: %s", left)
	}
}
