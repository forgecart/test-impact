// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The cases of this file change a proto file whose generated code the tree
// does not hold, and no lookup with it: which tests a declaration that came
// reaches by itself. The fixture is that of protoinit_test.go.

// alone is a change of the orders file and of nothing else.
func alone(updated string) map[string]fileEdit {
	return map[string]fileEdit{ordersFile: {ordersProto, updated}}
}

// probesOfAnRPC are the cheapest tests of the binaries that link the
// interfaces of the service, which run for an rpc that came, and runsCode the
// test that executed the code of the file, which runs for any change of it.
var (
	probesOfAnRPC = []string{"e2e/a TestFast", "e2e/b TestQuick", "e2e/c TestApart"}
	runsCode      = []string{"e2e/a TestUses"}
)

// picksWhole plans the case whole and holds its picks against want.
func picksWhole(t *testing.T, name string, c protoCase, want ...[]string) (reasons map[string]string, notes []string) {
	t.Helper()
	plan := c.whole(t)
	got, reasons := picksOf(t, plan)
	all := slices.Compact(slices.Sorted(slices.Values(slices.Concat(want...))))
	if !slices.Equal(got, all) {
		t.Errorf("%s: picked %q, want %q (reasons %q)", name, got, all, reasons)
	}
	return reasons, plan.Notes
}

func TestADeclarationThatCameReachesTheTestsThatListOrReadWhatIsGenerated(t *testing.T) {
	t.Parallel()
	const came = ", and " + ordersFile + " gained the rpc Track and 2 more"
	// Both executed See of libs/list/list.go.
	lists := []string{"e2e/a TestLists", "e2e/c TestApart"}
	opens := []string{"e2e/a TestOther"}
	for _, c := range []struct {
		name string
		protoCase
		want      []string
		test, how string
	}{
		{
			name:      "it holds every call of gRPC's description of a service against a list",
			protoCase: protoCase{more: map[string]string{listFile: "package list\n\nimport ordersv1 \"example.com/repo/gen/orders/v1\"\n\nfunc See() {\n\tfor _, m := range ordersv1.OrderService_ServiceDesc.Methods {\n\t\tscopeOf(m.MethodName)\n\t}\n}\n"}},
			want:      lists, test: "e2e/a TestLists", how: "executed libs/list/list.go See, which reads or hands on what lists a descriptor or a type (Methods)",
		},
		{
			name:      "it reads a published set of descriptors",
			protoCase: protoCase{more: map[string]string{listFile: "package list\n\nfunc See() []byte { return read(\"gen/api.binpb\") }\n"}},
			want:      lists, test: "e2e/a TestLists", how: "executed libs/list/list.go See, which holds the name .binpb in a text",
		},
		{
			name:      "it renders a template that is handed the descriptor",
			protoCase: protoCase{more: map[string]string{listFile: "package list\n\nimport ordersv1 \"example.com/repo/gen/orders/v1\"\n\nfunc See() { page.Execute(os.Stdout, ordersv1.File_orders_v1_orders_proto.Services().ByName(\"OrderService\")) }\n"}},
			want:      lists, test: "e2e/a TestLists", how: "executed libs/list/list.go See, which hands a descriptor to the method Execute",
		},
		{
			name:      "it builds a program by a script or by the toolchain's path: the go command opened a go.mod",
			protoCase: protoCase{opened: "go.mod"},
			want:      opens, test: "e2e/a TestOther", how: "opened go.mod, as the go command does, which reads generated code",
		},
		{
			name:      "its own function lists the methods",
			protoCase: protoCase{more: map[string]string{"e2e/a/a_test.go": "package a\n\nfunc TestReads(t *testing.T) {}\n\nfunc TestOther(t *testing.T) { d.Methods() }\n"}},
			want:      opens, test: "e2e/a TestOther", how: "TestOther of e2e/a/a_test.go lists what a descriptor or a type holds (Methods)",
		},
		{
			name:      "it executed a package that embeds a file the tree does not hold",
			protoCase: protoCase{embedded: "libs/z/api.json"},
			want:      []string{"e2e/a TestOther", "e2e/b TestSlow"}, test: "e2e/a TestOther", how: "executed the package libs/z, which embeds libs/z/api.json, a file the tree does not hold and that may be generated",
		},
		{
			name:      "it executed a function that lists only since a landing",
			protoCase: protoCase{landed: map[string]fileEdit{listFile: {"package list\n\nfunc See() {}\n", lister}}},
			want:      lists, test: "e2e/a TestLists", how: "executed libs/list/list.go See, which lists what a descriptor or a type holds (Methods)",
		},
		{
			name:      "it executed code that names a constant with the file's name",
			protoCase: protoCase{more: map[string]string{listFile: "package list\n\nconst (\n\tapi   = \"gen/api.json\"\n\tother = \"docs\"\n)\n\nfunc See() []byte { return read(api) }\n", "libs/list/near.go": "package list\n\nfunc Near() []byte { return read(other) }\n"}},
			want:      lists, test: "e2e/a TestLists", how: "executed libs/list/list.go See, which uses api, changed in what is generated: libs/list/list.go holds the name gen/api.json in a text",
		},
		{
			name:      "its binary lists the methods as it starts",
			protoCase: protoCase{more: map[string]string{listFile: "package list\n\nvar all = service.Methods()\n\nfunc See() {}\n"}},
			want:      append(slices.Clone(everyLinker), "e2e/c TestApart"), test: "e2e/a TestLists", how: "its binary links the package libs/list, and a declaration of libs/list/list.go outside its functions lists",
		},
	} {
		if c.changed == nil {
			c.changed = alone(withRPC)
		}
		reasons, _ := picksWhole(t, c.name, c.protoCase, runsCode, probesOfAnRPC, c.want)
		if reason := reasons[c.test]; !strings.HasPrefix(reason, c.how) || !strings.HasSuffix(reason, came) {
			t.Errorf("%s: reason %q, want %q and %q", c.name, reason, c.how, came)
		}
	}
}

// What much code has, and hardly any uses to see what came, reaches no test
// by itself: these run for a lookup that changed alone.
func TestADeclarationThatCameLeavesOutWhatOnlyMaySeeIt(t *testing.T) {
	t.Parallel()
	const imports = "package list\n\nimport ordersv1 \"example.com/repo/gen/orders/v1\"\n\n"
	for name, list := range map[string]string{
		"it names the message that grew":            imports + "func See() any { return &ordersv1.PlaceRequest{} }\n",
		"it counts the fields of a Go type":         "package list\n\nimport \"reflect\"\n\nfunc See(x any) int { return reflect.TypeOf(x).NumField() + reflect.TypeOf(x).NumMethod() + len(reflect.VisibleFields(reflect.TypeOf(x))) }\n",
		"it has the field's name in a text":         "package list\n\nfunc See() string { return \"gift_note\" }\n",
		"it writes the fields that are not set":     "package list\n\nfunc See() any { return protojson.MarshalOptions{EmitUnpopulated: true} }\n",
		"it looks one message up":                   "package list\n\nfunc See(d file) any { return d.Messages().ByName(\"PlaceRequest\") }\n",
		"it lists what gained nothing":              "package list\n\nfunc See(d file) any { return d.Services() }\n",
		"another generator made it, and it is held": "// Code generated by protoc-gen-docs. DO NOT EDIT.\n\npackage list\n\nfunc See(d message) any { return d.Fields() }\n",
	} {
		c := protoCase{more: map[string]string{listFile: list}, changed: alone(withField)}
		picksWhole(t, name, c, runsCode)
	}
	fields := protoCase{more: map[string]string{listFile: "package list\n\nfunc See(d message) any { return d.Fields() }\n"}, changed: alone(withField)}
	picksWhole(t, "it lists the fields", fields, runsCode, []string{"e2e/a TestLists", "e2e/c TestApart"})
}

// A hand-written fake of a service lacks the method of an rpc that came, and
// its binary does not build. Which package holds the interface it is one of,
// the map says.
func TestAnRPCThatCameRunsATestOfEachBinaryThatLinksTheService(t *testing.T) {
	t.Parallel()
	const gen = "gen/orders/v1"
	// Only the binary of e2e/a links connect's package.
	apart := func(m *testimpact.Map) {
		m.Packages["libs/list"] = testimpact.Package{Imports: []string{gen}}
	}
	reasons, _ := picksWhole(t, "every binary links connect's package", protoCase{changed: alone(withRPC)}, runsCode, probesOfAnRPC)
	if reason, want := reasons["e2e/c TestApart"], "the cheapest test of its binary, which links the package "+gen+"/ordersv1connect: "+ordersFile+" gained the rpc Track, and a hand-written type that serves the service or stands in for it may no longer build"; reason != want {
		t.Errorf("reason %q, want %q", reason, want)
	}
	picksWhole(t, "one binary does", protoCase{changed: alone(withRPC), recorded: apart}, runsCode, []string{"e2e/a TestFast"})
	picksWhole(t, "gRPC's code stands beside the messages", protoCase{changed: alone(withRPC), recorded: apart, executed: gen + "/orders_grpc.pb.go#RegisterOrderServiceServer"}, runsCode, probesOfAnRPC)
	picksWhole(t, "no package of connect's is known", protoCase{changed: alone(withRPC), recorded: func(m *testimpact.Map) {
		apart(m)
		delete(m.Packages, gen+"/ordersv1connect")
	}}, runsCode, probesOfAnRPC)
	picksWhole(t, "what came is no rpc", protoCase{changed: alone(withKinds)}, runsCode)
	picksWhole(t, "the rpc is one of a service that came", protoCase{changed: alone(edited(withKinds, "service ReturnService {}", "service ReturnService { rpc Take(Parcel) returns (Parcel); }"))}, runsCode)
}

// What else changed in the file, or beside it, hides nothing that came.
func TestADeclarationThatCameIsSeenBesideAnyOtherChange(t *testing.T) {
	t.Parallel()
	lists := []string{"e2e/a TestLists", "e2e/c TestApart"}
	more := map[string]string{listFile: "package list\n\nfunc See(d file) { d.Services().ByName(\"OrderService\").Methods(); d.Messages() }\n"}
	const imported = "import \"google/protobuf/timestamp.proto\";\n"
	const parcels = "proto/parcels/v1/parcels.proto"
	parcelsProto := strings.ReplaceAll(protoTree()["proto/shipping/v1/shipped.proto"], "shipping", "parcels")
	for name, changed := range map[string]map[string]fileEdit{
		"an import came with it":       alone(edited(withRPC, imported, imported+"import \"google/protobuf/empty.proto\";\n")),
		"a value of an enum did":       alone(edited(withRPC, "WAY_UNSPECIFIED = 0;\n", "WAY_UNSPECIFIED = 0;\n  WAY_AIR = 1;\n")),
		"the generator's config moved": {ordersFile: {ordersProto, withRPC}, "buf.gen.yaml": {"version: v1\n", "version: v2\n"}},
		"the file cannot be read":      alone(ordersProto + "?\n"),
		"nor could it before":          {ordersFile: {ordersProto + "?\n", ordersProto}},
	} {
		reasons, _ := picksWhole(t, name, protoCase{more: more, changed: changed}, runsCode, probesOfAnRPC, lists)
		how := " gained the rpc Track"
		if strings.HasSuffix(changed[ordersFile][0]+changed[ordersFile][1], "?\n") || strings.Contains(changed[ordersFile][0], "?") {
			how = ordersFile + ", which cannot be read, may have gained a declaration"
		}
		if reason := reasons["e2e/a TestLists"]; !strings.Contains(reason, how) {
			t.Errorf("%s: reason %q, want one that says %q", name, reason, how)
		}
	}
	picksWhole(t, "nothing came, and a comment changed", protoCase{more: more, changed: alone(edited(ordersProto, "// Place places one.", "// Place places an order."))}, runsCode)
	picksWhole(t, "a value of an enum came alone", protoCase{more: more, changed: alone(withValue)}, runsCode)
	picksWhole(t, "the file went", protoCase{more: more, changed: alone("")}, runsCode)
	picksWhole(t, "the file is new", protoCase{more: more, changed: map[string]fileEdit{parcels: {"", parcelsProto}}}, lists)
	both := protoCase{more: more, changed: map[string]fileEdit{parcels: {"", parcelsProto}, ordersFile: {ordersProto, withRPC}}}
	reasons, _ := picksWhole(t, "two files gained some", both, runsCode, probesOfAnRPC, lists)
	if reason, how := reasons["e2e/a TestLists"], ordersFile+" gained the rpc Track and 2 more, as did 1 more of the changed proto files"; !strings.HasSuffix(reason, how) {
		t.Errorf("reason %q, want one that ends %q", reason, how)
	}
}

// Where the rule sometimes=function leaves a test out, so it does here.
func TestWhatListsANewcomerFollowsTheLevels(t *testing.T) {
	t.Parallel()
	c := protoCase{more: map[string]string{listFile: lister}, changed: alone(withRPC), unsteady: true}
	lists := []string{"e2e/a TestLists"}
	picksWhole(t, "at the widest level", c, runsCode, probesOfAnRPC, lists, []string{"e2e/a TestNear"})
	c.levels = testimpact.Levels{Sometimes: "function"}
	picksWhole(t, "at sometimes=function", c, runsCode, probesOfAnRPC, lists)
}

// A declaration that landed is no change of the gate's: it makes no record
// older than the code its test runs.
func TestADeclarationThatLandedMakesNoRecordOld(t *testing.T) {
	t.Parallel()
	const file = "libs/came/came.go"
	c := protoCase{
		more:    map[string]string{listFile: lister},
		landed:  map[string]fileEdit{ordersFile: {ordersProto, withRPC}, "libs/came/more.go": {"", "package came\n"}},
		changed: map[string]fileEdit{file: {"", "package came\n\nfunc Came() {}\n"}},
	}
	reasons, _ := picksWhole(t, "a change in a package that came", c, runsCode)
	if reason, how := reasons["e2e/a TestUses"], "its record is older than the code it runs"; !strings.HasPrefix(reason, how) {
		t.Errorf("reason %q, want one that starts %q", reason, how)
	}
}

func TestAPlanThatCannotListTheTreeSaysThatWhoListsIsNotTold(t *testing.T) {
	t.Parallel()
	_, notes := picksWhole(t, "a source without a list", protoCase{more: map[string]string{listFile: lister}, changed: alone(withRPC), unlisted: true}, runsCode, probesOfAnRPC)
	if want := ordersFile + ": which tests list what it gained is not told: the files of the tree cannot be listed"; !slices.Contains(notes, want) {
		t.Errorf("notes %q, want %q", notes, want)
	}
}
