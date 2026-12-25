// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"go/build"
	sources "go/importer"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"
	"testing"
)

// notPlain are what the packages of plainFuncs export beside those, and what the
// types of plainMethods do beside those, each group with why it is none.
var notPlain = map[string][][2]string{
	"strconv": {
		{"AppendBool AppendFloat AppendInt AppendQuote AppendQuoteRune AppendQuoteRuneToASCII AppendQuoteRuneToGraphic AppendQuoteToASCII AppendQuoteToGraphic AppendUint", "may write behind the slice it is given"},
	},
	"strings": {
		{"ContainsFunc FieldsFunc FieldsFuncSeq IndexFunc LastIndexFunc Map TrimFunc TrimLeftFunc TrimRightFunc", "calls the function it is given"},
	},
	"bytes": {
		{"ContainsFunc FieldsFunc FieldsFuncSeq IndexFunc LastIndexFunc Map TrimFunc TrimLeftFunc TrimRightFunc", "calls the function it is given"},
	},
	"unicode/utf8": {
		{"AppendRune", "may write behind the slice it is given"},
		{"EncodeRune", "writes into the slice it is given"},
	},
	"unicode/utf16": {
		{"AppendRune", "may write behind the slice it is given"},
	},
	"path/filepath": {
		{"Abs", "asks which directory the process runs in"},
		{"EvalSymlinks Glob Walk WalkDir", "reads the disk"},
	},
	"net/url": {
		{"JoinPath Parse ParseQuery ParseRequestURI", "reads a setting of the process, which the environment gives"},
	},
	"encoding/hex": {
		{"AppendDecode AppendEncode", "may write behind the slice it is given"},
		{"Decode Encode", "writes into the slice it is given"},
		{"Dumper NewDecoder NewEncoder", "holds a reader or a writer, which has methods of its own"},
	},
	"encoding/base32": {{"NewDecoder NewEncoder", "holds a reader or a writer, which has methods of its own"}},
	"encoding/base64": {{"NewDecoder NewEncoder", "holds a reader or a writer, which has methods of its own"}},
	"regexp":          {{"MatchReader", "reads what it is given to the end"}},
	"net": {
		{"Dial DialIP DialTCP DialTimeout DialUDP DialUnix FileConn FileListener FilePacketConn Listen ListenIP ListenMulticastUDP ListenPacket ListenTCP ListenUDP ListenUnix ListenUnixgram Pipe", "opens a connection"},
		{"InterfaceAddrs InterfaceByIndex InterfaceByName Interfaces", "asks the system for its interfaces"},
		{"LookupAddr LookupCNAME LookupHost LookupIP LookupMX LookupNS LookupPort LookupSRV LookupTXT ResolveIPAddr ResolveTCPAddr ResolveUDPAddr ResolveUnixAddr", "looks a name up"},
	},
	"math/big": {
		{"Jacobi ParseFloat", "takes a number that others may hold, or a base that may be none"},
	},
	"crypto/sha256": {{"New New224", "makes what is written to"}},
	"crypto/sha512": {{"New New384 New512_224 New512_256", "makes what is written to"}},
	"maps": {
		{"Collect Insert", "runs the iterator it is given, over a map in no order"},
		{"Copy", "writes into the map it is given"},
		{"DeleteFunc EqualFunc", "calls the function it is given"},
	},
	"slices": {
		{"BinarySearchFunc CompactFunc CompareFunc ContainsFunc DeleteFunc EqualFunc IndexFunc IsSortedFunc MaxFunc MinFunc SortFunc SortStableFunc", "calls the function it is given"},
		{"AppendSeq Collect Sorted SortedFunc SortedStableFunc", "runs the iterator it is given"},
		{"Compact Delete Insert Replace Reverse Sort", "writes into the slice it is given"},
		{"Grow", "hands on the slice it is given with room to write behind it"},
	},
	"errors": {
		{"As AsType Is Unwrap", "calls methods of the errors it is given"},
	},
	"time": {
		{"Now Since Until", "reads the clock"},
		{"After AfterFunc NewTicker NewTimer Sleep Tick", "waits, or starts what does"},
		{"LoadLocation LoadLocationFromTZData", "reads the zones of the system, or the clock for the one of now"},
		{"Parse ParseInLocation", "may look up a zone in that of the system, and so read it for good"},
	},
	"fmt": {
		{"Append Appendf Appendln", "may write behind the slice it is given"},
		{"FormatString Fprint Fprintf Fprintln Print Printf Println", "writes to what it is given, or out of the process"},
		{"Fscan Fscanf Fscanln Scan Scanf Scanln Sscan Sscanf Sscanln", "reads into what it is given"},
	},

	kindReplacer: {{"WriteString", "writes to what it is given"}},
	kindBase32: {
		{"AppendDecode AppendEncode", "may write behind the slice it is given"},
		{"Decode Encode", "writes into the slice it is given"},
	},
	kindBase64: {
		{"AppendDecode AppendEncode", "may write behind the slice it is given"},
		{"Decode Encode", "writes into the slice it is given"},
	},
	"net/netip.Addr":     {{"AppendBinary AppendText AppendTo", "may write behind the slice it is given"}, {"UnmarshalBinary UnmarshalText", "writes to the address itself"}},
	"net/netip.AddrPort": {{"AppendBinary AppendText AppendTo", "may write behind the slice it is given"}, {"UnmarshalBinary UnmarshalText", "writes to the address itself"}},
	"net/netip.Prefix":   {{"AppendBinary AppendText AppendTo", "may write behind the slice it is given"}, {"UnmarshalBinary UnmarshalText", "writes to the prefix itself"}},
	"time.Time": {
		{"AddDate Clock Date Day Format GobEncode GoString Hour ISOWeek IsDST MarshalBinary MarshalJSON MarshalText Minute Month Second String Weekday Year YearDay Zone ZoneBounds", "looks at the clock or the calendar in the time's zone, which may be that of the system"},
		{"AppendBinary AppendFormat AppendText", "may write behind the slice it is given"},
		{"GobDecode UnmarshalBinary UnmarshalJSON UnmarshalText", "writes to the time itself"},
	},
	kindZoned: {
		{"AppendBinary AppendFormat AppendText", "may write behind the slice it is given"},
		{"GobDecode UnmarshalBinary UnmarshalJSON UnmarshalText", "writes to the time itself"},
	},
}

// stdTypes imports packages of the standard library that this test is built with
// from their source.
func stdTypes(t *testing.T) func(importPath string) *types.Package {
	t.Helper()
	cgo := build.Default.CgoEnabled
	build.Default.CgoEnabled = false
	t.Cleanup(func() { build.Default.CgoEnabled = cgo })
	from := sources.ForCompiler(token.NewFileSet(), "source", nil)
	return func(importPath string) *types.Package {
		pkg, err := from.Import(importPath)
		if err != nil {
			t.Fatalf("%s: %v", importPath, err)
		}
		return pkg
	}
}

// Every function that a package of plainFuncs exports, and every method of the
// types of plainMethods, is a plain calculation or is left out for a reason: one
// that a new version of Go brings is on neither list, and has to be read.
func TestEveryFunctionOfThePlainPackagesIsReadOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("reads the source of the standard library")
	}
	std := stdTypes(t)
	check := func(of string, exported map[string]*types.Signature, plain map[string]plainCall) {
		left := map[string]string{}
		for _, group := range notPlain[of] {
			for name := range strings.FieldsSeq(group[0]) {
				if left[name] != "" {
					t.Errorf("%s: %s is left out twice", of, name)
				}
				left[name] = group[1]
			}
		}
		for _, name := range slices.Sorted(maps.Keys(exported)) {
			call, calculates := plain[name]
			switch {
			case calculates && left[name] != "":
				t.Errorf("%s: %s is a plain calculation, and is left out: it %s", of, name, left[name])
			case !calculates && left[name] == "":
				t.Errorf("%s: %s%s is new: read whether it is a plain calculation (plainFuncs, plainMethods), or say in notPlain why it is none", of, name, strings.TrimPrefix(exported[name].String(), "func"))
			case calculates:
				checkPlain(t, of+": "+name, exported[name], call)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(plain)) {
			if exported[name] == nil {
				t.Errorf("%s has no %s", of, name)
			}
		}
		for _, name := range slices.Sorted(maps.Keys(left)) {
			if exported[name] == nil {
				t.Errorf("%s has no %s to leave out", of, name)
			}
		}
	}
	for _, importPath := range slices.Sorted(maps.Keys(plainFuncs)) {
		exported, scope := map[string]*types.Signature{}, std(importPath).Scope()
		for _, name := range scope.Names() {
			if fn, ok := scope.Lookup(name).(*types.Func); ok && fn.Exported() {
				exported[name] = fn.Signature()
			}
		}
		check(importPath, exported, plainFuncs[importPath])
	}
	for _, kind := range slices.Sorted(maps.Keys(plainMethods)) {
		of := strings.TrimPrefix(kind, "*")
		if kind == kindZoned {
			of = "time.Time"
		}
		at := strings.LastIndexByte(of, '.')
		methods := types.NewMethodSet(types.NewPointer(std(of[:at]).Scope().Lookup(of[at+1:]).Type()))
		exported := map[string]*types.Signature{}
		for i := range methods.Len() {
			if method := methods.At(i).Obj().(*types.Func); method.Exported() {
				exported[method.Name()] = method.Signature()
			}
		}
		check(kind, exported, plainMethods[kind])
	}
	for of := range notPlain {
		if plainFuncs[of] == nil && plainMethods[of] == nil {
			t.Errorf("notPlain names %s, which the judgement knows nothing of", of)
		}
	}
}

// checkPlain checks what the tables say of one of them against its signature: it
// takes no function, no value whose methods it could call but to hold it (an error)
// or to print it (plainCall.shown), and gives what gives says.
func checkPlain(t *testing.T, name string, signature *types.Signature, call plainCall) {
	t.Helper()
	if at := signature.Recv(); at != nil {
		if _, pointer := at.Type().(*types.Pointer); pointer && !strings.Contains(name, "Encoding: ") && !strings.Contains(name, "Replacer: ") {
			t.Errorf("%s is called on a pointer, by which it may write", name)
		}
	}
	for i := range signature.Params().Len() {
		typ := signature.Params().At(i).Type()
		if of, ok := typ.(*types.Slice); ok && signature.Variadic() && i == signature.Params().Len()-1 {
			typ = of.Elem()
		}
		switch under := typ.Underlying().(type) {
		case *types.Signature, *types.Chan:
			t.Errorf("%s takes %s, which it may run", name, typ)
		case *types.Interface:
			if _, generic := typ.(*types.TypeParam); !generic && !call.shown && name != "errors: Join" {
				t.Errorf("%s takes %s, whose methods it may call", name, under)
			}
		case *types.Pointer:
			if named, ok := under.Elem().(*types.Named); !ok || named.Obj().Name() != "Location" && named.Obj().Name() != "RangeTable" {
				t.Errorf("%s takes %s, by which it may write", name, typ)
			}
		}
	}
	if zone := call.zone; zone > 0 && (zone > signature.Params().Len() || signature.Params().At(zone-1).Type().String() != "*time.Location") {
		t.Errorf("%s has no zone at %d", name, zone)
	}
	if call.gives == "" {
		return
	}
	if signature.Results().Len() != 1 {
		t.Errorf("%s gives %d values, not one of the kind %s", name, signature.Results().Len(), call.gives)
		return
	}
	want := map[string]string{kindZoned: "time.Time", kindZone: "*time.Location"}[call.gives]
	if want == "" {
		want = call.gives
	}
	if got := signature.Results().At(0).Type().String(); got != want {
		t.Errorf("%s gives a value of the type %s, not of the kind %s", name, got, call.gives)
	}
}

// The names of plainNames are constants of the kind that they say, or variables of
// the standard library whose type is the one of their kind.
func TestThePlainNamesAreWhatTheirKindSays(t *testing.T) {
	std := stdTypes(t)
	for importPath, names := range plainNames {
		for name, kind := range names {
			of := std(importPath).Scope().Lookup(name)
			if of == nil {
				t.Errorf("%s has no %s", importPath, name)
				continue
			}
			want := kind
			if kind == kindZone {
				want = "*time.Location"
			}
			_, constant := of.(*types.Const)
			if got := of.Type().String(); got != want && (kind != "rune" || got != "int32") {
				t.Errorf("%s.%s is of the type %s, not of the kind %s", importPath, name, got, kind)
			}
			if constant == strings.HasPrefix(kind, "*") {
				t.Errorf("%s.%s is %s", importPath, name, of)
			}
		}
	}
}
