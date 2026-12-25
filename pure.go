// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"cmp"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
)

// A pure initialiser. The initialiser of a package-level variable runs in
// every process that links its package, before any test, so that one that
// changed reaches every test of every such binary where it may act beyond
// the value it makes: register itself somewhere, write another variable,
// start something. One that is pure can do none of that. It writes nothing but
// memory that it makes itself, and runs no code but what the judgement has read
// or knows: run earlier, later or in another order it makes an equal value of
// equal ones, and nothing else can tell that it ran. It is built only
// from literals, names (a constant, a variable or a function: reading one
// acts on nothing), the names of an imported package, the operators that
// cannot fail (and any other whose right operand is a constant), function
// literals (made, never called), methods of a type by its name, composite
// literals of such values whose keys cannot fail to hash, the address of one,
// conversions that cannot fail (a nil pointer of a declared type among
// them), and calls: of the plain calculations of the standard library
// (purestd.go) and of the language (builtin), of onceCalls with
// a function literal or a function of the workspace by its name, for the names
// of a type that pureTypeReads reads or of a function (functionName), and of a
// function of the workspace that does nothing but make such a value (below). So it
// can register nothing and change no state that a test reads elsewhere: what
// changed is the variable's value alone, which the tests read that executed a
// function that names it (the rule of changed declarations).
//
// A call may still panic: a pattern that does not compile, a count below zero.
// It is pure only where what it is given hangs on no variable (judged.varies). It
// then panics in every process of a binary or in none, and the cheapest test of
// each binary that links the package sees it (pickCheapest). What a variable
// holds is whatever the initialisers and init functions that ran before made of
// it, and one process of the binary may find another value there than the next. So
// may two others of an operator that can fail, a division or the comparison of
// two interfaces. A pure initialiser with nothing of that kind cannot fail at all:
// a blank assertion, var _ I = (*T)(nil), is checked by the compiler alone and
// picks no test.
//
// A function of the workspace is one that a package of the workspace
// declares once, in files that all parse: the initialiser's own package,
// whose functions it calls by their bare names, or a package its file
// imports, whose functions it calls through the import. It is no method,
// not generic, has one result without a name, and its body declares names, each
// made once by a := or a var or const declaration, and returns one expression
// (plainBody): it assigns to nothing, branches nowhere and loops over nothing. A
// call of such a function is pure where its arguments are and what the body
// evaluates is, judged by the rules above in the scope of the function's own file,
// each name that it declares for itself one that holds what it was given: the
// compiler of a pattern that the function is handed may fail where the call
// hands it a constant, and is not pure where it hands it a variable. A call of a
// parameter runs what nobody has read, and is not pure. A function the
// judgement is already within (a recursive one) is not pure, and neither is one
// more than pureDepth calls deep.
//
// Go makes the variables of a package in the order of their declaration, but each
// after those that its initialiser names, by itself or by the functions that it
// names. Another initialiser in the place of one may so have two others run the
// other way round, where one of these waits for it by a function that it names, and
// one may then act before the other has, or read a variable before the other has
// written it. In a package where that may be (inTurn), no initialiser is pure that
// makes its value of a variable of the package or hands on a function of it
// (startUse).
//
// The judgement is pureInit's, made of both versions of the variable, each
// with the functions of the workspace of its own tree: an old initialiser
// that was not pure may have registered something the recorded tests saw,
// so it keeps the rule of every binary that links the package. So does
// anything the judgement cannot tell: a call of anything else, a selector
// on a value, an index, a slice, a type assertion, a dereference, a
// receive, a key that may fail to hash, an append to a slice that others may hold,
// a conversion to a type the source of the package does not show to be one a
// conversion to cannot fail (an array type, a type declared as a pointer), a
// function of the workspace of any other shape; and every name of a package whose
// files do not parse. A variable whose initialiser did not change but names a
// declaration that did (FindUses) is judged in the tree under test alone: a function
// of the workspace it calls whose body changed is a changed function, which reaches
// every test whose record holds it.
//
// Every test of a binary whose initialiser calls a function of the
// workspace executes it as the binary starts, and so says each record made
// since the call came. A record from before it does not, and a recording
// that carries tests would carry it on: a later change that has the
// function act would not reach the test. So no call of a function of the
// workspace is pure for the plan of such a recording (Input.Carries), and
// the landing that brings the call has every test of those binaries
// recorded.
//
// A read of a protobuf descriptor is pure too (descriptorRead): a chain of
// methods of descriptorReads, each called with constant arguments, on a
// descriptor of the package google.golang.org/protobuf/reflect/protoreflect
// that the text shows to be one. That is a variable of a workspace package
// the file imports, declared with the type protoreflect.FileDescriptor and
// set by a function of its file, the shape of the File_<name>_proto that
// protoc-gen-go generates: the generated init function sets it before any
// package that imports it initialises a variable. Or it is a variable of
// the package, or of a workspace package the file imports, whose own
// initialiser is such a read, judged in the scope of its own file and
// followed pureDepth variables deep; or one of the package that is
// declared with a type of descriptorReads and has no initialiser, which
// holds nil while the package's initialisers run. A descriptor is a
// description of the .proto file the compiler made into the binary: its
// methods read it, register nothing and write no state that a test reads
// (the descriptor builds its lists lazily, once, inside itself), so the
// read is the variable's value alone, as Services().ByName("GreeterService")
// or Methods().ByName("SayHello") of an RPC's declaration. A lookup by a
// name or a number that the descriptor does not hold returns nil, and a
// method called on that nil panics, as Get of an index out of range does:
// alike in every test of a binary, as the arguments are constants, so such
// a read may fail and is probed (pickCheapest) as regexp.MustCompile is.
// Anything else, a method descriptorReads does not list (Options,
// ParentFile), an argument that is no constant, a root the text does not
// show to be a descriptor, is not known, and keeps the reason of a call of
// anything else.
//
// Where the tree does not hold the generated code, the proto file it is made
// from answers for that variable, and a changed read may reach more tests
// than those that read it (protoinit.go).

// onceCalls are the functions of the standard library's package sync that
// return a function which runs another at its first call. Given a function
// literal, or a function of the workspace by its name (runsLater), a pure
// initialiser may call one: it makes the function it returns and runs nothing of
// the other, which the tests execute that call the variable (VarsFunc, for a
// literal). Another argument is not judged: a call that returns the function runs
// at start, a method's value reads what it is a method of, and what a variable
// holds the text does not show. Nor is a call of the variable: that runs the
// function, at start where another initialiser makes it. A declared function counts
// only where another in its place has no two variables of the package act the other
// way round (inTurn).
var onceCalls = map[string]bool{"OnceFunc": true, "OnceValue": true, "OnceValues": true}

// pureTypeReads are the methods of the reflect.Type that the standard
// library's reflect.TypeFor[T]() returns, T a type, that a pure
// initialiser may call on it: TypeFor takes no argument and makes the Type
// of T from what the compiler and the linker built, and PkgPath, Name and
// String read its names from it, take no argument, write no state and
// cannot fail, whatever the kind of T. No other method is listed: Elem,
// Key, Len, Field, In and Out panic for a type of another kind, and the
// others go beyond the type's names.
var pureTypeReads = map[string]bool{"PkgPath": true, "Name": true, "String": true}

// protoreflectPath is the import path of the package of protobuf's
// descriptors, which lies outside the workspace and is known by its path.
const protoreflectPath = "google.golang.org/protobuf/reflect/protoreflect"

// descriptorStep is a method of a descriptor or of a list of them that a
// pure initialiser may call (descriptorReads): the type of protoreflect it
// returns ("" for a name or a length, which no method of the list reads
// further), how many constant arguments it takes, whether what it returns
// may be nil (a lookup of a name or a number the list does not hold) and
// whether it may panic itself (Get of an index out of range).
type descriptorStep struct {
	to       string
	args     int
	mayBeNil bool
	panics   bool
}

// descriptorReads are the methods of protoreflect's descriptors and of
// their lists that a pure initialiser may call, by the type that declares
// them: each reads the immutable description of a .proto file, takes no
// function and writes nothing a test reads. ExtensionDescriptor is an alias
// of FieldDescriptor. No other method is listed: Options returns a message
// of the descriptor's options, ParentFile and Parent climb out of what the
// chain looked up, and the others take or return what no constant pins.
var descriptorReads = descriptorTable(map[string]map[string]string{
	"FileDescriptor":      {"Services": "ServiceDescriptors", "Messages": "MessageDescriptors", "Enums": "EnumDescriptors", "Extensions": "ExtensionDescriptors"},
	"ServiceDescriptor":   {"Methods": "MethodDescriptors"},
	"MethodDescriptor":    {"Input": "MessageDescriptor", "Output": "MessageDescriptor"},
	"MessageDescriptor":   {"Fields": "FieldDescriptors", "Oneofs": "OneofDescriptors", "Messages": "MessageDescriptors", "Enums": "EnumDescriptors"},
	"EnumDescriptor":      {"Values": "EnumValueDescriptors"},
	"FieldDescriptor":     {},
	"OneofDescriptor":     {},
	"EnumValueDescriptor": {},
})

// descriptorTable makes descriptorReads of the methods of each descriptor
// that return another without an argument: every descriptor has its Name
// and FullName besides, and its list (the descriptor's type with an s,
// ExtensionDescriptors for FieldDescriptor's extensions) Len, Get and
// ByName, and those of fields and enum values ByNumber.
func descriptorTable(descriptors map[string]map[string]string) map[string]map[string]descriptorStep {
	reads := map[string]map[string]descriptorStep{}
	lookups := map[string]descriptorStep{
		"Len":    {},
		"Get":    {args: 1, panics: true},
		"ByName": {args: 1, mayBeNil: true},
	}
	for kind, methods := range descriptors {
		steps := map[string]descriptorStep{"Name": {}, "FullName": {}}
		for method, to := range methods {
			steps[method] = descriptorStep{to: to}
		}
		reads[kind] = steps
		list := map[string]descriptorStep{}
		for method, step := range lookups {
			if method != "Len" {
				step.to = kind
			}
			list[method] = step
		}
		if kind == "FieldDescriptor" || kind == "EnumValueDescriptor" {
			list["ByNumber"] = descriptorStep{to: kind, args: 1, mayBeNil: true}
		}
		reads[kind+"s"] = list
	}
	extensions := map[string]descriptorStep{}
	for method, step := range lookups {
		if method != "Len" {
			step.to = "FieldDescriptor"
		}
		extensions[method] = step
	}
	reads["ExtensionDescriptors"] = extensions
	return reads
}

// descriptorConstants are the types of protoreflect a constant argument of
// a lookup may be converted to: names and numbers, of a predeclared string
// or integer type each, so that the conversion of a constant is one.
var descriptorConstants = map[string]bool{"Name": true, "FullName": true, "FieldNumber": true, "EnumNumber": true}

// pureDepth is how many calls of functions of the workspace deep, one
// within the result of another, the judgement follows; a call deeper is
// not known. A read of a descriptor follows as many variables, one whose
// initialiser reads another, and so does what the kind of a value stands on
// (kindOf).
const pureDepth = 8

// pureFunc is a function of the workspace that a pure initialiser may call
// (workspaceCall): its declaration, the scope of its file, and its
// package's directory and its name, by which the judgement knows it is
// within it already.
type pureFunc struct {
	decl  *ast.FuncDecl
	scope initScope
	key   string
}

// pureVar is a variable of the workspace, or a constant, whose value or kind
// the judgement may stand on (descriptorRead, kindOf): its declaration, the
// scope of its file, and its package's directory and its name, by which the
// judgement knows it follows it already.
type pureVar struct {
	packageVar
	scope initScope
	key   string
}

// judged is what the judgement says of an expression, and of what a name holds.
type judged struct {
	// why says what keeps the expression from being pure, "" where nothing does;
	// the rest then says nothing.
	why string
	// fails is set where it may panic: in every process of a binary or in none.
	fails bool
	// varies is set where its value hangs on what a variable holds as it runs, own
	// where it names something of the package whose initialiser is judged that Go
	// orders the variables by: a variable, a function or a function literal.
	varies, own bool
	// local is set where it hangs on time.Local, and other is the variable of
	// another package that a function it calls reads, "" for none.
	local bool
	other string
}

// and is what the judgement says of two expressions that are both evaluated.
func (j judged) and(k judged) judged {
	switch {
	case j.why != "":
		return j
	case k.why != "":
		return k
	}
	return judged{fails: j.fails || k.fails, varies: j.varies || k.varies, own: j.own || k.own, local: j.local || k.local, other: cmp.Or(j.other, k.other)}
}

// held is what a parameter, or a variable or a constant that a function declares
// for itself, holds in a call of the function that is judged (workspaceCall).
type held struct {
	judged
	kind            string
	constant, fresh bool
}

// startUse is what an initialiser does with variables and functions but hand them
// on as they are.
type startUse struct {
	// named says how it counts on something of its own package that Go orders the
	// variables by, "" where it does not: another initialiser in its place may then
	// have two others run the other way round (inTurn).
	named string
	// reads is set where it makes its value of what a variable holds as it runs: it
	// can tell whether another has written that before it.
	reads bool
}

// computes notes that the initialiser makes its value of j.
func (sc initScope) computes(j judged) judged {
	if sc.uses != nil && j.why == "" {
		sc.uses.reads = sc.uses.reads || j.varies || j.local
		if j.own {
			sc.uses.named = cmp.Or(sc.uses.named, "it makes its value of what its own package holds")
		}
	}
	return j
}

// handsOn notes that the initialiser counts on a function of its own package that
// runs later.
func (sc initScope) handsOn() {
	if sc.uses != nil {
		sc.uses.named = cmp.Or(sc.uses.named, "it hands on a function that runs later")
	}
}

// pureInit judges the initialisers of a variable specification: why is ""
// when they are pure, else what keeps one from being so; fails is set when
// a pure one may still panic when the process starts.
func pureInit(spec *ast.ValueSpec, scope initScope) (why string, fails bool) {
	all, uses := judgeInit(spec, scope)
	if all.why == "" && uses.named != "" && scope.types.inTurn != nil {
		var names []string
		for _, name := range spec.Names {
			names = append(names, name.Name)
		}
		if scope.types.inTurn(names) {
			return uses.named + ", and what that names may decide which variable of the package acts first", false
		}
	}
	return all.why, all.fails
}

// judgeInit is pureInit but for the order in which the package makes its variables,
// which stays as it is where the initialiser does.
func judgeInit(spec *ast.ValueSpec, scope initScope) (judged, startUse) {
	uses := startUse{}
	scope.uses = &uses
	all := judged{}
	for _, value := range spec.Values {
		all = all.and(scope.pure(value, nil))
	}
	if all.why != "" && scope.types != nil && scope.types.declares != nil && scope.types.declares("") {
		// declaredIn's empty name: a file of the package does not
		// parse, and may declare any name.
		all = judged{why: "a file of its package does not parse, so what its names are cannot be told"}
	}
	return all, uses
}

// pure is pureInit for one expression. elided is the type a composite
// literal without one takes from the literal around it; nil where there is
// none.
func (sc initScope) pure(e ast.Expr, elided ast.Expr) judged {
	switch x := e.(type) {
	case *ast.BasicLit:
		return judged{}
	case *ast.FuncLit:
		if len(sc.calls) > 0 {
			sc.handsOn()
		}
		return judged{own: true}
	case *ast.Ident:
		return sc.pureName(x)
	case *ast.SelectorExpr:
		if name, ok := x.X.(*ast.Ident); ok && sc.packageName(name.Name) {
			return sc.pureName(x)
		}
		if sc.methodOfType(x) {
			sc.handsOn()
			return judged{own: true}
		}
		return judged{why: "it selects " + types.ExprString(x) + " on a value"}
	case *ast.ParenExpr:
		return sc.pure(x.X, nil)
	case *ast.UnaryExpr:
		if x.Op == token.ARROW {
			return judged{why: "it receives from a channel"}
		}
		if inertUnary[x.Op] {
			return sc.pure(x.X, nil)
		}
	case *ast.BinaryExpr:
		return sc.pureOperator(x)
	case *ast.CompositeLit:
		return sc.pureLiteral(x, elided)
	case *ast.CallExpr:
		return sc.pureCall(x)
	}
	return judged{why: "it evaluates " + types.ExprString(e) + ", which may fail or act at run time"}
}

// pureOperator judges a binary operator. A division, a remainder, a shift and a
// comparison can fail for what an operand holds: a divisor that is zero, a shift
// by less than zero, two values of an interface type that cannot be compared.
// None does where the right one is a constant, for the compiler refuses such a
// divisor and such a shift, and a constant can be compared with anything. Two
// others fail in every process or in none where neither hangs on a variable.
//
// && and || evaluate the right one only by what the left one is: where that hangs on
// a variable, one process may come to what fails there and the next one not.
func (sc initScope) pureOperator(x *ast.BinaryExpr) judged {
	left, right := sc.pure(x.X, nil), sc.pure(x.Y, nil)
	both, varies := left.and(right), left.varies || left.local
	switch {
	case both.why != "":
		return both
	case inertBinary[x.Op] && !(varies && right.fails && (x.Op == token.LAND || x.Op == token.LOR)):
		return both
	case !inertBinary[x.Op] && (sc.constant(x.Y) || sc.isNil(x.Y)):
		return sc.computes(both)
	case varies || right.varies || right.local:
		return judged{why: "it evaluates " + types.ExprString(x) + ", which may fail or act at run time"}
	}
	both.fails = true
	return sc.computes(both)
}

// pureLiteral: a composite literal is pure when its elements are, and each
// key cannot fail to hash (pureKey). The key of a field is no value: a literal
// with one key that is no name of the package, of the language or of a dot import
// is one of a struct, whatever its type is called.
func (sc initScope) pureLiteral(lit *ast.CompositeLit, elided ast.Expr) judged {
	typ := lit.Type
	if typ == nil {
		typ = elided
	}
	keys, elem := sc.literalKeys(typ)
	told := keys != keysUnknown
	if !told && slices.ContainsFunc(lit.Elts, func(element ast.Expr) bool {
		pair, ok := element.(*ast.KeyValueExpr)
		return ok && sc.namesField(pair.Key)
	}) {
		keys = keysFields
	}
	all := judged{}
	for _, element := range lit.Elts {
		value := element
		if pair, ok := element.(*ast.KeyValueExpr); ok {
			if all = all.and(sc.pureKey(pair.Key, keys)); all.why != "" {
				return all
			}
			value = pair.Value
		}
		if all = all.and(sc.pure(value, elem)); all.why != "" {
			return all
		}
	}
	if !told {
		sc.computes(all)
	}
	return all
}

// namesField reports whether a key of a composite literal can only be the name of
// a field: in a file that compiles, a name that nothing in its scope declares.
func (sc initScope) namesField(key ast.Expr) bool {
	name, ok := key.(*ast.Ident)
	return ok && sc.packageName(name.Name) && !slices.ContainsFunc(sc.imports, func(spec *ast.ImportSpec) bool { return spec.Name != nil && spec.Name.Name == name.Name })
}

// pureKey judges a key of a composite literal, read as keys says (literalKeys): the
// name of a field, an index or a key of a predeclared type, both pure, and, where
// the type of the keys is not known, a pure one that always hashes, as a constant
// does and a value of one of the kinds there are (kindOf).
func (sc initScope) pureKey(key ast.Expr, keys int) judged {
	if _, name := key.(*ast.Ident); name && keys == keysFields {
		return judged{}
	}
	j := sc.pure(key, nil)
	if j.why == "" && keys == keysUnknown && !sc.constant(key) && sc.kindOf(key) == "" && !sc.outerConstant(key) {
		return judged{why: "a key of its literal, " + types.ExprString(key) + ", may fail to hash"}
	}
	return j
}

// pureName judges a name that is read, bare or through an import's name: reading
// any acts on nothing. What a variable holds then is what the initialisers and the
// init functions that have run made of it, and a name that is not known to be
// anything else counts as one. Within a function of the workspace it counts as
// read there, for the value the function makes of it (computes).
func (sc initScope) pureName(e ast.Expr) judged {
	name, bare := e.(*ast.Ident)
	if bare {
		if of, ok := sc.params[name.Name]; ok {
			return of.judged
		}
		if sc.types != nil && types.Universe.Lookup(name.Name) != nil && !sc.types.declares(name.Name) {
			return judged{}
		}
	}
	if pkg, fn := sc.imported(e); pkg != "" {
		if _, known := plainFuncs[sc.stdImport(pkg)][fn]; known {
			return judged{}
		}
	}
	if sc.constant(e) || sc.plainName(e) != "" || sc.apart && sc.outerFixed(e) {
		return judged{}
	}
	inner, own := len(sc.calls) > 0, bare && sc.foreign == ""
	if _, isFunc := sc.workspaceFunc(e); isFunc {
		if inner && own {
			sc.handsOn()
		}
		return judged{own: own}
	}
	j := judged{varies: true, own: own}
	if !inner {
		return j
	}
	if !own {
		if j.other = types.ExprString(e); bare {
			j.other = sc.foreign + "." + j.other
		}
	}
	return sc.computes(j)
}

// pureCall judges a call: a conversion that cannot fail, a plain calculation of the
// standard library (plainFuncs, plainMethods) or of the language (builtin), one of
// onceCalls with a function that is there without a call (runsLater), a name that a
// type or a function has (typeRead, functionName), a read of a descriptor, or a
// call of a function of the workspace (workspaceCall).
func (sc initScope) pureCall(call *ast.CallExpr) judged {
	if sc.conversions.runsNothing(call) || sc.nilPointer(call) {
		return judged{}
	}
	one := len(call.Args) == 1 && !call.Ellipsis.IsValid()
	if one && sc.convertible(call.Fun) {
		return sc.computes(sc.pure(call.Args[0], nil))
	}
	if sc.typeRead(call) {
		return judged{}
	}
	if _, _, fails, ok := sc.descriptorRead(call, nil); ok {
		return judged{fails: fails, varies: true, own: true}
	}
	if sc.functionName(call) {
		sc.handsOn()
		return judged{own: true}
	}
	if j, ok := sc.builtin(call); ok {
		return j
	}
	if pkg, fn := sc.imported(call.Fun); pkg != "" {
		of := sc.stdImport(pkg)
		if plain, known := plainFuncs[of][fn]; known {
			return sc.plain(call, nil, plain)
		}
		if one && onceCalls[fn] && of == "sync" && sc.runsLater(call.Args[0]) {
			return judged{own: true}
		}
	}
	if on, plain, ok := sc.plainMethod(call.Fun); ok {
		return sc.plain(call, on, plain)
	}
	if fn, ok := sc.workspaceFunc(call.Fun); ok && !sc.types.uncalled {
		return sc.workspaceCall(call, fn)
	}
	if one && sc.outerConvertible(call.Fun) {
		return sc.computes(sc.pure(call.Args[0], nil))
	}
	return judged{why: "it calls " + types.ExprString(call.Fun) + ", which is not known to act on its arguments alone"}
}

// plain judges a call of a plain calculation of the standard library, on what a
// method of it is called on, nil for a function. It is pure where all it is given
// is. One that may panic for what it is given takes nothing that hangs on a
// variable, which another process of the binary may find with another value.
func (sc initScope) plain(call *ast.CallExpr, on ast.Expr, plain plainCall) judged {
	name := types.ExprString(call.Fun)
	refused := func(arg ast.Expr, why string) judged {
		return judged{why: "it calls " + name + " with " + types.ExprString(arg) + ", " + why}
	}
	all, given := judged{}, call.Args
	if on != nil {
		given = append([]ast.Expr{on}, given...)
	}
	panics := sc.panics(plain.panics, call)
	for _, arg := range given {
		j := sc.pure(arg, nil)
		switch {
		case j.why != "":
			return j
		case panics && (j.varies || j.local):
			return refused(arg, "which is no constant")
		}
		all = all.and(j)
	}
	if plain.zone > 0 && (len(call.Args) != plain.zone || !sc.zone(call.Args[plain.zone-1])) {
		return refused(given[len(given)-1], "which is no zone that the text shows")
	}
	if plain.shown {
		if call.Ellipsis.IsValid() {
			return refused(call.Args[len(call.Args)-1], "and what these are the text does not show")
		}
		for _, arg := range call.Args {
			if !sc.prints(arg) {
				return refused(arg, "which may run code of its own to print")
			}
		}
	}
	all.fails = all.fails || panics
	all.local = plain.local || all.local && plain.gives != kindZoned
	return sc.computes(all)
}

// builtin judges a call of a function of the language: len, cap, min, max and those
// of complex numbers make their value of their arguments; new and make give new
// memory; append may write behind the slice it is given, and so takes one that
// nobody else holds (fresh). ok is false for any other call, and for one of a name
// that the package or the function declares anew.
func (sc initScope) builtin(call *ast.CallExpr) (j judged, ok bool) {
	name, bare := call.Fun.(*ast.Ident)
	if !bare || sc.types == nil || sc.isLocal(name.Name) || sc.types.declares(name.Name) || len(call.Args) == 0 {
		return judged{}, false
	}
	if _, is := types.Universe.Lookup(name.Name).(*types.Builtin); !is {
		return judged{}, false
	}
	given, fails := call.Args, false
	switch name.Name {
	case "cap", "complex", "imag", "len", "max", "min", "real":
	case "append":
		if !sc.fresh(call.Args[0]) {
			return judged{why: "it calls append with " + types.ExprString(call.Args[0]) + ", and may write behind it, where others may look"}, true
		}
	case "new":
		if isTypeText(call.Args[0]) || sc.typeName(call.Args[0]) || sc.typeKind(call.Args[0]) != "" {
			return judged{}, true
		}
	case "make":
		given = call.Args[1:]
		if fails = !sc.fit(given); fails {
			for _, size := range given {
				if j := sc.pure(size, nil); j.why == "" && (j.varies || j.local) {
					return judged{why: "it calls make with " + types.ExprString(size) + ", which is no constant"}, true
				}
			}
		}
	default:
		return judged{}, false
	}
	all := judged{fails: fails}
	for _, arg := range given {
		all = all.and(sc.pure(arg, nil))
	}
	return sc.computes(all), true
}

// fit reports whether make surely takes these sizes: a small number that is written
// out, or the length of something that is there; and where there are two, a length of
// zero, or two such numbers, of which the compiler sees the first to be no more than
// the second.
func (sc initScope) fit(sizes []ast.Expr) bool {
	small := 0
	for _, size := range sizes {
		if _, written := smallNumber(size); written {
			small++
			continue
		}
		call, ok := ast.Unparen(size).(*ast.CallExpr)
		if !ok {
			return false
		}
		name, ok := call.Fun.(*ast.Ident)
		if !ok || name.Name != "len" && name.Name != "cap" || sc.isLocal(name.Name) || sc.types.declares(name.Name) {
			return false
		}
	}
	if len(sizes) < 2 || small == len(sizes) {
		return true
	}
	length, written := smallNumber(sizes[0])
	return written && length == 0
}

// isTypeText reports whether an expression is a type by what it is written as.
func isTypeText(e ast.Expr) bool {
	switch ast.Unparen(e).(type) {
	case *ast.ArrayType, *ast.ChanType, *ast.FuncType, *ast.InterfaceType, *ast.MapType, *ast.StructType:
		return true
	}
	return false
}

// fresh reports whether what an expression makes a slice of is in no other hands,
// so that append may write behind it: nil, a slice that the expression makes
// itself, one that a function declared for itself so, and what append and the
// calls that plainCall.fresh marks return.
func (sc initScope) fresh(e ast.Expr) bool {
	switch x := ast.Unparen(e).(type) {
	case *ast.Ident:
		return sc.isNil(x) || sc.params[x.Name].fresh
	case *ast.CompositeLit:
		return true
	case *ast.CallExpr:
		if pkg, fn := sc.imported(x.Fun); pkg != "" {
			return plainFuncs[sc.stdImport(pkg)][fn].fresh
		}
		if name, ok := x.Fun.(*ast.Ident); ok && len(x.Args) > 0 && sc.types != nil && !sc.isLocal(name.Name) && !sc.types.declares(name.Name) {
			switch name.Name {
			case "make":
				return true
			case "append":
				return sc.fresh(x.Args[0])
			}
		}
		// A conversion hands on the slice that it is given, but it copies a text.
		if len(x.Args) != 1 || !sc.convertible(x.Fun) {
			return false
		}
		kind := sc.kindOf(x.Args[0])
		return sc.fresh(x.Args[0]) || kind == "string" || kind == kindUntyped
	}
	return false
}

// runsLater reports whether an argument of one of onceCalls is a function that is
// there without a call: a function literal, or a declared one by its name.
func (sc initScope) runsLater(arg ast.Expr) bool {
	arg = ast.Unparen(arg)
	_, literal := arg.(*ast.FuncLit)
	_, named := sc.workspaceFunc(arg)
	if named {
		sc.handsOn()
	}
	return literal || named
}

// imported returns, for a name of an imported package, that of the import and its
// own; "" for anything else.
func (sc initScope) imported(e ast.Expr) (pkg, name string) {
	if x, ok := e.(*ast.SelectorExpr); ok {
		if q, ok := x.X.(*ast.Ident); ok && sc.packageName(q.Name) {
			return q.Name, x.Sel.Name
		}
	}
	return "", ""
}

// workspaceFunc returns the function of the workspace that e names: one that the
// package declares, by its bare name, or one that a workspace package that the file
// imports declares, through the import.
func (sc initScope) workspaceFunc(e ast.Expr) (fn pureFunc, ok bool) {
	if sc.types == nil {
		return fn, false
	}
	if name, bare := e.(*ast.Ident); bare && !sc.isLocal(name.Name) && sc.types.funcs != nil {
		return sc.types.funcs(name.Name)
	}
	if pkg, name := sc.imported(e); pkg != "" && sc.importOf(pkg) != "" && sc.types.importedFuncs != nil {
		return sc.types.importedFuncs(sc.importOf(pkg), name)
	}
	return fn, false
}

// workspaceCall judges a call of a function of the workspace. Its arguments are
// judged where the call stands, and what the function does in the scope of its own
// file, each parameter a name for what the call hands it: what the function does
// with that, the call does with the arguments. A function of another shape
// (plainBody), a call that does not fit it, a function the judgement is within
// already and one more than pureDepth calls deep are not pure, and none is for a
// plan that carries tests (Input.Carries).
func (sc initScope) workspaceCall(call *ast.CallExpr, fn pureFunc) judged {
	name := types.ExprString(call.Fun)
	if sc.types.carries {
		return judged{why: "it calls " + name + ", which every test of the binary executes from now on: a record carried to the next map would not say so"}
	}
	body, ok := readPlainBody(fn.decl)
	one := len(body.params) - 1
	fits := len(call.Args) == len(body.params) || body.variadic && !call.Ellipsis.IsValid() && len(call.Args) >= one
	if !ok || !fits || call.Ellipsis.IsValid() && !body.variadic || len(sc.calls) >= pureDepth {
		return judged{why: "it calls " + name + ", which is not known to act on its arguments alone"}
	}
	if slices.Contains(sc.calls, fn.key) {
		return judged{why: "it calls " + name + ", which is recursive"}
	}
	all, within := judged{}, fn.scope
	within.params = map[string]held{}
	for i, param := range body.params {
		rest := body.variadic && i == one
		var given []ast.Expr
		switch {
		case !rest || call.Ellipsis.IsValid():
			given = call.Args[i : i+1]
		default:
			given = call.Args[one:]
		}
		of := held{fresh: rest && !call.Ellipsis.IsValid()}
		for _, arg := range given {
			of.judged = of.and(sc.pure(arg, nil))
		}
		if of.why != "" {
			return of.judged
		}
		if !rest {
			of.kind = fn.scope.typeKind(param.typ)
			if of.kind == "time.Time" && sc.kindOf(given[0]) == kindZoned {
				of.kind = kindZoned
			}
		}
		if _, isFunc := ast.Unparen(param.typ).(*ast.FuncType); isFunc && of.own {
			sc.handsOn()
		}
		all = all.and(of.judged)
		of.fails = false
		within.params[param.name] = of
	}
	within.calls, within.foreign, within.uses, within.apart = append(slices.Clip(sc.calls), fn.key), sc.foreign, sc.uses, sc.apart
	if pkg, _ := sc.imported(call.Fun); pkg != "" {
		within.foreign = pkg
	}
	made := within.body(body)
	if made.why != "" {
		return judged{why: "it calls " + name + ", whose result is not pure: " + made.why}
	}
	return all.and(made)
}

// body judges what a function of the workspace does, in the scope of a call of it:
// what it declares for itself, one name after the other, and what it returns.
func (sc initScope) body(of plainBody) judged {
	all := judged{}
	for _, let := range of.lets {
		var values []held
		for _, value := range let.values {
			j := sc.pure(value, nil)
			if j.why != "" {
				return j
			}
			all = all.and(j)
			j.fails = false
			values = append(values, held{judged: j, kind: sc.kindOf(value), fresh: sc.fresh(value), constant: let.constant})
		}
		for i, name := range let.names {
			of := held{}
			switch {
			case len(values) == len(let.names):
				of = values[i]
			case len(values) > 0:
				of = held{judged: values[0].judged}
			}
			if let.typ != nil {
				of.kind = sc.typeKind(let.typ)
			}
			sc.params[name] = of
		}
	}
	return all.and(sc.pure(of.result, nil))
}

// plainBody is a function of the workspace of the shape that a call of it is
// judged by: names that it declares for itself, each once made as it is, and one
// return statement of one expression.
type plainBody struct {
	params   []plainParam
	variadic bool
	lets     []plainLet
	result   ast.Expr
}

// plainParam is a parameter: "_" for one without a name.
type plainParam struct {
	name string
	typ  ast.Expr
}

// plainLet is a declaration within a function: of variables, or of constants. typ
// is nil where it writes none, and values are none where the variables hold the
// zero value of it.
type plainLet struct {
	names    []string
	typ      ast.Expr
	values   []ast.Expr
	constant bool
}

// readPlainBody reads a function of the workspace so; ok is false for one of
// another shape: a method, a generic function, one without exactly one result or
// with a named one, and one that does anything but declare names, and return, such
// as to assign to one, to branch or to loop.
func readPlainBody(fn *ast.FuncDecl) (body plainBody, ok bool) {
	t := fn.Type
	if fn.Recv != nil || t.TypeParams != nil || fn.Body == nil || len(fn.Body.List) == 0 || t.Results == nil || len(t.Results.List) != 1 || len(t.Results.List[0].Names) != 0 {
		return plainBody{}, false
	}
	for _, field := range t.Params.List {
		typ := field.Type
		if rest, ok := typ.(*ast.Ellipsis); ok {
			typ, body.variadic = rest.Elt, true
		}
		if len(field.Names) == 0 {
			body.params = append(body.params, plainParam{"_", typ})
		}
		for _, param := range field.Names {
			body.params = append(body.params, plainParam{param.Name, typ})
		}
	}
	last := len(fn.Body.List) - 1
	for _, stmt := range fn.Body.List[:last] {
		lets, ok := readLets(stmt)
		if !ok {
			return plainBody{}, false
		}
		body.lets = append(body.lets, lets...)
	}
	ret, ok := fn.Body.List[last].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return plainBody{}, false
	}
	body.result = ret.Results[0]
	return body, true
}

// readLets reads a statement that declares names; ok is false for any other. A
// name that a := gives another value counts as one declared anew. Constants that
// repeat the values above them are not read.
func readLets(stmt ast.Stmt) (lets []plainLet, ok bool) {
	switch s := stmt.(type) {
	case *ast.AssignStmt:
		if s.Tok != token.DEFINE {
			return nil, false
		}
		let := plainLet{values: s.Rhs}
		for _, lhs := range s.Lhs {
			name, isName := lhs.(*ast.Ident)
			if !isName {
				return nil, false
			}
			let.names = append(let.names, name.Name)
		}
		return []plainLet{let}, true
	case *ast.DeclStmt:
		d, isGen := s.Decl.(*ast.GenDecl)
		if !isGen || d.Tok != token.VAR && d.Tok != token.CONST {
			return nil, false
		}
		for _, spec := range d.Specs {
			value := spec.(*ast.ValueSpec)
			if d.Tok == token.CONST && len(value.Values) != len(value.Names) {
				return nil, false
			}
			let := plainLet{typ: value.Type, values: value.Values, constant: d.Tok == token.CONST}
			for _, name := range value.Names {
				let.names = append(let.names, name.Name)
			}
			lets = append(lets, let)
		}
		return lets, true
	}
	return nil, false
}

// typeRead reports whether call is reflect.TypeFor[T](), alone or followed by a
// method of pureTypeReads, reflect being the standard library's package
// that the file imports. The compiler takes nothing but a type for T, and
// a type runs no code.
func (sc initScope) typeRead(call *ast.CallExpr) bool {
	typeFor := call
	if method, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
		if len(call.Args) != 0 || !pureTypeReads[method.Sel.Name] {
			return false
		}
		if typeFor, ok = ast.Unparen(method.X).(*ast.CallExpr); !ok {
			return false
		}
	}
	if len(typeFor.Args) != 0 {
		return false
	}
	index, ok := typeFor.Fun.(*ast.IndexExpr)
	if !ok {
		return false
	}
	fun, ok := index.X.(*ast.SelectorExpr)
	if !ok || fun.Sel.Name != "TypeFor" {
		return false
	}
	q, ok := fun.X.(*ast.Ident)
	return ok && sc.packageName(q.Name) && sc.stdImport(q.Name) == "reflect"
}

// descriptorRead judges e as a read of a protobuf descriptor: a variable
// that holds one (descriptorVar), or a method of descriptorReads called on
// such a read with constant arguments (descriptorArg). kind is the type of
// protoreflect the read returns ("" for a name or a length); mayBeNil is
// set when that may be nil, so that a method called on it may panic; fails
// when the read itself may panic; ok is false when the text does not show
// e to be such a read. seen are the variables the judgement follows
// already, outermost first. Within the result of a function of the
// workspace no variable is read (pureName), and so no descriptor either.
func (sc initScope) descriptorRead(e ast.Expr, seen []string) (kind string, mayBeNil, fails, ok bool) {
	if len(sc.calls) > 0 || sc.types == nil {
		return "", false, false, false
	}
	switch x := ast.Unparen(e).(type) {
	case *ast.Ident:
		if sc.isLocal(x.Name) || sc.types.vars == nil {
			break
		}
		if v, declared := sc.types.vars(x.Name); declared {
			return v.descriptorVar(false, seen)
		}
	case *ast.SelectorExpr:
		q, isName := x.X.(*ast.Ident)
		if !isName || !sc.packageName(q.Name) || sc.types.importedVars == nil {
			break
		}
		if importPath := sc.importOf(q.Name); importPath != "" {
			if v, declared := sc.types.importedVars(importPath, x.Sel.Name); declared {
				return v.descriptorVar(true, seen)
			}
		}
	case *ast.CallExpr:
		method, isMethod := x.Fun.(*ast.SelectorExpr)
		if !isMethod || x.Ellipsis.IsValid() {
			break
		}
		on, onNil, before, read := sc.descriptorRead(method.X, seen)
		step, listed := descriptorReads[on][method.Sel.Name]
		if !read || !listed || len(x.Args) != step.args {
			break
		}
		for _, arg := range x.Args {
			if !sc.descriptorArg(arg) {
				return "", false, false, false
			}
		}
		return step.to, step.mayBeNil, before || onNil || step.panics, true
	}
	return "", false, false, false
}

// descriptorVar judges a variable as the root of a read of a descriptor
// (descriptorRead), imported when it is a workspace package's that the
// file imports. One with an initialiser holds what that initialiser reads,
// judged in the scope of its own file, and of the type it is declared
// with, if any: Go initialises a variable after those its initialiser
// reads. One without holds nil while its package's initialisers run, but
// for a protoreflect.FileDescriptor of an imported package that a function
// of its file sets: the generated init function of that package, which
// runs before this one initialises a variable. A variable the judgement
// follows already, and one more than pureDepth deep, is not known; and so
// is one declared with others of one call's results.
func (v pureVar) descriptorVar(imported bool, seen []string) (kind string, mayBeNil, fails, ok bool) {
	if slices.Contains(seen, v.key) || len(seen) >= pureDepth {
		return "", false, false, false
	}
	declared := v.scope.descriptorType(v.spec.Type)
	switch {
	case len(v.spec.Values) == 0:
		set := imported && v.assigned && declared == "FileDescriptor"
		return declared, !set, false, declared != ""
	case len(v.spec.Values) != len(v.spec.Names):
		return "", false, false, false
	}
	// What the variable's own initialiser may fail of fails there, not in
	// the initialiser that reads the variable.
	kind, mayBeNil, _, ok = v.scope.descriptorRead(v.spec.Values[v.index], append(slices.Clip(seen), v.key))
	if !ok || kind == "" || declared != "" && declared != kind {
		return "", false, false, false
	}
	return kind, mayBeNil, false, true
}

// descriptorType returns the type of descriptorReads that a variable is
// declared with, a type of protoreflect the file imports; "" for any other
// type, and for none.
func (sc initScope) descriptorType(t ast.Expr) string {
	sel, ok := t.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	q, ok := sel.X.(*ast.Ident)
	if !ok || !sc.protoreflectName(q.Name) {
		return ""
	}
	if sel.Sel.Name == "ExtensionDescriptor" {
		return "FieldDescriptor"
	}
	if _, known := descriptorReads[sel.Sel.Name]; known {
		return sel.Sel.Name
	}
	return ""
}

// descriptorArg reports whether an argument of a method of descriptorReads
// is a constant: one as constant has it, or the conversion of one to a type
// of descriptorConstants, which is a constant again.
func (sc initScope) descriptorArg(arg ast.Expr) bool {
	if sc.constant(arg) {
		return true
	}
	call, ok := ast.Unparen(arg).(*ast.CallExpr)
	if !ok || len(call.Args) != 1 || call.Ellipsis.IsValid() {
		return false
	}
	fun, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || !descriptorConstants[fun.Sel.Name] {
		return false
	}
	q, ok := fun.X.(*ast.Ident)
	return ok && sc.protoreflectName(q.Name) && sc.constant(call.Args[0])
}

// protoreflectName reports whether a name a selector stands on is the
// file's import of protoreflect: under that name, or under its own where
// the import names none.
func (sc initScope) protoreflectName(name string) bool {
	if !sc.packageName(name) {
		return false
	}
	for _, spec := range sc.imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil || importPath != protoreflectPath {
			continue
		}
		if spec.Name != nil && spec.Name.Name == name || spec.Name == nil && name == path.Base(importPath) {
			return true
		}
	}
	return false
}

// functionName reports whether call is runtime.FuncForPC(reflect.ValueOf(f).Pointer()).Name(),
// f a function that a package declares or a method of a type: the name that the
// linker gave it, for which it is not run.
func (sc initScope) functionName(call *ast.CallExpr) bool {
	of := ast.Expr(call)
	for _, step := range []struct{ pkg, name string }{{"", "Name"}, {"runtime", "FuncForPC"}, {"", "Pointer"}, {"reflect", "ValueOf"}} {
		x, ok := ast.Unparen(of).(*ast.CallExpr)
		if !ok || x.Ellipsis.IsValid() {
			return false
		}
		fun, ok := x.Fun.(*ast.SelectorExpr)
		if !ok || fun.Sel.Name != step.name {
			return false
		}
		if step.pkg == "" {
			of = fun.X
			if len(x.Args) != 0 {
				return false
			}
			continue
		}
		if pkg, _ := sc.imported(fun); pkg == "" || sc.stdImport(pkg) != step.pkg || len(x.Args) != 1 {
			return false
		}
		of = x.Args[0]
	}
	if method, ok := ast.Unparen(of).(*ast.SelectorExpr); ok && sc.methodOfType(method) {
		return true
	}
	_, declared := sc.workspaceFunc(ast.Unparen(of))
	return declared
}

// methodOfType reports whether e selects a method on a type, T.M or (*T).M, and so
// is a function that is there without a call: T is one that the package, or a
// workspace package that the file imports, declares.
func (sc initScope) methodOfType(e *ast.SelectorExpr) bool {
	typ := ast.Unparen(e.X)
	if star, ok := typ.(*ast.StarExpr); ok {
		typ = star.X
	}
	return sc.typeName(typ)
}

// typeName reports whether e names a type that the package, or a workspace package
// that the file imports, declares.
func (sc initScope) typeName(e ast.Expr) bool {
	if sc.types == nil {
		return false
	}
	if name, ok := e.(*ast.Ident); ok {
		return !sc.isLocal(name.Name) && sc.types.typeNames != nil && sc.types.typeNames(name.Name)
	}
	pkg, name := sc.imported(e)
	return pkg != "" && sc.importOf(pkg) != "" && sc.types.importedTypeNames != nil && sc.types.importedTypeNames(sc.importOf(pkg), name)
}

// isLocal reports whether a name is one that the function of the workspace declares
// that is judged, a parameter or another.
func (sc initScope) isLocal(name string) bool {
	_, ok := sc.params[name]
	return ok
}

// isNil reports whether e is the predeclared nil.
func (sc initScope) isNil(e ast.Expr) bool {
	name, ok := ast.Unparen(e).(*ast.Ident)
	return ok && name.Name == "nil" && sc.types != nil && !sc.isLocal("nil") && !sc.types.declares("nil")
}

// nilPointer reports whether call converts the predeclared nil to a
// pointer to a type that the package, or a workspace package the file
// imports, declares (any type, an alias among them): a nil pointer of any
// type is made without running code or failing. The nil is the predeclared
// one where the package declares no nil of its own; and a name that is a
// type there, *T can be no dereference of a function's pointer.
func (sc initScope) nilPointer(call *ast.CallExpr) bool {
	if len(call.Args) != 1 || call.Ellipsis.IsValid() || !sc.isNil(call.Args[0]) {
		return false
	}
	star, ok := ast.Unparen(call.Fun).(*ast.StarExpr)
	return ok && sc.typeName(star.X)
}

// plainName returns the kind of a name of plainNames, read through the file's
// import of its package; "" for any other expression.
func (sc initScope) plainName(e ast.Expr) string {
	pkg, name := sc.imported(e)
	if pkg == "" {
		return ""
	}
	return plainNames[sc.stdImport(pkg)][name]
}

// stdImport returns the path of the standard library's package that the file
// imports under a name, of those that the judgement knows something of; "" for any
// other name.
func (sc initScope) stdImport(name string) string {
	for _, spec := range sc.imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil || plainFuncs[importPath] == nil && importPath != "sync" && importPath != "reflect" && importPath != "runtime" {
			continue
		}
		if spec.Name != nil && spec.Name.Name == name || spec.Name == nil && path.Base(importPath) == name {
			return importPath
		}
	}
	return ""
}

// plainMethod returns, for the method that a call names on a value, what it is
// called on and what plainMethods says of it by the kind of that.
func (sc initScope) plainMethod(fun ast.Expr) (on ast.Expr, plain plainCall, ok bool) {
	method, ok := fun.(*ast.SelectorExpr)
	if !ok {
		return nil, plainCall{}, false
	}
	if name, bare := method.X.(*ast.Ident); bare && sc.packageName(name.Name) {
		return nil, plainCall{}, false
	}
	plain, ok = plainMethods[sc.kindOf(method.X)][method.Sel.Name]
	return method.X, plain, ok
}

// zone reports whether e is a zone that the text shows: UTC, or one that
// time.FixedZone makes there.
func (sc initScope) zone(e ast.Expr) bool { return sc.kindOf(e) == kindZone }

// prints reports whether printing e runs no code but the standard library's: it is
// of a predeclared type that is no interface, or of a kind whose methods are plain.
func (sc initScope) prints(e ast.Expr) bool {
	kind := sc.kindOf(e)
	_, plain := plainMethods[kind]["String"]
	return kind == kindUntyped || basicKeys[kind] || plain
}

// kindOf returns the type of an expression as far as its text shows it: a
// predeclared type that is no interface, by its name; one that plainMethods lists,
// by the import path of its package and its name; or one of the kinds beside those
// (kindUntyped, kindZoned and the others). "" for any other, a type that the
// workspace declares among them, whose methods are its own.
func (sc initScope) kindOf(e ast.Expr) string { return sc.kind(e, 0) }

// kind is kindOf, deep declarations away from the expression that is asked for.
func (sc initScope) kind(e ast.Expr, deep int) string {
	if sc.types == nil || deep > pureDepth {
		return ""
	}
	switch x := e.(type) {
	case *ast.BasicLit:
		return kindUntyped
	case *ast.ParenExpr:
		return sc.kind(x.X, deep)
	case *ast.Ident:
		return sc.nameKind(x, deep)
	case *ast.SelectorExpr:
		if pkg, _ := sc.imported(x); pkg != "" {
			return sc.nameKind(x, deep)
		}
	case *ast.UnaryExpr:
		if x.Op != token.AND && x.Op != token.ARROW {
			return sc.kind(x.X, deep)
		}
	case *ast.BinaryExpr:
		switch x.Op {
		case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
			return kindUntyped
		case token.SHL, token.SHR:
			return sc.kind(x.X, deep)
		}
		return oneKind(sc.kind(x.X, deep), sc.kind(x.Y, deep))
	case *ast.CompositeLit:
		if x.Type == nil {
			return ""
		}
		kind := sc.typeKind(x.Type)
		if kind == "time.Time" {
			// The zero time, in UTC: no other package can name its fields.
			return kindZoned
		}
		return kind
	case *ast.CallExpr:
		return sc.callKind(x, deep)
	}
	return ""
}

// oneKind is the kind that an operator makes of two: a constant without a type takes
// that of the other operand.
func oneKind(left, right string) string {
	switch {
	case left == kindUntyped:
		return right
	case right == kindUntyped || right == left:
		return left
	}
	return ""
}

// callKind is kind for a call.
func (sc initScope) callKind(call *ast.CallExpr, deep int) string {
	if kind := sc.typeKind(call.Fun); kind != "" {
		return kind
	}
	if name, ok := call.Fun.(*ast.Ident); ok && !sc.isLocal(name.Name) && !sc.types.declares(name.Name) && len(call.Args) > 0 {
		switch name.Name {
		case "len", "cap":
			return "int"
		case "min", "max":
			kind := kindUntyped
			for _, arg := range call.Args {
				kind = oneKind(kind, sc.kind(arg, deep))
			}
			return kind
		}
	}
	if pkg, fn := sc.imported(call.Fun); pkg != "" {
		if plain, known := plainFuncs[sc.stdImport(pkg)][fn]; known {
			return plain.gives
		}
	} else if method, ok := call.Fun.(*ast.SelectorExpr); ok {
		return plainMethods[sc.kind(method.X, deep)][method.Sel.Name].gives
	}
	if fn, ok := sc.workspaceFunc(call.Fun); ok && fn.decl.Type.Results != nil && fn.decl.Type.Results.NumFields() == 1 {
		return fn.scope.typeKind(fn.decl.Type.Results.List[0].Type)
	}
	return ""
}

// nameKind is kind for a name, bare or through an import's name. Of a variable of a
// package it is what its type says: what it holds, a time in a zone of its own or a
// pointer that is not nil, another value may have replaced.
func (sc initScope) nameKind(e ast.Expr, deep int) string {
	var find func(string) (pureVar, bool, bool)
	name, bare := e.(*ast.Ident)
	if bare {
		if of, ok := sc.params[name.Name]; ok {
			return of.kind
		}
		if (name.Name == "true" || name.Name == "false" || name.Name == "iota" || name.Name == "nil") && !sc.types.declares(name.Name) {
			return kindUntyped
		}
		find = sc.types.valueOf
	} else {
		if kind := sc.plainName(e); kind != "" {
			return kind
		}
		pkg, imported := sc.imported(e)
		importPath := sc.importOf(pkg)
		if importPath == "" || sc.types.importedValueOf == nil {
			return ""
		}
		name, find = &ast.Ident{Name: imported}, func(name string) (pureVar, bool, bool) { return sc.types.importedValueOf(importPath, name) }
	}
	if find == nil {
		return ""
	}
	of, constant, ok := find(name.Name)
	if !ok {
		return ""
	}
	kind := ""
	switch {
	case of.spec.Type != nil:
		kind = of.scope.typeKind(of.spec.Type)
	case len(of.spec.Values) == len(of.spec.Names):
		kind = of.scope.kind(of.spec.Values[of.index], deep+1)
	}
	if constant || kind != kindZoned && !strings.HasPrefix(kind, "*") {
		return kind
	}
	if kind == kindZoned {
		return "time.Time"
	}
	return ""
}

// typeKind is the kind of a value of the type that t writes, "" where kindOf has
// none for it.
func (sc initScope) typeKind(t ast.Expr) string {
	t = ast.Unparen(t)
	if name, ok := t.(*ast.Ident); ok {
		if sc.types != nil && basicKeys[name.Name] && !sc.isLocal(name.Name) && !sc.types.declares(name.Name) {
			return name.Name
		}
		return ""
	}
	pkg, name := sc.imported(t)
	if pkg == "" {
		return ""
	}
	kind := sc.stdImport(pkg) + "." + name
	if plainMethods[kind] == nil {
		return ""
	}
	return kind
}

// convertible reports whether fun is a type a conversion to cannot fail,
// whatever value is converted: a predeclared type the package does not
// declare anew, a slice, map, channel, function or interface type literal,
// a pointer to such a type, or a type the package or a workspace package it
// imports declares as one but for a pointer (pureDecls); never an array type,
// nor a type declared as a pointer, which may be one to an array: a slice
// converts to either only when it is long enough.
func (sc initScope) convertible(fun ast.Expr) bool {
	switch t := fun.(type) {
	case *ast.ParenExpr:
		return sc.convertible(t.X)
	case *ast.StarExpr:
		return sc.convertible(t.X)
	case *ast.ArrayType:
		return t.Len == nil
	case *ast.MapType, *ast.ChanType, *ast.FuncType, *ast.InterfaceType:
		return true
	case *ast.Ident:
		if sc.types == nil || sc.isLocal(t.Name) {
			return false
		}
		if _, isType := types.Universe.Lookup(t.Name).(*types.TypeName); isType && !sc.types.declares(t.Name) {
			return true
		}
		return sc.types.convertible != nil && sc.types.convertible(t.Name)
	case *ast.SelectorExpr:
		if sc.typeKind(t) != "" {
			return true
		}
		q, ok := t.X.(*ast.Ident)
		if !ok || !sc.packageName(q.Name) || sc.types.importedConvertible == nil {
			return false
		}
		importPath := sc.importOf(q.Name)
		return importPath != "" && sc.types.importedConvertible(importPath, t.Sel.Name)
	}
	return false
}

// constant reports whether an expression is a constant: a literal, true or
// false, a constant of the package or of a workspace package the file
// imports (pureDecls), one of plainNames, one that the function declares that is
// judged, or an operator on constants. A parameter is none, whatever name it hides.
func (sc initScope) constant(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.BasicLit:
		return true
	case *ast.Ident:
		if of, ok := sc.params[x.Name]; ok {
			return of.constant
		}
		if sc.types == nil {
			return false
		}
		if (x.Name == "true" || x.Name == "false") && !sc.types.declares(x.Name) {
			return true
		}
		return sc.types.constants != nil && sc.types.constants(x.Name)
	case *ast.SelectorExpr:
		q, ok := x.X.(*ast.Ident)
		if !ok || !sc.packageName(q.Name) {
			return false
		}
		if kind := sc.plainName(x); kind != "" {
			return !strings.HasPrefix(kind, "*")
		}
		importPath := sc.importOf(q.Name)
		return importPath != "" && sc.types.importedConstants != nil && sc.types.importedConstants(importPath, x.Sel.Name)
	case *ast.ParenExpr:
		return sc.constant(x.X)
	case *ast.UnaryExpr:
		return x.Op != token.ARROW && x.Op != token.AND && sc.constant(x.X)
	case *ast.BinaryExpr:
		return sc.constant(x.X) && sc.constant(x.Y)
	}
	return false
}

// outer returns what the package outside the workspace declares that the file
// imports under the name pkg, and the name that e has in it: read from the source
// the tests are built from (OutsideSource), which may take the go command. So it is
// asked last, where nothing else tells what e is.
func (sc initScope) outer(e ast.Expr) (decls pureDecls, name string) {
	pkg, name := sc.imported(e)
	if pkg == "" || sc.types.outer == nil {
		return pureDecls{}, ""
	}
	for _, spec := range sc.imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil || spec.Name != nil && spec.Name.Name != pkg || spec.Name == nil && !strings.Contains(importPath, pkg) {
			continue
		}
		if _, inWorkspace := sc.types.dirOf(importPath); inWorkspace {
			continue
		}
		if clause, decls, ok := sc.types.outer(importPath); ok && (spec.Name != nil || clause == pkg) {
			return decls, name
		}
	}
	return pureDecls{}, ""
}

// outerConstant reports whether e names a constant of a package outside the
// workspace, and outerConvertible whether it names a type of one that a conversion
// to cannot fail (convertible).
func (sc initScope) outerConstant(e ast.Expr) bool {
	decls, name := sc.outer(e)
	return decls.constants[name]
}

func (sc initScope) outerConvertible(fun ast.Expr) bool {
	decls, name := sc.outer(fun)
	return decls.convertible[name]
}

// outerFixed reports whether e names anything but a variable of a package outside
// the workspace.
func (sc initScope) outerFixed(e ast.Expr) bool {
	decls, name := sc.outer(e)
	_, function := decls.funcs[name]
	return function || decls.constants[name] || decls.typeNames[name]
}

// pureDecls are what a pure initialiser asks of the names one package
// declares, read from all of its Go files, test files among them, as
// pureNames reads them.
type pureDecls struct {
	// constants are the names every file that declares one declares as a
	// constant; convertible those every file that declares one declares as
	// a type a conversion to cannot fail; typeNames those every such file
	// declares as a type of any kind.
	constants, convertible, typeNames map[string]bool
	// funcs are the functions, no methods, of the names one file of the
	// package declares and no other file declares at all; vars and consts the
	// variables and the constants so, and renamed the types, not generic, that are
	// declared by the name of another that is not predeclared.
	funcs        map[string]packageFunc
	vars, consts map[string]packageVar
	renamed      map[string]packageType
}

// packageType is a type of a package as pureNames reads it: the name of another
// that declares it, and the imports of the file that does.
type packageType struct {
	typ     ast.Expr
	imports []*ast.ImportSpec
}

// packageFunc is a function of a package as pureNames reads it: its
// declaration, and the imports of the file that declares it.
type packageFunc struct {
	decl    *ast.FuncDecl
	imports []*ast.ImportSpec
}

// packageVar is a variable or a constant of a package as pureNames reads it: the
// specification that gives it its value, its place among the names of that, the
// imports of the file that declares it, and whether a function of that file
// assigns it (assigned).
type packageVar struct {
	spec     *ast.ValueSpec
	index    int
	imports  []*ast.ImportSpec
	assigned bool
}

// assigned returns the names that a function of a file, or a function
// literal within one, assigns with =, each by its bare name: the variable
// of the package of that name, or a local one that hides it. It seeks the
// shape of the generated file, where the init function sets its
// File_<name>_proto, and proves no more than that shape.
func assigned(file *ast.File) map[string]bool {
	names := map[string]bool{}
	for _, decl := range file.Decls {
		if _, ok := decl.(*ast.FuncDecl); !ok {
			continue
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			if assign, ok := n.(*ast.AssignStmt); ok && assign.Tok == token.ASSIGN {
				for _, lhs := range assign.Lhs {
					if name, ok := lhs.(*ast.Ident); ok {
						names[name.Name] = true
					}
				}
			}
			return true
		})
	}
	return names
}

// pureNames reads the constants and the convertible types of one package:
// a type, not generic, declared as a struct, slice, map, channel, function
// or interface type literal, or as a predeclared type that the package does
// not declare anew. A name some file declares as anything else
// (another build of the package may) is neither, and a file that does not
// parse leaves the package with none. It reads the functions, the variables and
// the constants of the package too, and its types that have another's name, of the
// names only one of its files declares: one of a name two files declare (two
// builds of the package) is none.
func pureNames(files [][]byte, syntax *syntaxes) pureDecls {
	constants, convertible, other := map[string]bool{}, map[string]bool{}, map[string]bool{}
	typeNames, values := map[string]bool{}, map[string]bool{}
	declared := map[string]bool{}
	funcs, times := map[string]packageFunc{}, map[string]int{}
	vars, consts, others := map[string]packageVar{}, map[string]packageVar{}, map[string]packageType{}
	// renamed are the types declared as a predeclared type's name, judged
	// once every name of the package is known.
	renamed := map[string][]string{}
	for _, src := range files {
		if src == nil {
			continue
		}
		file, err := syntax.parse(src)
		if err != nil {
			return pureDecls{}
		}
		for name := range packageNames(file) {
			declared[name] = true
			times[name]++
		}
		set := assigned(file)
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil {
				other[fn.Name.Name] = true
				values[fn.Name.Name] = true
				funcs[fn.Name.Name] = packageFunc{decl: fn, imports: file.Imports}
			}
			d, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			// A constant without a value repeats the one above it.
			var governing *ast.ValueSpec
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.ValueSpec:
					if governing == nil || s.Type != nil || len(s.Values) > 0 {
						governing = s
					}
					for i, name := range s.Names {
						values[name.Name] = true
						if d.Tok == token.CONST {
							constants[name.Name] = true
							consts[name.Name] = packageVar{spec: governing, index: i, imports: file.Imports}
						} else {
							other[name.Name] = true
							vars[name.Name] = packageVar{spec: s, index: i, imports: file.Imports, assigned: set[name.Name]}
						}
					}
				case *ast.TypeSpec:
					name := s.Name.Name
					typeNames[name] = true
					switch t := s.Type.(type) {
					case *ast.StructType, *ast.MapType, *ast.ChanType, *ast.FuncType, *ast.InterfaceType:
						convertible[name] = true
					case *ast.ArrayType:
						convertible[name] = true
						if t.Len != nil {
							other[name] = true
						}
					case *ast.Ident:
						convertible[name] = true
						renamed[name] = append(renamed[name], t.Name)
						others[name] = packageType{typ: t, imports: file.Imports}
					case *ast.SelectorExpr:
						other[name] = true
						others[name] = packageType{typ: t, imports: file.Imports}
					default:
						other[name] = true
					}
					if s.TypeParams != nil {
						other[name] = true
						times[name]++
					}
				}
			}
		}
	}
	for name, of := range renamed {
		for _, predeclared := range of {
			if _, isType := types.Universe.Lookup(predeclared).(*types.TypeName); !isType || declared[predeclared] {
				other[name] = true
			}
		}
	}
	for name := range convertible {
		if constants[name] {
			other[name] = true
		}
	}
	for name := range other {
		delete(constants, name)
		delete(convertible, name)
	}
	for name := range values {
		delete(typeNames, name)
	}
	// packageNames counts no init function, which no code can call.
	twice := func(name string) bool { return times[name] != 1 }
	maps.DeleteFunc(funcs, func(name string, _ packageFunc) bool { return twice(name) })
	maps.DeleteFunc(vars, func(name string, _ packageVar) bool { return twice(name) })
	maps.DeleteFunc(consts, func(name string, _ packageVar) bool { return twice(name) })
	maps.DeleteFunc(others, func(name string, _ packageType) bool { return twice(name) })
	return pureDecls{constants: constants, convertible: convertible, typeNames: typeNames, funcs: funcs, vars: vars, consts: consts, renamed: others}
}
