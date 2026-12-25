// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"go/ast"
	"go/token"
	"strconv"
	"strings"
)

// The plain calculations of the standard library: the functions, and the methods
// of a few of its types, that a pure initialiser may call (pure.go). Each makes
// its value of its arguments alone. It writes nothing but memory that it makes
// itself, runs no code that it is handed, neither a function nor a method of a
// value of the workspace, and asks neither the clock, nor chance, nor the
// environment, nor the disk. So it gives an equal value whenever it runs and
// whatever has run before it, and nothing else can tell that it did.
//
// They are grouped by why that holds. A walk over what the toolchain exports in
// each of these packages names whatever is neither here nor among those that
// purestd_test.go leaves out, with why: a function that a new version of Go brings
// is unknown until somebody has read it.
//
// What a function keeps for itself does not count: a table that html, net/url or
// regexp fills in at its first use, the notes that crypto takes of an approved
// algorithm. No test can read it, and it is the same whoever comes first.

// plainCall is what the judgement knows of such a function or method.
type plainCall struct {
	// gives is the kind (kindOf) of the one value it returns, "" where that says
	// nothing or where it returns more than one.
	gives string
	// panics says when a call may panic. Such a call is pure only where its arguments
	// hang on no variable: it then panics in every process of a binary or in none
	// (judged.varies).
	panics panicRule
	// zone is which argument has to be a zone that the text shows (initScope.zone),
	// counted from 1: it looks up the time there, and time.Local asks the
	// environment and the disk at its first use, for good.
	zone int
	// local is set for one that gives a time in the zone of the system: it reads the
	// variable time.Local, which a program may set, and looks nothing up in it.
	local bool
	// shown is set for one that prints its arguments: each has to be of a kind whose
	// methods, if it has any, are plain calculations too (initScope.prints).
	shown bool
	// fresh is set where the slice it returns has no room behind it that anybody
	// else holds, so that append may write there (initScope.fresh).
	fresh bool
}

// plainGroup is some of them that the judgement knows the same of.
type plainGroup struct {
	names string
	plainCall
}

// The kinds that methods are listed for beside those that are written as the
// language writes the type (kindOf).
const (
	// kindZoned is a time.Time whose zone the text shows, UTC or one of
	// time.FixedZone. Every other one is of the kind time.Time: its methods that look
	// at the clock or the calendar may ask time.Local for the zone.
	kindZoned = "time.Time in a zone of its own"
	// kindZone is such a zone.
	kindZone = "*time.Location of its own"
	// kindBase32 and kindBase64 are pointers that are not nil: one of the encodings
	// of the package, or what a function of the package gives. What a variable or a
	// parameter of the type holds the text does not show.
	kindBase32 = "*encoding/base32.Encoding"
	kindBase64 = "*encoding/base64.Encoding"
	// kindReplacer is what strings.NewReplacer gives, called where it is made.
	kindReplacer = "*strings.Replacer"
	// kindUntyped is a constant that no type is given to: it prints as a value of a
	// predeclared type does.
	kindUntyped = "untyped"
)

// plainFuncs are the functions, by the import path of their package.
var plainFuncs = plainTable(map[string][]plainGroup{
	// Text of a number, a truth value or a text, and back. What a text does not hold
	// is an error that is returned. A base, or a size in bits, that no number has
	// panics.
	"strconv": {
		{"FormatBool Itoa Quote QuoteRune QuoteRuneToASCII QuoteRuneToGraphic QuoteToASCII QuoteToGraphic", plainCall{gives: "string"}},
		{"Atoi CanBackquote IsGraphic IsPrint ParseBool ParseComplex ParseFloat ParseInt ParseUint QuotedPrefix Unquote UnquoteChar", plainCall{}},
		{"FormatInt FormatUint", plainCall{gives: "string", panics: unlessBase}},
		{"FormatFloat FormatComplex", plainCall{gives: "string", panics: sometimes}},
	},
	// Text that is looked at, cut, joined or written anew. No argument is written
	// to: what they return is new, or a part of what they were given. The iterators
	// walk that text when somebody ranges over them. Repeat panics on a count below
	// zero and on a text too long, NewReplacer on an odd number of texts.
	"strings": {
		{"Clone Join Replace ReplaceAll Title ToLower ToLowerSpecial ToTitle ToTitleSpecial ToUpper ToUpperSpecial ToValidUTF8 Trim TrimLeft TrimPrefix TrimRight TrimSpace TrimSuffix", plainCall{gives: "string"}},
		{"Compare Contains ContainsAny ContainsRune Count Cut CutLast CutPrefix CutSuffix EqualFold HasPrefix HasSuffix Index IndexAny IndexByte IndexRune LastIndex LastIndexAny LastIndexByte", plainCall{}},
		{"Fields FieldsSeq Lines NewReader Split SplitAfter SplitAfterN SplitAfterSeq SplitN SplitSeq", plainCall{}},
		{"Repeat", plainCall{gives: "string", panics: unlessFew}},
		{"NewReplacer", plainCall{gives: kindReplacer, panics: unlessPairs}},
	},
	"bytes": {
		{"Clone Join Replace ReplaceAll Runes Title ToLower ToLowerSpecial ToTitle ToTitleSpecial ToUpper ToUpperSpecial ToValidUTF8", plainCall{fresh: true}},
		{"Compare Contains ContainsAny ContainsRune Count Cut CutLast CutPrefix CutSuffix Equal EqualFold HasPrefix HasSuffix Index IndexAny IndexByte IndexRune LastIndex LastIndexAny LastIndexByte", plainCall{}},
		{"Fields FieldsSeq Lines NewBuffer NewBufferString NewReader Split SplitAfter SplitAfterN SplitAfterSeq SplitN SplitSeq Trim TrimLeft TrimPrefix TrimRight TrimSpace TrimSuffix", plainCall{}},
		{"Repeat", plainCall{panics: unlessFew, fresh: true}},
	},
	// What a character is, and how it is written, by tables that nothing writes to.
	// A table that is nil panics.
	"unicode": {
		{"IsControl IsDigit IsGraphic IsLetter IsLower IsMark IsNumber IsPrint IsPunct IsSpace IsSymbol IsTitle IsUpper SimpleFold To ToLower ToTitle ToUpper", plainCall{}},
		{"In Is IsOneOf", plainCall{panics: sometimes}},
	},
	"unicode/utf8":  {{"DecodeLastRune DecodeLastRuneInString DecodeRune DecodeRuneInString FullRune FullRuneInString RuneCount RuneCountInString RuneLen RuneStart Valid ValidRune ValidString", plainCall{}}},
	"unicode/utf16": {{"Decode Encode", plainCall{fresh: true}}, {"DecodeRune EncodeRune IsSurrogate RuneLen", plainCall{}}},
	// Paths as text: none of these asks the disk whether there is such a file.
	"path": {
		{"Base Clean Dir Ext Join", plainCall{gives: "string"}},
		{"IsAbs Match Split", plainCall{}},
	},
	"path/filepath": {
		{"Base Clean Dir Ext FromSlash Join ToSlash VolumeName", plainCall{gives: "string"}},
		{"HasPrefix IsAbs IsLocal Localize Match Rel Split SplitList", plainCall{}},
	},
	// Text in the writing of another format, and back.
	"html": {{"EscapeString UnescapeString", plainCall{gives: "string"}}},
	"net/url": {
		{"PathEscape QueryEscape", plainCall{gives: "string"}},
		{"PathUnescape QueryUnescape User UserPassword", plainCall{}},
	},
	"encoding/hex": {
		{"Dump EncodeToString", plainCall{gives: "string"}},
		{"DecodeString DecodedLen EncodedLen", plainCall{}},
	},
	// An alphabet that is none panics.
	"encoding/base32": {{"NewEncoding", plainCall{gives: kindBase32, panics: sometimes}}},
	"encoding/base64": {{"NewEncoding", plainCall{gives: kindBase64, panics: sometimes}}},
	// Patterns: they are compiled, or matched against a text that is given.
	"regexp": {
		{"Compile CompilePOSIX Match MatchString", plainCall{}},
		{"QuoteMeta", plainCall{gives: "string"}},
		{"MustCompile MustCompilePOSIX", plainCall{panics: sometimes}},
	},
	// Addresses as text and as numbers: none of these looks a name up.
	"net": {
		{"CIDRMask IPv4 IPv4Mask ParseCIDR ParseIP ParseMAC SplitHostPort TCPAddrFromAddrPort UDPAddrFromAddrPort", plainCall{}},
		{"JoinHostPort", plainCall{gives: "string"}},
	},
	"net/netip": {
		{"AddrFrom16 AddrFrom4 IPv4Unspecified IPv6LinkLocalAllNodes IPv6LinkLocalAllRouters IPv6Loopback IPv6Unspecified", plainCall{gives: "net/netip.Addr"}},
		{"AddrPortFrom", plainCall{gives: "net/netip.AddrPort"}},
		{"PrefixFrom", plainCall{gives: "net/netip.Prefix"}},
		{"AddrFromSlice ParseAddr ParseAddrPort ParsePrefix", plainCall{}},
		{"MustParseAddr", plainCall{gives: "net/netip.Addr", panics: sometimes}},
		{"MustParseAddrPort", plainCall{gives: "net/netip.AddrPort", panics: sometimes}},
		{"MustParsePrefix", plainCall{gives: "net/netip.Prefix", panics: sometimes}},
	},
	// Numbers. A division by zero, and a number that the type does not hold, panic.
	"math": {{"Abs Acos Acosh Asin Asinh Atan Atan2 Atanh Cbrt Ceil Copysign Cos Cosh Dim Erf Erfc Erfcinv Erfinv Exp Exp2 Expm1 FMA Float32bits Float32frombits Float64bits Float64frombits Floor Frexp Gamma Hypot Ilogb Inf IsInf IsNaN J0 J1 Jn Ldexp Lgamma Log Log10 Log1p Log2 Logb Max Min Mod Modf NaN Nextafter Nextafter32 Pow Pow10 Remainder Round RoundToEven Signbit Sin Sincos Sinh Sqrt Tan Tanh Trunc Y0 Y1 Yn", plainCall{}}},
	"math/bits": {
		{"Add Add32 Add64 LeadingZeros LeadingZeros16 LeadingZeros32 LeadingZeros64 LeadingZeros8 Len Len16 Len32 Len64 Len8 Mul Mul32 Mul64 OnesCount OnesCount16 OnesCount32 OnesCount64 OnesCount8", plainCall{}},
		{"Reverse Reverse16 Reverse32 Reverse64 Reverse8 ReverseBytes ReverseBytes16 ReverseBytes32 ReverseBytes64 RotateLeft RotateLeft16 RotateLeft32 RotateLeft64 RotateLeft8 Sub Sub32 Sub64 TrailingZeros TrailingZeros16 TrailingZeros32 TrailingZeros64 TrailingZeros8", plainCall{}},
		{"Div Div32 Div64 Rem Rem32 Rem64", plainCall{panics: sometimes}},
	},
	"math/big": {{"NewInt", plainCall{}}, {"NewFloat NewRat", plainCall{panics: sometimes}}},
	// Digests of bytes that are given.
	"crypto/sha256": {{"Sum224 Sum256", plainCall{}}},
	"crypto/sha512": {{"Sum384 Sum512 Sum512_224 Sum512_256", plainCall{}}},
	// Values compared, copied or put together, of any type: an element is copied and
	// no method of it is called. Two values of an interface type panic where they
	// hold one that cannot be compared, and so do the greatest of none and a count
	// below zero. An iterator over a map walks it when somebody ranges over it.
	"cmp": {{"Compare Less Or", plainCall{}}},
	"maps": {
		{"All Clone Keys Values", plainCall{}},
		{"Equal", plainCall{panics: sometimes}},
	},
	"slices": {
		{"All Backward BinarySearch Compare IsSorted Values", plainCall{}},
		{"Clip Clone Concat", plainCall{fresh: true}},
		{"Contains Index", plainCall{panics: unlessConstant}},
		{"Chunk Equal Max Min", plainCall{panics: sometimes}},
		{"Repeat", plainCall{panics: sometimes, fresh: true}},
	},
	// An error that holds what it is given: a text, or other errors, whose text it
	// asks for when somebody asks for its own.
	"errors": {{"New Join", plainCall{}}},
	// One of the standard library's own (outside.go): it registers nothing before the
	// setting is read.
	"internal/godebug": {{"New", plainCall{}}},
	// Times of numbers that are given, not of the clock.
	"time": {
		{"Date", plainCall{gives: kindZoned, zone: 8}},
		{"FixedZone", plainCall{gives: kindZone}},
		{"ParseDuration", plainCall{}},
		{"Unix UnixMicro UnixMilli", plainCall{gives: "time.Time", local: true}},
	},
	// Text of values whose printing runs no code of the workspace.
	"fmt": {
		{"Sprint Sprintf Sprintln", plainCall{gives: "string", shown: true}},
		{"Errorf", plainCall{shown: true}},
	},
})

// plainMethods are the methods, by the kind of what they are called on (kindOf).
// Each is called on a copy, or on an encoding that nothing writes to.
var plainMethods = plainTable(map[string][]plainGroup{
	"time.Duration": {
		{"String", plainCall{gives: "string"}},
		{"Abs Round Truncate", plainCall{gives: "time.Duration"}},
		{"Hours Microseconds Milliseconds Minutes Nanoseconds Seconds", plainCall{}},
	},
	"time.Month":   {{"String", plainCall{gives: "string"}}},
	"time.Weekday": {{"String", plainCall{gives: "string"}}},
	"time.Time":    anyTime("time.Time"),
	kindZoned: append(anyTime(kindZoned),
		plainGroup{"AddDate", plainCall{gives: kindZoned}},
		plainGroup{"Format GoString String", plainCall{gives: "string"}},
		plainGroup{"Month", plainCall{gives: "time.Month"}},
		plainGroup{"Weekday", plainCall{gives: "time.Weekday"}},
		plainGroup{"Clock Date Day GobEncode Hour ISOWeek IsDST MarshalBinary MarshalJSON MarshalText Minute Second Year YearDay Zone ZoneBounds", plainCall{}},
	),
	"net/netip.Addr": {
		{"String StringExpanded Zone", plainCall{gives: "string"}},
		{"Next Prev Unmap WithZone", plainCall{gives: "net/netip.Addr"}},
		{"As16 AsSlice BitLen Compare Is4 Is4In6 Is6 IsGlobalUnicast IsInterfaceLocalMulticast IsLinkLocalMulticast IsLinkLocalUnicast IsLoopback IsMulticast IsPrivate IsUnspecified IsValid Less MarshalBinary MarshalText Prefix", plainCall{}},
		{"As4", plainCall{panics: sometimes}},
	},
	"net/netip.AddrPort": {
		{"String", plainCall{gives: "string"}},
		{"Addr", plainCall{gives: "net/netip.Addr"}},
		{"Compare IsValid MarshalBinary MarshalText Port", plainCall{}},
	},
	"net/netip.Prefix": {
		{"String", plainCall{gives: "string"}},
		{"Addr", plainCall{gives: "net/netip.Addr"}},
		{"Masked", plainCall{gives: "net/netip.Prefix"}},
		{"Bits Compare Contains IsSingleIP IsValid MarshalBinary MarshalText Overlaps", plainCall{}},
	},
	kindReplacer: {{"Replace", plainCall{gives: "string"}}},
	kindBase32:   encodings(kindBase32),
	kindBase64:   append(encodings(kindBase64), plainGroup{"Strict", plainCall{gives: kindBase64}}),
})

// anyTime are the methods of a time.Time that do not look at its zone.
func anyTime(kind string) []plainGroup {
	return []plainGroup{
		{"Add Round Truncate", plainCall{gives: kind}},
		{"Sub", plainCall{gives: "time.Duration"}},
		{"After Before Compare Equal IsZero Location Nanosecond Unix UnixMicro UnixMilli UnixNano", plainCall{}},
		{"UTC", plainCall{gives: kindZoned}},
		{"In", plainCall{gives: kindZoned, zone: 1}},
		{"Local", plainCall{gives: "time.Time", local: true}},
	}
}

// encodings are the methods that both packages of encodings have.
func encodings(kind string) []plainGroup {
	return []plainGroup{
		{"EncodeToString", plainCall{gives: "string"}},
		{"DecodeString DecodedLen EncodedLen", plainCall{}},
		{"WithPadding", plainCall{gives: kind, panics: sometimes}},
	}
}

// plainNames are names of the standard library that hold the same in every
// process, by the import path of their package, each with its kind: constants, and
// variables that nothing sets anew. The judgement reads the source of those
// packages for no other.
var plainNames = func() map[string]map[string]string {
	names := map[string]map[string]string{
		"time":            {"UTC": kindZone},
		"encoding/base32": {"HexEncoding": kindBase32, "StdEncoding": kindBase32, "NoPadding": "rune", "StdPadding": "rune"},
		"encoding/base64": {"RawStdEncoding": kindBase64, "RawURLEncoding": kindBase64, "StdEncoding": kindBase64, "URLEncoding": kindBase64, "NoPadding": "rune", "StdPadding": "rune"},
	}
	for kind, of := range map[string]string{
		"time.Duration": "Nanosecond Microsecond Millisecond Second Minute Hour",
		"time.Month":    "January February March April May June July August September October November December",
		"time.Weekday":  "Sunday Monday Tuesday Wednesday Thursday Friday Saturday",
	} {
		for name := range strings.FieldsSeq(of) {
			names["time"][name] = kind
		}
	}
	return names
}()

// plainTable makes one table of the groups.
func plainTable(groups map[string][]plainGroup) map[string]map[string]plainCall {
	table := map[string]map[string]plainCall{}
	for of, list := range groups {
		table[of] = map[string]plainCall{}
		for _, group := range list {
			for name := range strings.FieldsSeq(group.names) {
				table[of][name] = group.plainCall
			}
		}
	}
	return table
}

// panicRule says when a call of a plain calculation may panic (initScope.panics).
type panicRule int

const (
	// never, whatever it is given.
	never panicRule = iota
	// sometimes is for a call that panics for what one of its arguments is.
	sometimes
	// unlessPairs is for one that takes texts by twos.
	unlessPairs
	// unlessFew is for one whose second argument is how many times it writes the
	// first: only a small number that is written out shows that this is neither
	// below zero nor more than there is room for.
	unlessFew
	// unlessBase is for one whose second argument is the base of a number: only one
	// that is written out shows that there is such a base.
	unlessBase
	// unlessConstant is for one that compares the elements of the first with the
	// second: a constant can be compared with anything.
	unlessConstant
)

// panics reports whether a call may panic by rule.
func (sc initScope) panics(rule panicRule, call *ast.CallExpr) bool {
	args := call.Args
	switch {
	case rule == never:
		return false
	case rule == sometimes || call.Ellipsis.IsValid():
		return true
	case rule == unlessPairs:
		return len(args)%2 != 0
	case len(args) != 2:
		return true
	case rule == unlessConstant:
		return !sc.constant(args[1])
	}
	number, small := smallNumber(args[1])
	return !small || rule == unlessBase && (number < 2 || number > 36)
}

// smallNumber returns a number that is written out and has no more than 16 bits.
func smallNumber(e ast.Expr) (number uint64, ok bool) {
	literal, ok := ast.Unparen(e).(*ast.BasicLit)
	if !ok || literal.Kind != token.INT {
		return 0, false
	}
	number, err := strconv.ParseUint(literal.Value, 0, 16)
	return number, err == nil
}
