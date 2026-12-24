// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"bytes"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/fail"
)

// passShard is the shard of one pass of a recording of TestQuery: the
// plain pass's (variant "") or a variant's.
func passShard(variant string, rec testimpact.Recorded, packages map[string]testimpact.Package, links []string) *testimpact.Map {
	m := testimpact.Build("c1", "e2e", nil, []testimpact.Recorded{rec}, packages)
	m.SetLinked(map[string][]string{"e2e/host": links})
	m.Variant = variant
	return m
}

// A test recorded in two passes, the plain one and a variant's, holds what
// it did in both: the functions, the files, what it used of its database,
// and each function's blocks. It passed where it passed in both, skipped
// where it skipped in both, and cost the more of the two. The packages and
// what its binary links are those of either build, and the map says which
// variants it holds. The same pass recorded twice is refused, as before.
func TestMergeJoinsTheRecordsOfATestsPasses(t *testing.T) {
	t.Parallel()
	plain := passShard("", testimpact.Recorded{
		Test: testimpact.Test{
			Package: "e2e/host", Name: "TestQuery", Passed: true, Millis: 300, PeakKiB: 1000,
			Read: []string{"e2e/host/testdata/query.sql"},
			DB:   &testimpact.DBUse{Scanned: []string{"public.orders"}},
		},
		Funcs: []string{"e2e/lib/lib.go#Dial"},
	}, map[string]testimpact.Package{"e2e/host": {Imports: []string{"e2e/lib"}}}, []string{"example.com/repo/e2e/lib", "testing"})
	proxy := passShard("proxy", testimpact.Recorded{
		Test: testimpact.Test{
			Package: "e2e/host", Name: "TestQuery", Passed: true, Skipped: true, Millis: 500, PeakKiB: 800,
			Read: []string{"e2e/host/testdata/proxy.conf"}, ReadBeside: []string{"e2e/host/testdata/proxy.conf"},
			DB: &testimpact.DBUse{Scanned: []string{"public.customers"}, Inserted: []string{"public.orders"}},
		},
		Funcs: []string{"e2e/lib/proxy.go#Hops"},
	}, map[string]testimpact.Package{"e2e/host": {Imports: []string{"e2e/lib", "e2e/proxy"}}}, []string{"example.com/repo/e2e/proxy", "testing"})

	merged, err := testimpact.Merge([]*testimpact.Map{plain, proxy})
	if err != nil {
		t.Fatalf("Merge of two passes of one test: %v", err)
	}
	if len(merged.Tests) != 1 {
		t.Fatalf("merged tests = %+v, want TestQuery once", merged.Tests)
	}
	test := merged.Tests[0]
	var executed []string
	for _, at := range test.Executed {
		executed = append(executed, merged.Funcs[at])
	}
	if want := []string{"e2e/lib/lib.go#Dial", "e2e/lib/proxy.go#Hops"}; !slices.Equal(executed, want) {
		t.Errorf("TestQuery executed %q, want %q", executed, want)
	}
	if want := []string{"e2e/host/testdata/proxy.conf", "e2e/host/testdata/query.sql"}; !slices.Equal(test.Read, want) || !slices.Equal(test.ReadBeside, []string{"e2e/host/testdata/proxy.conf"}) {
		t.Errorf("TestQuery read %q, %q beside others; want %q, the proxy's file beside others", test.Read, test.ReadBeside, want)
	}
	if !test.Passed || test.Skipped || test.Millis != 500 || test.PeakKiB != 1000 {
		t.Errorf("TestQuery passed %v, skipped %v, took %d ms and %d KiB; want passed, not skipped (it ran in the plain pass), 500 and 1000", test.Passed, test.Skipped, test.Millis, test.PeakKiB)
	}
	if want := (&testimpact.DBUse{Scanned: []string{"public.customers", "public.orders"}, Inserted: []string{"public.orders"}}); !reflect.DeepEqual(test.DB, want) {
		t.Errorf("TestQuery used %+v, want %+v", test.DB, want)
	}
	if want := []string{"e2e/lib", "e2e/proxy"}; !slices.Equal(merged.Packages["e2e/host"].Imports, want) {
		t.Errorf("e2e/host imports %q, want %q", merged.Packages["e2e/host"].Imports, want)
	}
	if want := []string{"example.com/repo/e2e/lib", "example.com/repo/e2e/proxy", "testing"}; !slices.Equal(merged.Paths, want) || len(merged.Linked["e2e/host"]) != 3 {
		t.Errorf("merged link list = %q with %v for e2e/host, want %q, all linked", merged.Paths, merged.Linked["e2e/host"], want)
	}
	if !slices.Equal(merged.Variants, []string{"proxy"}) || merged.Variant != "" {
		t.Errorf("the merged map holds the variants %q (variant %q), want proxy", merged.Variants, merged.Variant)
	}

	// A failure in either pass fails the test, and a use not known in
	// either is not known.
	failed := passShard("proxy", testimpact.Recorded{
		Test:  testimpact.Test{Package: "e2e/host", Name: "TestQuery", DB: &testimpact.DBUse{Unsure: "statistics are off"}},
		Funcs: []string{"e2e/lib/proxy.go#Hops"},
	}, nil, nil)
	if merged, err := testimpact.Merge([]*testimpact.Map{plain, failed}); err != nil || merged.Tests[0].Passed || merged.Tests[0].DB.Unsure != "statistics are off" {
		t.Errorf("Merge with a pass that failed: %+v, %v; want TestQuery failed and its use not known", merged, err)
	}

	// What gave the mark of a reader of the system catalogs: a statement that it
	// was seen to send, in whichever pass, before the text of its code.
	const code, sent = "a statement of its code reads the catalog (pg_class)", "a statement it sent reads the catalog (pg_index)"
	marked := func(variant, mark string) *testimpact.Map {
		return passShard(variant, testimpact.Recorded{Test: testimpact.Test{Package: "e2e/host", Name: "TestQuery", Passed: true, DB: &testimpact.DBUse{Catalog: mark}}}, nil, nil)
	}
	for _, marks := range [][3]string{{code, sent, sent}, {sent, code, sent}, {code, "", code}, {"", code, code}, {"", "", ""}} {
		merged, err := testimpact.Merge([]*testimpact.Map{marked("", marks[0]), marked("proxy", marks[1])})
		if err != nil || merged.Tests[0].DB.Catalog != marks[2] {
			t.Errorf("Merge of two passes with the marks %q and %q: %+v, %v; want the mark %q", marks[0], marks[1], merged.Tests[0].DB, err, marks[2])
		}
	}

	for _, again := range []*testimpact.Map{plain, proxy} {
		if _, err := testimpact.Merge([]*testimpact.Map{plain, proxy, again}); !fail.Has(err, testimpact.CodeMap) || !strings.Contains(err.Error(), "TestQuery") {
			t.Errorf("a pass of the variant %q recorded twice: %v, want %s", again.Variant, err, testimpact.CodeMap)
		}
	}

	// The map survives writing, and carrying keeps the variants.
	var written bytes.Buffer
	if err := merged.Write(&written); err != nil {
		t.Fatalf("Write: %v", err)
	}
	read, err := testimpact.Read(&written)
	if err != nil || !slices.Equal(read.Variants, []string{"proxy"}) {
		t.Fatalf("the merged map read back: %+v, %v", read, err)
	}
	fresh := testimpact.Build("c2", "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/host", Name: "TestQuery", Passed: true}, Funcs: []string{"e2e/lib/lib.go#Dial"}},
	}, nil)
	carried, err := testimpact.Carry(fixtureConfig(t), read, fresh, false, map[string][]string{"e2e/host": {"TestQuery"}}, func(string) bool { return false }, nil)
	if err != nil || !slices.Equal(carried.Variants, []string{"proxy"}) {
		t.Errorf("carried = %+v, %v; want the variants of the map before kept", carried, err)
	}
	var kept []string
	for _, at := range carried.Tests[0].Executed {
		kept = append(kept, carried.Funcs[at])
	}
	if !slices.Contains(kept, "e2e/lib/proxy.go#Hops") {
		t.Errorf("TestQuery recorded again in the plain pass executed %q, want Hops of the variant's pass kept", kept)
	}
}

// With the gate's build of the test files, a file that only a variant's
// build holds counts for the plain pass's plans, which every recording's
// plan is, and only the variant's build counts for the variant's own.
// Without variants, only the plain build counts, as before.
func TestATestFileOfAVariantsBuildCounts(t *testing.T) {
	t.Parallel()
	cfg := fixtureConfig(t)
	proxied := []byte("//go:build viaproxy\n\npackage host\n")
	direct := []byte("//go:build !viaproxy\n\npackage host\n")
	if cfg.Built("e2e/host/proxied_test.go", proxied) || !cfg.Built("e2e/host/direct_test.go", direct) || cfg.ManyBuilds() {
		t.Errorf("without variants: the tag's file counts %v, the other %v, many builds %v; want false, true, false", cfg.Built("e2e/host/proxied_test.go", proxied), cfg.Built("e2e/host/direct_test.go", direct), cfg.ManyBuilds())
	}
	if _, ok := cfg.ForVariant("proxy"); ok {
		t.Errorf("ForVariant of a variant the config does not list: ok")
	}
	cfg.Variants = []testimpact.Variant{{Name: "proxy", Tags: []string{"viaproxy"}, Env: []string{"EXAMPLE_PROXY_URL"}}}
	if !cfg.Built("e2e/host/proxied_test.go", proxied) || !cfg.Built("e2e/host/direct_test.go", direct) || !cfg.ManyBuilds() {
		t.Errorf("the plain pass with a variant: want both files counted, of many builds")
	}
	pass, ok := cfg.ForVariant("proxy")
	if !ok || !pass.Built("e2e/host/proxied_test.go", proxied) || pass.Built("e2e/host/direct_test.go", direct) || pass.ManyBuilds() {
		t.Errorf("the variant's pass: want the tag's file alone counted, of one build")
	}
	if !slices.Equal(pass.Build.Tags, []string{"viaproxy"}) || len(cfg.Build.Tags) != 0 || pass.VariantName() != "proxy" || cfg.VariantName() != "" {
		t.Errorf("the variant's tags %q (the config's %q, variant %q), want viaproxy added to a copy", pass.Build.Tags, cfg.Build.Tags, pass.VariantName())
	}
}
