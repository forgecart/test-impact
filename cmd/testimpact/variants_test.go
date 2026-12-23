// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// The variant of the tests below: the same tests run once more, built with
// the tag viaproxy and told by EXAMPLE_PROXY_URL to reach their database
// through a connection proxy. Only that pass runs the code of proxy.go.
const variantsConfigText = fixtureConfigText + `variants:
  - name: proxy
    tags: [viaproxy]
    env: [EXAMPLE_PROXY_URL]
`

// The library the tests below run: Dial in every build, Hops in the build
// with the tag alone.
const (
	variantLib          = "package lib\n\nfunc Dial() int { return 1 }\n"
	variantProxy        = "//go:build viaproxy\n\npackage lib\n\nfunc Hops() int { return 2 }\n"
	variantProxyChanged = "//go:build viaproxy\n\npackage lib\n\nfunc Hops() int { return 3 }\n"
	// TestQuery is of every build, TestOnlyProxied of the tag's build,
	// TestOnlyDirect of the build without it.
	variantTests        = "package host\n\nimport \"testing\"\n\nfunc TestQuery(t *testing.T) {}\n"
	variantProxiedTests = "//go:build viaproxy\n\npackage host\n\nimport \"testing\"\n\nfunc TestOnlyProxied(t *testing.T) {}\n"
	variantDirectTests  = "//go:build !viaproxy\n\npackage host\n\nimport \"testing\"\n\nfunc TestOnlyDirect(t *testing.T) {}\n"
)

// variantBlock is the line of a coverage profile for the one function of
// a file of the library, the function's line given, executed or not.
func variantBlock(file, src string, line int, executed bool) string {
	text := strings.Split(src, "\n")[line-1]
	count := 0
	if executed {
		count = 1
	}
	return fmt.Sprintf("%se2e/lib/%s:%d.%d,%d.%d 1 %d\n", fixturePrefix, file, line, strings.Index(text, "{")+1, line, len(text), count)
}

// variantClone is a clone of the library and its tests, recorded on the
// first commit, by the config the test gives.
func variantClone(t *testing.T, configText string) *clone {
	t.Helper()
	c := newClone(t)
	c.config = filepath.Join(t.TempDir(), "variants.testimpact.yaml")
	if err := os.WriteFile(c.config, []byte(configText), 0o600); err != nil {
		t.Fatalf("write the config: %v", err)
	}
	c.commits = []string{firstCommit, "trunk"}
	c.ancestors = []string{firstCommit + " trunk"}
	files := map[string]string{
		"e2e/lib/lib.go": variantLib, "e2e/lib/proxy.go": variantProxy,
		"e2e/host/host_test.go": variantTests, "e2e/host/proxied_test.go": variantProxiedTests, "e2e/host/direct_test.go": variantDirectTests,
	}
	for _, file := range slices.Sorted(func(yield func(string) bool) {
		for file := range files {
			if !yield(file) {
				return
			}
		}
	}) {
		c.write(file, files[file])
		c.blobs[firstCommit+":"+file] = files[file]
		c.tracked += file + "\x00"
	}
	c.listed = `{"ImportPath": "` + fixturePrefix + `e2e/lib", "Dir": "` + filepath.Join(c.root, "e2e", "lib") + `"}
{"ImportPath": "` + fixturePrefix + `e2e/host [` + fixturePrefix + `e2e/host.test]", "Dir": "` + filepath.Join(c.root, "e2e", "host") + `",
 "TestImports": ["` + fixturePrefix + `e2e/lib", "testing"], "TestGoFiles": ["host_test.go"]}
{"ImportPath": "` + fixturePrefix + `e2e/host.test", "Dir": "` + filepath.Join(c.root, "e2e", "host") + `"}
`
	return c
}

// recordPass records the module in one pass, the variant's where it is
// named, with the binary of that pass, and returns the shard.
func (c *clone) recordPass(variant string, binary map[string]testRun) string {
	c.t.Helper()
	c.binary = binary
	out := filepath.Join(c.t.TempDir(), "shard.json.gz")
	args := []string{"record", "-root", c.root, "-module", "e2e", "-out", out}
	if variant != "" {
		args = append(args, "-variant", variant)
	}
	var stdout bytes.Buffer
	if err := c.do(&stdout, args...); err != nil {
		c.t.Fatalf("record %q: %v\n%s", variant, err, stdout.String())
	}
	return out
}

// mergeShards merges shards into a map and returns the map's file.
func (c *clone) mergeShards(shards ...string) string {
	c.t.Helper()
	out := filepath.Join(c.t.TempDir(), "map.json.gz")
	if err := c.do(io.Discard, append([]string{"merge", "-root", c.root, "-out", out}, shards...)...); err != nil {
		c.t.Fatalf("merge: %v", err)
	}
	return out
}

// The passes of the tests below: the plain one executes Dial, the proxy's
// Hops.
func plainPass() map[string]testRun {
	pass := "--- PASS: %s (0.00s)\nPASS\n"
	profile := variantBlock("lib.go", variantLib, 3, true)
	return map[string]testRun{
		"TestQuery":      {profile: profile, prints: fmt.Sprintf(pass, "TestQuery")},
		"TestOnlyDirect": {profile: profile, prints: fmt.Sprintf(pass, "TestOnlyDirect")},
	}
}

func proxyPass() map[string]testRun {
	pass := "--- PASS: %s (0.00s)\nPASS\n"
	profile := variantBlock("lib.go", variantLib, 3, false) + variantBlock("proxy.go", variantProxy, 5, true)
	return map[string]testRun{
		"TestQuery":       {profile: profile, prints: fmt.Sprintf(pass, "TestQuery")},
		"TestOnlyProxied": {profile: profile, prints: fmt.Sprintf(pass, "TestOnlyProxied")},
	}
}

// A variant's pass is recorded on its own: its binaries built and its
// packages listed with its tags, in an environment that sets its
// variables. Merged with the plain pass, each test holds what it did in
// both; a change to the code that only the variant's pass runs is then
// picked, in the variant's plan and in the plain one. Without the
// variant's recording the change reaches no test at all: that is the miss
// variants close, and a plan for the variant runs every test instead.
func TestAVariantsPassIsRecordedAndItsCodeReachesItsTests(t *testing.T) {
	t.Parallel()
	c := variantClone(t, variantsConfigText)

	// The variant's pass needs its variable: without it, the pass would be
	// the plain one under the variant's name.
	c.binary = proxyPass()
	if err := c.do(io.Discard, "record", "-root", c.root, "-module", "e2e", "-variant", "proxy", "-out", filepath.Join(t.TempDir(), "x")); !fail.Has(err, entry.CodeUsage) || !strings.Contains(fmt.Sprint(err), "EXAMPLE_PROXY_URL") {
		t.Errorf("record -variant proxy without its variable: %v, want %s naming EXAMPLE_PROXY_URL", err, entry.CodeUsage)
	}
	if err := c.do(io.Discard, "record", "-root", c.root, "-module", "e2e", "-variant", "nosuch", "-out", filepath.Join(t.TempDir(), "x")); !fail.Has(err, entry.CodeUsage) {
		t.Errorf("record -variant of a name the config does not list: %v, want %s", err, entry.CodeUsage)
	}

	plain := c.recordPass("", plainPass())
	for _, call := range c.calls {
		if strings.Contains(call, "-tags=") {
			t.Errorf("the plain pass ran %q, want no tags", call)
		}
	}
	c.calls = nil
	c.env = map[string]string{"EXAMPLE_PROXY_URL": "the-proxy-address"}
	proxy := c.recordPass("proxy", proxyPass())
	built := slices.ContainsFunc(c.calls, func(call string) bool {
		return strings.HasPrefix(call, "go test -c ") && strings.Contains(call, " -tags=viaproxy ")
	})
	listed := slices.ContainsFunc(c.calls, func(call string) bool {
		return strings.HasPrefix(call, "go list ") && strings.Contains(call, " -tags=viaproxy ")
	})
	if !built || !listed {
		t.Errorf("the variant's pass ran %q, want go test -c and go list with -tags=viaproxy", c.calls)
	}
	if shard, _ := readMap(proxy); shard == nil || shard.Variant != "proxy" {
		t.Errorf("the variant's shard = %+v, want it to say it is of the variant proxy", shard)
	}

	both := c.mergeShards(plain, proxy)
	m, problem := readMap(both)
	if m == nil {
		t.Fatalf("the merged map: %s", problem)
	}
	if !slices.Equal(m.Variants, []string{"proxy"}) || m.Variant != "" {
		t.Errorf("the merged map holds the variants %q (variant %q), want proxy beside the plain pass", m.Variants, m.Variant)
	}
	executed := map[string][]string{}
	for _, test := range m.Tests {
		for _, at := range test.Executed {
			executed[test.Name] = append(executed[test.Name], m.Funcs[at])
		}
	}
	want := map[string][]string{
		"TestQuery":       {"e2e/lib/lib.go#Dial", "e2e/lib/proxy.go#Hops"},
		"TestOnlyDirect":  {"e2e/lib/lib.go#Dial"},
		"TestOnlyProxied": {"e2e/lib/proxy.go#Hops"},
	}
	for name, funcs := range want {
		if !slices.Equal(executed[name], funcs) {
			t.Errorf("%s executed %q in the merged map, want %q", name, executed[name], funcs)
		}
	}
	plainOnly := c.mergeShards(plain)

	// Hops changes.
	c.write("e2e/lib/proxy.go", variantProxyChanged)
	c.changed = "M\x00e2e/lib/proxy.go\x00"

	// The variant's plan: of the tests its build holds, those that executed
	// Hops in its pass.
	p, planFile := c.plan("-module", "e2e", "-map", both, "-trunk", "trunk", "-variant", "proxy")
	if p.Mode != testimpact.ModePicked || p.Variant != "proxy" || !slices.Equal(names(p.Picks), []string{"TestOnlyProxied", "TestQuery"}) || p.Tests != 2 {
		t.Errorf("the variant's plan = %s %q of %d tests (variant %q, %q), want TestOnlyProxied and TestQuery of the 2 its build holds", p.Mode, names(p.Picks), p.Tests, p.Variant, p.Full)
	}
	// The plain plan of the same map picks them too: every pass runs what
	// any pass of a test reached. It counts the tests of every build.
	if p, _ := c.plan("-module", "e2e", "-map", both, "-trunk", "trunk"); p.Mode != testimpact.ModePicked || !slices.Equal(names(p.Picks), []string{"TestOnlyProxied", "TestQuery"}) || p.Tests != 3 {
		t.Errorf("the plain plan of the map of both passes = %s %q of %d tests, want TestOnlyProxied and TestQuery of 3", p.Mode, names(p.Picks), p.Tests)
	}
	// The miss: a map of the plain pass alone has no record of Hops, and
	// the change reaches no test it holds. TestQuery, which runs Hops in
	// the proxy's pass, is left out; TestOnlyProxied runs only for the map
	// does not hold it.
	if p, _ := c.plan("-module", "e2e", "-map", plainOnly, "-trunk", "trunk"); p.Mode != testimpact.ModePicked || !slices.Equal(names(p.Picks), []string{"TestOnlyProxied"}) {
		t.Errorf("the plain plan of the plain pass's map = %s %q, want TestOnlyProxied alone, as a test the map does not hold: no record holds Hops", p.Mode, names(p.Picks))
	}
	// A plan for the variant cannot leave a test out by that map.
	if p, _ := c.plan("-module", "e2e", "-map", plainOnly, "-trunk", "trunk", "-variant", "proxy"); p.Mode != testimpact.ModeFull || len(p.Full) != 1 || !strings.Contains(p.Full[0], "holds no recording of the variant proxy") {
		t.Errorf("the variant's plan of the plain pass's map = %s %q, want every test, for the map holds no recording of the variant", p.Mode, p.Full)
	}

	// run runs the variant's plan with its tags, in its pass alone.
	c.calls = nil
	if err := c.do(io.Discard, "run", "-root", c.root, "-plan", planFile, "-variant", "proxy"); err != nil {
		t.Fatalf("run -variant proxy: %v", err)
	}
	if want := "go test -count=1 -tags=viaproxy -run ^(TestOnlyProxied|TestQuery)$ ./host"; !slices.Contains(c.calls, want) {
		t.Errorf("run -variant proxy started %q, want %q", c.calls, want)
	}
	if err := c.do(io.Discard, "run", "-root", c.root, "-plan", planFile); !fail.Has(err, entry.CodeUsage) {
		t.Errorf("run of the variant's plan without -variant: %v, want %s", err, entry.CodeUsage)
	}
	c.env = nil
	if err := c.do(io.Discard, "run", "-root", c.root, "-plan", planFile, "-variant", "proxy"); !fail.Has(err, entry.CodeUsage) {
		t.Errorf("run -variant proxy without its variable: %v, want %s", err, entry.CodeUsage)
	}
	_, plainPlan := c.plan("-module", "e2e", "-map", both, "-trunk", "trunk")
	c.env = map[string]string{"EXAMPLE_PROXY_URL": "the-proxy-address"}
	if err := c.do(io.Discard, "run", "-root", c.root, "-plan", plainPlan, "-variant", "proxy"); !fail.Has(err, entry.CodeUsage) {
		t.Errorf("run -variant proxy of the plain pass's plan: %v, want %s", err, entry.CodeUsage)
	}
}

// In mode on a variant's plan at a narrower level names its variant, as the
// one at the widest levels does, and run -variant runs its picks with the
// variant's tags.
func TestAVariantsPlanAtANarrowerLevelRunsInItsPass(t *testing.T) {
	t.Parallel()
	c, file := sometimesClone(t)
	m, problem := readMap(file)
	if m == nil {
		t.Fatalf("the map: %s", problem)
	}
	m.Variants = []string{"proxy"}
	file = c.writeMap("e2e.json.gz", m)
	c.config = filepath.Join(t.TempDir(), "variants.testimpact.yaml")
	if err := os.WriteFile(c.config, []byte(variantsConfigText+"trust: "+onSometimes+"\n"), 0o600); err != nil {
		t.Fatalf("write the config: %v", err)
	}
	c.env = map[string]string{"EXAMPLE_PROXY_URL": "the-proxy-address"}
	for _, level := range []struct {
		name  string
		args  []string
		picks []string
		runs  string
	}{
		{"widest", nil, []string{"TestF", "TestG"}, "go test -count=1 -tags=viaproxy -run ^(TestF|TestG)$ ./a"},
		{"function", []string{"-levels", levelFile(t, atFunction)}, []string{"TestF"}, "go test -count=1 -tags=viaproxy -run ^(TestF)$ ./a"},
	} {
		p, planFile := c.plan(fromBase(file, append([]string{"-variant", "proxy"}, level.args...)...)...)
		if !slices.Equal(names(p.Picks), level.picks) {
			t.Fatalf("at sometimes=%s the plan picks %q, want %q", level.name, names(p.Picks), level.picks)
		}
		written, err := os.ReadFile(planFile)
		if err != nil {
			t.Fatalf("read the plan: %v", err)
		}
		if !bytes.Contains(written, []byte(`"variant": "proxy"`)) {
			t.Errorf("at sometimes=%s the plan is written of the variant %q, want proxy", level.name, p.Variant)
		}
		c.calls = nil
		if err := c.do(io.Discard, "run", "-root", c.root, "-plan", planFile, "-variant", "proxy"); err != nil {
			t.Errorf("run -variant proxy of its plan at sometimes=%s: %v", level.name, err)
		} else if !slices.Contains(c.calls, level.runs) {
			t.Errorf("run -variant proxy at sometimes=%s started %q, want %q", level.name, c.calls, level.runs)
		}
	}
}

// Without variants in the config, nothing changes: the plan counts the
// tests of the plain build alone, the recording runs and lists without
// tags, and -variant is refused.
func TestAConfigWithoutVariantsPlansAsBefore(t *testing.T) {
	t.Parallel()
	c := variantClone(t, fixtureConfigText)
	plain := c.recordPass("", plainPass())
	for _, call := range c.calls {
		if strings.Contains(call, "-tags=") {
			t.Errorf("the recording ran %q, want no tags", call)
		}
	}
	m := c.mergeShards(plain)
	if read, _ := readMap(m); read == nil || read.Variants != nil || read.Variant != "" {
		t.Errorf("the map = %+v, want no variant", read)
	}
	c.write("e2e/lib/lib.go", "package lib\n\nfunc Dial() int { return 7 }\n")
	c.changed = "M\x00e2e/lib/lib.go\x00"
	if p, _ := c.plan("-module", "e2e", "-map", m, "-trunk", "trunk"); p.Mode != testimpact.ModePicked || !slices.Equal(names(p.Picks), []string{"TestOnlyDirect", "TestQuery"}) || p.Tests != 2 || p.Variant != "" {
		t.Errorf("plan = %s %q of %d tests (variant %q), want TestOnlyDirect and TestQuery of the 2 the plain build holds", p.Mode, names(p.Picks), p.Tests, p.Variant)
	}
	out := filepath.Join(t.TempDir(), "plan.json")
	if err := c.do(io.Discard, "plan", "-root", c.root, "-module", "e2e", "-map", m, "-variant", "proxy", "-out", out); !fail.Has(err, entry.CodeUsage) {
		t.Errorf("plan -variant without variants in the config: %v, want %s", err, entry.CodeUsage)
	}
}
