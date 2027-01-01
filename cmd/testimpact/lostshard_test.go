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
)

// dealPass records the module in one pass, dealt over two shards, with the binary of
// that pass, and returns the shards.
func (c *clone) dealPass(variant string, binary map[string]testRun) []string {
	c.t.Helper()
	c.binary = binary
	var shards []string
	for _, shard := range []string{"0/2", "1/2"} {
		out := filepath.Join(c.t.TempDir(), "shard.json.gz")
		args := []string{"record", "-root", c.root, "-module", "e2e", "-shard", shard, "-out", out}
		if variant != "" {
			args = append(args, "-variant", variant)
		}
		var stdout bytes.Buffer
		if err := c.do(&stdout, args...); err != nil {
			c.t.Fatalf("record %q %s: %v\n%s", variant, shard, err, stdout.String())
		}
		shards = append(shards, out)
	}
	return shards
}

// A landing renames Dial, which TestQuery and TestOnlyDirect executed, and Hops, which
// TestQuery and TestOnlyProxied executed in the pass of the variant alone. merge takes
// the recording after it though a shard of the variant is lost, for no plan says how
// many there are. The other shard says over how many the pass was dealt: what TestQuery
// executes in it now is not known, so it is picked for the package from then on. With
// every shard there no test is, though two of the three run in one pass alone.
func TestMergeKeepsWhatATestLostWhereAShardOfAVariantIsLost(t *testing.T) {
	t.Parallel()
	c := variantClone(t, variantsConfigText)
	c.env = map[string]string{"EXAMPLE_PROXY_URL": "the-proxy-address"}
	before := c.mergeShards(append(c.dealPass("", plainPass()), c.dealPass("proxy", proxyPass())...)...)

	renamed := strings.NewReplacer("Dial", "Call", "Hops", "Steps")
	files := map[string]string{"e2e/lib/lib.go": renamed.Replace(variantLib), "e2e/lib/proxy.go": renamed.Replace(variantProxy)}
	c.commits = append([]string{secondCommit}, c.commits...)
	c.ancestors = append(c.ancestors, firstCommit+" "+secondCommit, secondCommit+" trunk")
	c.changed = ""
	for file, text := range files {
		c.write(file, text)
		c.blobs[secondCommit+":"+file] = text
		c.changed += "M\x00" + file + "\x00"
	}
	// Steps and Call stand in the lines and columns of their bodies' profile.
	block := func(file string, executed bool) string {
		line := 3
		if file == "proxy.go" {
			line = 5
		}
		return variantBlock(file, files["e2e/lib/"+file], line, executed)
	}
	run := func(name, profile string) testRun {
		return testRun{profile: profile, prints: fmt.Sprintf("--- PASS: %s (0.00s)\nPASS\n", name)}
	}
	direct, proxied := block("lib.go", true), block("lib.go", false)+block("proxy.go", true)
	plain := c.dealPass("", map[string]testRun{"TestQuery": run("TestQuery", direct), "TestOnlyDirect": run("TestOnlyDirect", direct)})
	proxy := c.dealPass("proxy", map[string]testRun{"TestQuery": run("TestQuery", proxied), "TestOnlyProxied": run("TestOnlyProxied", proxied)})
	with := slices.IndexFunc(proxy, func(file string) bool {
		m, _ := readMap(file)
		return slices.ContainsFunc(m.Tests, func(test testimpact.Test) bool { return test.Name == "TestQuery" })
	})
	// Each shard says which part of its pass it holds.
	named := filepath.Join(t.TempDir(), "named.json.gz")
	if err := c.do(io.Discard, "record", "-root", c.root, "-module", "e2e", "-packages", "e2e/host", "-variant", "proxy", "-out", named); err != nil {
		t.Fatalf("record -packages: %v", err)
	}
	for file, want := range map[string]string{plain[0]: "0/2", proxy[1]: "1/2", named: testimpact.ShardNamed} {
		if m, problem := readMap(file); m == nil || m.Shard != want {
			t.Errorf("the shard %s: %+v (%s), want it to say %q", file, m, problem, want)
		}
	}
	plan := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(plan, []byte(`{"module": "e2e", "mode": "full", "shards": [0, 1]}`), 0o600); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	merged := func(shards ...string) string {
		t.Helper()
		out := filepath.Join(t.TempDir(), "map.json.gz")
		if err := c.do(io.Discard, append([]string{"merge", "-root", c.root, "-previous", before, "-plan", plan, "-out", out}, shards...)...); err != nil {
			t.Fatalf("merge: %v", err)
		}
		return out
	}
	whole, lacking := merged(append(slices.Clone(plain), proxy...)...), merged(append(slices.Clone(plain), proxy[1-with])...)

	// Steps changes, which no record of the recording that lost the shard names.
	c.write("e2e/lib/proxy.go", renamed.Replace(variantProxyChanged))
	c.changed = "M\x00e2e/lib/proxy.go\x00"
	for _, m := range []struct {
		name, file string
		want       []string
	}{
		{"every shard is there", whole, []string{"TestOnlyProxied", "TestQuery"}},
		{"the variant's shard with TestQuery is lost", lacking, []string{"TestOnlyDirect", "TestOnlyProxied", "TestQuery"}},
	} {
		lost := map[string][]string{}
		read, problem := readMap(m.file)
		if read == nil {
			t.Fatalf("%s: %s", m.name, problem)
		}
		for _, test := range read.Tests {
			lost[test.Name] = test.Lost
		}
		p, _ := c.plan("-module", "e2e", "-map", m.file, "-trunk", "trunk", "-variant", "proxy")
		if !slices.Contains(names(p.Picks), "TestQuery") {
			t.Errorf("%s: the variant's plan for a change of Steps picks %q (the tests lost %q), want TestQuery among them", m.name, names(p.Picks), lost)
		}
		if p, _ := c.plan("-module", "e2e", "-map", m.file, "-trunk", "trunk"); p.Mode != testimpact.ModePicked || !slices.Equal(names(p.Picks), m.want) {
			t.Errorf("%s: the plan for a change of Steps = %s %q (the tests lost %q), want %q", m.name, p.Mode, names(p.Picks), lost, m.want)
		}
	}
}
