// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"go/build"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The cases of this file are what a changed source of generated code, which no
// plan sees, leaves of the order that a binary's packages start in
// (generatedstart.go).

// besides are the modules that the generated code of the cases needs, each
// with the packages that the cases ask of it and what those import of the real
// ones: pgx waits for what sqlc chooses for a type.
var besides = map[string]map[string][]string{
	"github.com/jackc/pgx/v5": {
		"pgconn": {"context", "errors", "net", "time"},
		"pgtype": {"database/sql", "database/sql/driver", "encoding/json", "errors", "fmt", "net/netip", "time"},
		"":       {"context", "errors", "github.com/jackc/pgx/v5/pgconn", "github.com/jackc/pgx/v5/pgtype"},
	},
	"github.com/pgvector/pgvector-go": {"": {"database/sql", "database/sql/driver", "errors"}},
	"google.golang.org/protobuf":      {"types/known/timestamppb": {"errors", "time"}},
}

// besidesTree returns the go.mod of the cases and the files of besides under
// third/, where it finds the modules.
func besidesTree() map[string]string {
	files, needs := map[string]string{}, "module example.com/repo\n\ngo 1.27\n"
	for _, module := range slices.Sorted(maps.Keys(besides)) {
		at := "third/" + path.Base(path.Dir(module))
		needs += "\nrequire " + module + " " + map[bool]string{true: "v5.0.0", false: "v0.0.0"}[strings.HasSuffix(module, "/v5")] + "\n\nreplace " + module + " => ./" + at + "\n"
		files[at+"/go.mod"] = "module " + module + "\n\ngo 1.27\n"
		for name, imports := range besides[module] {
			files[path.Join(at, name, "made.go")] = blankImports(strings.ReplaceAll(path.Base("/"+name), "/", "root"), imports...) + "\nvar Lost = map[string]int{\"lost\": 1}\n"
		}
	}
	files["go.mod"] = needs
	return files
}

// besidesRead returns the packages of besides as a toolchain reads them.
func besidesRead(t *testing.T) map[string]*build.Package {
	t.Helper()
	read, dir := map[string]*build.Package{}, t.TempDir()
	for name, text := range besidesTree() {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	for module, packages := range besides {
		for name, imports := range packages {
			at := filepath.Join(dir, "third", path.Base(path.Dir(module)), filepath.FromSlash(name))
			read[path.Join(module, name)] = &build.Package{Dir: at, GoFiles: []string{"made.go"}, Imports: imports}
		}
	}
	return read
}

// madeInput is orderChange.input for generated code that imports packages of
// besides, by the config of the cases.
func madeInput(t *testing.T, c orderChange, config func(*testimpact.Config)) (in testimpact.Input, base, updated map[string]string) {
	t.Helper()
	in, base, updated = c.input(t)
	in.Config.Generated.From = []string{"db/schema/"}
	in.Config.Generated.Sqlc = &testimpact.Sqlc{ConfigFiles: []string{"**/sqlc.yaml"}}
	if config != nil {
		config(in.Config)
	}
	src := in.Source.(anotherGo)
	src.read = besidesRead(t)
	in.Source = src
	links := map[string][]string{}
	for _, dir := range []string{"e2e/a", "e2e/b"} {
		for _, importPath := range linkedBy(src.toolchain, notingTree(c.old), dir) {
			if strings.HasPrefix(importPath, "golang.org/") {
				// The standard library has a copy of its own.
				importPath = "vendor/" + importPath
			}
			links[dir] = append(links[dir], importPath)
		}
		links[dir] = append(links[dir], c.lacks...)
	}
	in.Map.SetLinked(links)
	return in, base, updated
}

// unlistedGo is an anotherGo that cannot list the files of the tree.
type unlistedGo struct{ anotherGo }

func (unlistedGo) List() ([]string, bool) { return nil, false }

const (
	pgx      = "github.com/jackc/pgx/v5"
	pgconn   = pgx + "/pgconn"
	pgtype   = pgx + "/pgtype"
	pgvector = "github.com/pgvector/pgvector-go"
)

// protoOf is a proto file of a package of libs/gen, with the import lines and
// what it declares.
func protoOf(name string, lines []string, declares string) string {
	text := "syntax = \"proto3\";\n\npackage " + name + ";\n\n"
	for _, line := range lines {
		text += "import \"" + line + "\";\n"
	}
	return text + "\noption go_package = \"" + mp + "libs/gen/" + name + "\";\n\n" + declares
}

// Every case goes to the toolchain as well: the program is built with the
// generated files as the generator writes them for each tree, which the plan does
// not see.
func TestAChangedSourceOfGeneratedCodeLeavesTheOrderTold(t *testing.T) {
	t.Parallel()
	type files = map[string]string
	const (
		order  = ": the packages may start in another order: "
		linked = "its binary links the package libs/fees, which imports " + mp + "libs/money, a package that the binary links already, for the first time in libs/fees/fees.go" + order
		// today is what is said where the order cannot be told.
		today   = linked + "the test files of e2e/a start later, and e2e/a/a_test.go has an init function"
		made    = " is generated code, which the tree under test does not hold"
		message = "message Order {\n  string id = 1;\n}\n"
		service = "service Orders {\n  rpc Get(Order) returns (Order);\n}\n"
		more    = "message Order {\n  string id = 1;\n  string by = 2;\n}\n"
		cash    = "message Cash {\n  int64 cents = 1;\n}\n"
		column  = "ALTER TABLE orders ADD COLUMN paid timestamptz;\n"
		sqlc    = "version: \"2\"\nsql:\n  - engine: postgresql\n    queries: queries\n    gen:\n      go:\n        out: ../gen/queries\n        sql_package: pgx/v5\n"
		ids     = sqlc + "        overrides:\n          - {db_type: uuid, go_type: {import: example.com/repo/libs/ids, type: ID}}\n"
	)
	// queries is the package that sqlc makes, with what it imports beside its
	// db.go, and code a file of generated code that acts and imports the paths.
	queries := func(imports ...string) string {
		return notesStart("queries", "queries", slices.Concat([]string{"context", pgx, pgconn}, imports)...)
	}
	code := func(name string, imports ...string) string { return notesStart(name, name, imports...) }
	const (
		made1    = "libs/gen/queries/made.go"
		ordersGo = "libs/gen/orders/orders.pb.go"
		serves   = "libs/gen/orders/ordersconnect/orders.connect.go"
		own      = mp + "libs/gen/orders"
		genCash  = mp + "libs/gen/cash"
		genCoin  = mp + "libs/gen/coin"
		proto    = "proto/orders.proto"
		lands    = "db/schema/2.sql"
	)
	says := files{"libs/fees/fees.go": amountFile}
	// shop has the test file import the packages of libs beside the two that
	// change places, and the two of generated code.
	shop := func(links []string, sets ...files) files {
		return mergeFiles(append([]files{{
			"libs/money/money.go": moneyFile, "libs/fees/fees.go": feesFile, "e2e/a/a_test.go": linksLibs(slices.Concat([]string{"money", "fees", "gen/orders", "gen/queries"}, links)...),
			made1: queries("time"), "libs/store/sqlc.yaml": sqlc, "libs/store/queries/orders.sql": "-- name: GetOrder :one\nSELECT id FROM orders;\n",
			ordersGo: code("orders", "errors"), proto: protoOf("orders", nil, message),
		}}, sets...))
	}
	served := files{serves: notesStart("ordersconnect", "connect", own, "context"), proto: protoOf("orders", nil, message+service)}
	withCash := files{"libs/gen/cash/cash.pb.go": code("cash", "errors"), "proto/cash.proto": protoOf("cash", nil, cash)}
	withCoin := files{"libs/gen/coin/coin.pb.go": code("coin", "errors"), "proto/coin.proto": protoOf("coin", nil, "message Coin {}\n")}
	every := func(cfg *testimpact.Config) { cfg.Generated.Proto.ImportsEvery = []string{"libs/gen/contract"} }
	contract := files{"libs/gen/contract/c.go": code("contract", own)}
	idsFirst := files{"libs/ids/ids.go": code("ids"), "libs/store/sqlc.yaml": ids}
	and := func(sets ...files) files { return mergeFiles(append([]files{says}, sets...)) }
	// stamps is a package made from a proto file that lies where sqlc would write
	// its code by the layout of the queries, asks the query file that has it do so,
	// and pgxStamps the package as sqlc makes it.
	const stampsGo, asked = "libs/stamps/gen/stamps.pb.go", "libs/stamps/queries/stamps.sql"
	stamps := files{stampsGo: code("stamps", "errors"), "proto/stamps.proto": strings.Replace(protoOf("stamps", nil, message), "libs/gen/stamps", "libs/stamps/gen", 1)}
	asks := files{asked: "-- name: GetStamp :one\nSELECT id FROM stamps;\n"}
	pgxStamps := files{stampsGo: code("stamps", "context", pgx, pgconn)}
	withStamps := func(sets ...files) files {
		return shop([]string{"stamps/gen"}, append([]files{stamps}, sets...)...)
	}
	laid := func(cfg *testimpact.Config) { cfg.Generated.Sqlc.Queries, cfg.Generated.Sqlc.Gen = "queries", "gen" }
	replaced := func(cfg *testimpact.Config) {
		cfg.Generated.Sqlc.QueriesPackage = testimpact.Replace{From: "/stamps/queries/", To: "/stamps/gen"}
	}
	const (
		reads  = "libs/store/queries/orders.sql"
		near   = "-- name: GetOrder :one\nSELECT near FROM orders;\n"
		schema = "db/schema/1.sql"
		vector = "CREATE TABLE orders (id uuid, near vector(3));\n"
	)
	for _, c := range []struct {
		orderChange
		config func(*testimpact.Config)
		// unlisted says that the files of the tree cannot be listed.
		unlisted bool
	}{
		// Typed queries.
		{orderChange: orderChange{name: "a landed migration adds a column", old: shop(nil), lands: files{lands: column, made1: queries("time", pgtype)}, updated: says, was: "orders queries tests"}},
		{orderChange: orderChange{name: "a migration of the change does", old: shop(nil), updated: and(files{lands: column, made1: queries(pgtype, "net/netip", "encoding/json")}), was: "orders queries tests"}},
		{orderChange: orderChange{name: "the config has no generated.sqlc", old: shop(nil), lands: files{lands: column}, updated: says, was: "orders queries tests", why: today}, config: func(cfg *testimpact.Config) { cfg.Generated.Sqlc = nil }},
		{orderChange: orderChange{name: "an override names a package that acts, and starts before", old: shop([]string{"ids"}, idsFirst), lands: files{lands: column, made1: queries("time", mp+"libs/ids")}, updated: says, was: "ids orders queries tests"}},
		{orderChange: orderChange{name: "it is one for every entry, in its short form", old: shop([]string{"ids"}, idsFirst, files{"libs/store/sqlc.yaml": sqlc + "overrides:\n  go:\n    overrides:\n      - {column: orders.id, go_type: \"*example.com/repo/libs/ids.ID\"}\n"}), lands: files{lands: column, made1: queries("time", mp+"libs/ids")}, updated: says, was: "ids orders queries tests"}},
		{orderChange: orderChange{name: "it is one of a config of version 1, and the binary does not link it", old: shop(nil, idsFirst, files{"libs/store/sqlc.yaml": "version: \"1\"\npackages:\n  - {path: ../gen/queries, queries: queries}\noverrides:\n  - {db_type: uuid, go_type: example.com/repo/libs/ids.ID}\n"}), lands: files{lands: column}, updated: says, was: "orders queries tests", why: today}},
		{orderChange: orderChange{name: "a config of version 1 without one", old: shop(nil, files{"libs/store/sqlc.yaml": "version: \"1\"\npackages:\n  - {path: ../gen/queries, queries: queries}\n"}), lands: files{lands: column}, updated: says, was: "orders queries tests"}},
		{orderChange: orderChange{name: "that one starts after the package", old: shop([]string{"ids"}, idsFirst, files{"libs/ids/ids.go": code("ids", pgx)}), lands: files{lands: column}, updated: says, was: "orders queries ids tests", why: today}},
		{orderChange: orderChange{name: "the binary does not link it", old: shop(nil, idsFirst), lands: files{lands: column}, updated: says, was: "orders queries tests", why: today}},
		{orderChange: orderChange{name: "it is linked by the package alone, which may drop it in the change", old: shop(nil, idsFirst, files{made1: queries(mp + "libs/ids")}), updated: and(files{lands: column, made1: queries("time")}), was: "ids orders queries tests", is: "orders queries tests", why: today}},
		{orderChange: orderChange{name: "a landing may have dropped it", old: shop(nil, idsFirst, files{made1: queries(mp + "libs/ids")}), lands: files{lands: column}, updated: says, was: "ids orders queries tests"}},
		{orderChange: orderChange{
			name: "a landing did, and the change imports it", old: shop(nil, idsFirst, files{made1: queries(mp + "libs/ids")}), lands: files{lands: column, made1: queries("time")},
			updated: files{"libs/fees/ids.go": blankImports("fees", mp+"libs/ids")}, was: "orders queries tests", is: "ids orders queries tests",
			why: "its binary links the package libs/fees, which imports " + mp + "libs/ids for the first time in libs/fees/ids.go: libs/ids/ids.go has an init function",
		}},
		{orderChange: orderChange{name: "a config whose overrides cannot be read", old: shop([]string{"ids"}, idsFirst, files{"libs/store/sqlc.yaml": sqlc + "        overrides: uuid\n"}), lands: files{lands: column}, updated: says, was: "ids orders queries tests", why: today}},
		{orderChange: orderChange{name: "a column of the type vector", old: shop(nil), lands: files{lands: "ALTER TABLE orders ADD COLUMN near VECTOR(3);\n", made1: queries("time", pgvector)}, updated: says, was: "orders queries tests", why: today}},
		{orderChange: orderChange{name: "a column of the type tsvector", old: shop(nil), lands: files{lands: "ALTER TABLE orders ADD COLUMN words tsvector;\n"}, updated: says, was: "orders queries tests"}},
		{orderChange: orderChange{name: "the package uses database/sql", old: shop(nil, files{made1: notesStart("queries", "queries", "context", "database/sql")}), lands: files{lands: column}, updated: says, was: "orders queries tests", why: today}},
		{orderChange: orderChange{name: "a query file", old: shop(nil), lands: files{"libs/store/queries/orders.sql": "-- name: GetOrder :one\nSELECT paid FROM orders;\n", made1: queries(pgtype)}, updated: says, was: "orders queries tests"}},
		{orderChange: orderChange{name: "the config of sqlc", old: shop(nil), lands: files{"libs/store/sqlc.yaml": sqlc + "        emit_interface: true\n"}, updated: says, was: "orders queries tests", why: today}},
		{orderChange: orderChange{name: "a config of sqlc that a plugin makes the package by", old: shop(nil, files{"libs/store/sqlc.yaml": "version: \"2\"\nsql:\n  - engine: postgresql\n    codegen: [{plugin: go, out: ../gen/queries}]\n"}), lands: files{lands: column}, updated: says, was: "orders queries tests", why: today}},
		{orderChange: orderChange{name: "the package is one of the fixed layout", old: shop(nil, files{"libs/store/sqlc.yaml": "", "db/sqlc/queries.yaml": strings.Replace(sqlc, "../gen", "../../libs/gen", 1)}), lands: files{lands: column}, updated: says, was: "orders queries tests"}, config: func(cfg *testimpact.Config) {
			cfg.Generated.Sqlc = &testimpact.Sqlc{Configs: "db/sqlc", ConfigOut: "libs/gen/{name}"}
		}},
		{orderChange: orderChange{name: "only a part of its path says that sqlc makes it", old: shop(nil, files{"libs/store/sqlc.yaml": ""}), lands: files{lands: column}, updated: says, was: "orders queries tests", why: today}, config: func(cfg *testimpact.Config) {
			cfg.Generated.Sqlc = &testimpact.Sqlc{QueriesPackage: testimpact.Replace{From: "/store/queries/", To: "/gen/queries"}}
		}},
		{orderChange: orderChange{
			name: "what the package may import by now gains an import, and a package of another module is not at hand", old: shop([]string{"ids"}, idsFirst, files{"libs/ids/ids.go": "package ids\n\nvar Names = map[string]int{\"zero\": 0}\n", "e2e/a/a_test.go": strings.Replace(linksLibs("money", "fees", "ids", "gen/orders", "gen/queries"), "func init() { log.Order = append(log.Order, \"tests\") }\n", "", 1)}),
			lacks: []string{"example.org/gone"}, lands: files{lands: column, made1: queries("time", mp+"libs/ids")}, updated: files{"libs/ids/more.go": blankImports("ids", mp+"libs/money")}, was: "orders queries",
			why: "its binary links the package libs/ids, which imports " + mp + "libs/money, a package that the binary links already, for the first time in libs/ids/more.go" + order + "libs/gen/queries starts later, and libs/gen/queries" + made,
		}},

		// A package that lies where sqlc would write its code by the layout.
		{orderChange: orderChange{name: "a package made from proto files has the directory of one of sqlc's", old: withStamps(), lands: files{lands: column}, updated: says, was: "orders stamps queries tests"}, config: laid},
		{orderChange: orderChange{name: "it has it by queriesPackage", old: withStamps(), lands: files{lands: column}, updated: says, was: "orders stamps queries tests"}, config: replaced},
		{orderChange: orderChange{name: "the tree has a query file for it, and no config of sqlc", old: withStamps(asks), lands: files{lands: column}, updated: says, was: "orders stamps queries tests", why: today}, config: laid},
		{orderChange: orderChange{name: "the tree has one by queriesPackage", old: withStamps(asks), lands: files{lands: column}, updated: says, was: "orders stamps queries tests", why: today}, config: replaced},
		{orderChange: orderChange{name: "the change takes that query file away", old: withStamps(asks), lands: files{lands: column}, updated: and(files{asked: ""}), was: "orders stamps queries tests", why: today}, config: laid},
		{orderChange: orderChange{name: "the change brings it", old: withStamps(), lands: files{lands: column}, updated: and(asks), was: "orders stamps queries tests", why: today}, config: laid},
		{orderChange: orderChange{name: "a config of sqlc names the package, which has no query file", old: withStamps(pgxStamps, files{"libs/stamps/sqlc.yaml": strings.Replace(sqlc, "../gen/queries", "gen", 1)}), lands: files{lands: column}, updated: says, was: "orders queries stamps tests"}, config: laid},
		{orderChange: orderChange{name: "that config names a package that the binary does not link", old: withStamps(pgxStamps, files{"libs/ids/ids.go": code("ids"), "libs/stamps/sqlc.yaml": strings.Replace(ids, "../gen/queries", "gen", 1)}), lands: files{lands: column}, updated: says, was: "orders queries stamps tests", why: today}, config: laid},
		{orderChange: orderChange{name: "the files of the tree cannot be listed", old: withStamps(files{"e2e/a/a_test.go": linksLibs("money", "fees", "gen/orders", "stamps/gen")}), lands: files{lands: column}, updated: says, was: "orders stamps tests", why: today}, unlisted: true, config: func(cfg *testimpact.Config) {
			cfg.Generated.Sqlc = &testimpact.Sqlc{Queries: "queries", Gen: "gen"}
		}},

		// A type of a column that the schema had before.
		{orderChange: orderChange{name: "a query file, and the schema has a column of the type vector", old: shop(nil, files{schema: vector}), lands: files{reads: near, made1: queries("time", pgvector)}, updated: says, was: "orders queries tests", why: today}},
		{orderChange: orderChange{name: "a query file of the change, and the schema has one", old: shop(nil, files{schema: vector}), updated: and(files{reads: near, made1: queries("time", pgvector)}), was: "orders queries tests", why: today}},
		{orderChange: orderChange{name: "the config of sqlc alone names that schema", old: shop(nil, files{"db/tables/1.sql": vector, "libs/store/sqlc.yaml": strings.Replace(sqlc, "    gen:", "    schema: ../../db/tables\n    gen:", 1)}), lands: files{reads: near, made1: queries("time", pgvector)}, updated: says, was: "orders queries tests", why: today}},
		{orderChange: orderChange{name: "a config of the fixed layout does", old: shop(nil, files{"db/tables/1.sql": vector, "libs/store/sqlc.yaml": "", "db/sqlc/queries.yaml": strings.NewReplacer("queries: queries", "queries: ../../libs/store/queries\n    schema: ../tables", "../gen", "../../libs/gen").Replace(sqlc)}), lands: files{lands: column, made1: queries("time", pgvector)}, updated: says, was: "orders queries tests", why: today}, config: func(cfg *testimpact.Config) {
			cfg.Generated.Sqlc = &testimpact.Sqlc{Configs: "db/sqlc", ConfigOut: "libs/gen/{name}"}
		}},
		{orderChange: orderChange{name: "a file that no code is generated from names the type", old: shop(nil, files{"docs/orders.sql": vector}), lands: files{reads: near, made1: queries(pgtype)}, updated: says, was: "orders queries tests"}},
		{orderChange: orderChange{name: "a query file, and the schema has a column of the type tsvector", old: shop(nil, files{schema: strings.Replace(vector, "vector(3)", "tsvector", 1)}), lands: files{reads: near, made1: queries(pgtype)}, updated: says, was: "orders queries tests"}},

		// Proto files.
		{orderChange: orderChange{name: "one more rpc, with messages of the file", old: shop([]string{"gen/orders/ordersconnect"}, served), lands: files{proto: protoOf("orders", nil, message+strings.Replace(service, "}", "  rpc Put(Order) returns (Order);\n}", 1))}, updated: says, was: "orders connect queries tests"}},
		{orderChange: orderChange{
			name: "one more rpc that takes a message of a file it imports", old: shop([]string{"gen/orders/ordersconnect"}, served, withCash, files{proto: protoOf("orders", []string{"cash.proto"}, message+service), ordersGo: code("orders", genCash)}),
			lands:   files{proto: protoOf("orders", []string{"cash.proto"}, message+strings.Replace(service, "}", "  rpc Pay(cash.Cash) returns (Order);\n}", 1)), serves: notesStart("ordersconnect", "connect", own, genCash, "context")},
			updated: says, was: "cash orders connect queries tests",
		}},
		{orderChange: orderChange{name: "no rpc takes or returns one of the file any more", old: shop([]string{"gen/orders/ordersconnect"}, served, withCash), lands: files{proto: protoOf("orders", []string{"cash.proto"}, message+"service Orders {\n  rpc Pay(cash.Cash) returns (cash.Cash);\n}\n"), ordersGo: code("orders", genCash), serves: notesStart("ordersconnect", "connect", genCash, "context")}, updated: says, was: "cash orders connect queries tests", why: today}},
		{orderChange: orderChange{name: "an import line in a landing, of a package that is new to the binary", old: shop(nil, withCash), lands: files{proto: protoOf("orders", []string{"cash.proto"}, message), ordersGo: code("orders", "errors", genCash)}, updated: says, was: "cash orders queries tests"}},
		{orderChange: orderChange{name: "one of a file of protobuf's own", old: shop(nil), lands: files{proto: protoOf("orders", []string{"google/protobuf/timestamp.proto"}, message), ordersGo: code("orders", "errors", "google.golang.org/protobuf/types/known/timestamppb")}, updated: says, was: "orders queries tests"}},
		{orderChange: orderChange{
			name: "one in the change, and two that act change places", old: shop([]string{"gen/cash"}, withCash, files{"libs/gen/cash/cash.pb.go": code("cash", "text/tabwriter")}),
			updated: and(files{proto: protoOf("orders", []string{"cash.proto"}, message), ordersGo: code("orders", "errors", genCash)}), was: "orders cash queries tests", is: "cash orders queries tests",
			why: linked + "libs/gen/orders starts later than libs/gen/cash now, and libs/gen/orders" + made + ", and libs/gen/cash" + made,
		}},
		{orderChange: orderChange{name: "one in the change of a package that acts and is new to the binary", old: shop(nil, withCash), updated: and(files{proto: protoOf("orders", []string{"cash.proto"}, message), ordersGo: code("orders", "errors", genCash)}), was: "orders queries tests", is: "cash orders queries tests", why: today}},
		{orderChange: orderChange{
			name: "a line goes that another file of the package has", old: shop([]string{"gen/cash"}, withCash, files{proto: protoOf("orders", []string{"cash.proto"}, message), "proto/more.proto": protoOf("orders", []string{"cash.proto"}, "message More {}\n"), ordersGo: code("orders", genCash)}),
			lands: files{proto: protoOf("orders", nil, message)}, updated: says, was: "cash orders queries tests",
		}},
		{orderChange: orderChange{
			name: "the last line of a package goes in the change, and two that act change places", old: shop([]string{"gen/cash"}, withCash, files{proto: protoOf("orders", []string{"cash.proto"}, message), ordersGo: code("orders", genCash, "errors"), "libs/gen/cash/cash.pb.go": code("cash", "text/tabwriter")}),
			updated: and(files{proto: protoOf("orders", nil, message), ordersGo: code("orders", "errors")}), was: "cash orders queries tests", is: "orders cash queries tests",
			why: linked + "libs/gen/cash starts later than libs/gen/orders now, and libs/gen/cash" + made + ", and libs/gen/orders" + made,
		}},
		{orderChange: orderChange{
			name: "a landing adds a line and the change another", old: shop([]string{"gen/cash", "gen/coin"}, withCash, withCoin),
			lands: files{proto: protoOf("orders", []string{"cash.proto"}, message), ordersGo: code("orders", genCash)}, updated: and(files{proto: protoOf("orders", []string{"cash.proto", "coin.proto"}, message), ordersGo: code("orders", genCash, genCoin)}),
			was: "cash coin orders queries tests",
		}},
		{orderChange: orderChange{name: "the first service", old: shop(nil), lands: files{proto: protoOf("orders", nil, message+service)}, updated: says, was: "orders queries tests", why: today}},
		{orderChange: orderChange{name: "an import line of a file that is not in the tree", old: shop(nil), lands: files{proto: protoOf("orders", []string{"gone.proto"}, message)}, updated: says, was: "orders queries tests", why: today}},
		{orderChange: orderChange{name: "a message changed, and the binary links a package of importsEvery", old: shop([]string{"gen/contract"}, contract), lands: files{proto: protoOf("orders", nil, more)}, updated: says, was: "orders contract queries tests"}, config: every},
		{orderChange: orderChange{name: "a proto file came too", old: shop([]string{"gen/contract"}, contract), lands: files{proto: protoOf("orders", nil, more), "proto/cash.proto": protoOf("cash", nil, cash), "libs/gen/cash/cash.pb.go": code("cash"), "libs/gen/contract/c.go": code("contract", own, genCash)}, updated: says, was: "cash orders contract queries tests", why: today}, config: every},
		{orderChange: orderChange{name: "a migration and an import line landed", old: shop([]string{"gen/cash"}, withCash), lands: files{lands: column, proto: protoOf("orders", []string{"cash.proto"}, message), ordersGo: code("orders", genCash)}, updated: says, was: "cash orders queries tests"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in, base, updated := madeInput(t, c.orderChange, c.config)
			if c.unlisted {
				in.Source = unlistedGo{in.Source.(anotherGo)}
			}
			if was := startedAs(t, treeWith(base, besidesTree())); was != c.was {
				t.Errorf("the packages started as %q before, want %q", was, c.was)
			}
			is := c.is
			if is == "" {
				is = c.was
			}
			if got := startedAs(t, treeWith(updated, besidesTree())); got != is {
				t.Errorf("the packages start as %q, want %q", got, is)
			}
			plan := besideNew(t, in)
			reasons := allOf(plan, "e2e/a TestOrder")
			if c.why == "" && len(plan.Picks) != 0 || c.why != "" && (len(plan.Picks) != 1 || !slices.Contains(reasons, c.why)) {
				t.Errorf("picked %v (%q), want e2e/a TestOrder for %q", pickedIDs(plan), reasons, c.why)
			}
		})
	}
}
