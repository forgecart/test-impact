// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// With database kinds, every test's process is told the directory of the
// kinds' catalogs beside the catalog's file; the map holds the catalog of
// each kind the kit wrote, and each test's use of each database by the
// kind its lines name.
func TestRecordKeepsTheCatalogAndTheUseOfEachDatabaseKind(t *testing.T) {
	t.Parallel()
	catalogs := map[string]string{"": `{"tables":["public.orders"]}`, "accounts": `{"tables":["public.users"]}`}
	r := onePackage(t, map[string]testRun{
		"TestA": {
			profile: profileOf("A"), prints: "--- PASS: TestA (0.00s)\nPASS\n", catalogs: catalogs,
			uses: `{"database":"a","tables":{"public.orders":{"scans":1}}}` + "\n" + `{"database":"b","kind":"accounts","tables":{"public.users":{"inserted":1}}}` + "\n",
		},
		"TestB": {
			profile: profileOf("B"), prints: "--- PASS: TestB (0.00s)\nPASS\n", catalogs: catalogs,
			uses: `{"database":"c","kind":"accounts","tables":{"public.users":{"scans":2}}}` + "\n",
		},
	}, []string{"TestA", "TestB"}, nil)
	r.config = filepath.Join(t.TempDir(), "kinds.testimpact.yaml")
	if err := os.WriteFile(r.config, []byte(fixtureConfigText+`database:
  migrations: [db/main/]
  kinds:
    accounts: {migrations: [db/accounts/]}
`), 0o600); err != nil {
		t.Fatalf("write the config: %v", err)
	}
	plan := planOfEvery(t, nil)
	out := filepath.Join(t.TempDir(), "map.json.gz")
	var stdout bytes.Buffer
	if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-plan", plan, "-out", out); err != nil {
		t.Fatalf("record: %v\n%s", err, stdout.String())
	}
	m, problem := readMap(out)
	if m == nil {
		t.Fatalf("the map: %s", problem)
	}
	if m.Catalog == nil || !slices.Equal(m.Catalog.Tables, []string{"public.orders"}) || m.Catalogs["accounts"] == nil || !slices.Equal(m.Catalogs["accounts"].Tables, []string{"public.users"}) {
		t.Errorf("the map's catalogs = %+v and %+v, want the unnamed database's and that of accounts", m.Catalog, m.Catalogs)
	}
	got := recordedBy(t, out)
	if a := got["TestA"]; a.DB == nil || !slices.Equal(a.DB.Scanned, []string{"public.orders"}) || a.DBs["accounts"] == nil || !slices.Equal(a.DBs["accounts"].Inserted, []string{"public.users"}) {
		t.Errorf("TestA used %+v and %+v, want the scan of orders of the unnamed database and the insert into users of accounts", a.DB, a.DBs)
	}
	if b := got["TestB"]; b.DB != nil || b.DBs["accounts"] == nil || !slices.Equal(b.DBs["accounts"].Scanned, []string{"public.users"}) {
		t.Errorf("TestB used %+v and %+v, want the scan of users of accounts alone", b.DB, b.DBs)
	}
	for _, name := range []string{"TestA", "TestB"} {
		runs := r.runsOf(name)
		if len(runs) != 1 || valueOf(runs[0].env, r.kitVar("catalogs")) == "" {
			t.Errorf("%s ran as %+v, want once, told the directory of the kinds' catalogs", name, runs)
		}
	}
}
