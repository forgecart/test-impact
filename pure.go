// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"go/ast"
	"go/token"
	"go/types"
	"path"
	"slices"
	"strconv"
)

// A pure initialiser. The initialiser of a package-level variable runs in
// every process that links its package, before any test, so that one that
// changed reaches every test of every such binary where it may act beyond
// the value it makes: register itself somewhere, write another variable,
// start something. One that is pure can do none of that. It is built only
// from literals, names (a constant, a variable or a function: reading one
// acts on nothing), the names of an imported package, the operators that
// cannot fail (and any operator between two constants, which the compiler
// evaluates), function literals (made, never called), composite literals
// of such values whose keys cannot fail to hash, the address of one,
// conversions that cannot fail (a nil pointer of a declared type among
// them), calls of pureCalls with constant arguments and of onceCalls with
// a function literal or a function of the workspace by its name, the names
// of a type that pureTypeReads reads, and calls of a function of the
// workspace that returns such a value (below). No function value but the one
// that one of onceCalls holds, no method, no value of a variable but
// time.UTC reaches a call of the standard library it makes, and a function
// of the workspace it calls does nothing with its arguments but make the
// value it returns of them, so it can register nothing and change no state
// that a test reads elsewhere: what changed is the variable's value alone,
// which the tests read that executed a function that names it (the rule of
// changed declarations). A call of pureCalls may still panic (a pattern
// that does not compile), alike in every test of a binary, since its
// arguments are constants, and so may a function of the workspace whose
// result makes such a call: the cheapest test of each binary that links the
// package sees it (pickCheapest). A pure initialiser without such a call
// cannot fail at all: a blank assertion, var _ I = (*T)(nil), is checked by
// the compiler alone and picks no test.
//
// A function of the workspace is one that a package of the workspace
// declares once, in files that all parse: the initialiser's own package,
// whose functions it calls by their bare names, or a package its file
// imports, whose functions it calls through the import. It is no method,
// not generic, has one result without a name and no parameter whose type is
// written as a function type, and its body is one return statement of one
// expression (workspaceCall). Its last parameter may be variadic, where the
// call passes its arguments one by one: they make a new slice, or a nil one
// where there are none, which can neither fail nor act. A call that passes
// a slice with "..." is not pure. Any other call of such a function is pure
// where its arguments are and that expression is, judged by the rules above
// in the scope of the function's own file, each parameter a pure value that
// is no constant: errors.New(msg) there is not pure, for msg is no
// constant. The expression reads no name but a parameter, a constant, the
// predeclared nil and the function that one of onceCalls holds, never a
// variable or another function's value: what a variable holds when the call
// runs is whatever its package's initialisers and init functions made of
// it, which the text does not show, and the value the call returns could
// share it with that package. A call of a function the judgement is already
// within (a recursive one) is not pure, and neither is one more than
// pureDepth calls deep.
//
// The judgement is pureInit's, made of both versions of the variable, each
// with the functions of the workspace of its own tree: an old initialiser
// that was not pure may have registered something the recorded tests saw,
// so it keeps the rule of every binary that links the package. So does
// anything the judgement cannot tell: a call of anything else, a selector
// on a value, an index, a slice, a type assertion, a dereference, a
// receive, an operator that can fail between operands that are not
// constants, a key that may fail to hash, a conversion to a type the
// source of the package does not show to be one a conversion to cannot
// fail (an array type, a type declared as a pointer or named after another,
// a package outside the workspace), a function of the workspace of any
// other shape; and every name of a package whose files do not parse. A
// variable whose initialiser did not change but names a declaration that did
// (FindUses) is judged in the tree under test alone: a function of the
// workspace it calls whose body changed is a changed function, which reaches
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

// pureCalls are the functions of the standard library, by import path and
// name, that a pure initialiser may call with constant arguments, each with
// what says whether a call with these arguments may panic. Each reads its
// arguments and nothing else, returns a new value, writes no package-level
// state, takes no function and calls no method of a value: regexp.MustCompile
// and MustCompilePOSIX panic on a pattern that does not compile;
// strings.NewReplacer, which copies its arguments, on an odd number of them;
// strings.Repeat on a count below zero and on a text too long. errors.New and
// strconv.Itoa do not fail, nor does time.Date in UTC (pureValues), nor
// godebug.New, which the standard library alone can call (outside.go).
var pureCalls = map[string]map[string]func(args []ast.Expr) (panics bool){
	"errors":           {"New": neverFails},
	"internal/godebug": {"New": neverFails},
	"regexp":           {"MustCompile": mayFail, "MustCompilePOSIX": mayFail},
	"strconv":          {"Itoa": neverFails},
	"strings":          {"NewReplacer": oddArgs, "Repeat": longRepeat},
	"time":             {"Date": neverFails},
}

func mayFail([]ast.Expr) bool      { return true }
func neverFails([]ast.Expr) bool   { return false }
func oddArgs(args []ast.Expr) bool { return len(args)%2 != 0 }

// longRepeat reports whether the text and the count of a strings.Repeat may
// be more than it can make: only two small literals show that they are not.
func longRepeat(args []ast.Expr) bool {
	if len(args) != 2 {
		return true
	}
	text, isText := args[0].(*ast.BasicLit)
	count, isCount := args[1].(*ast.BasicLit)
	if !isText || !isCount || len(text.Value) > 1<<10 {
		return true
	}
	_, err := strconv.ParseUint(count.Value, 0, 16)
	return err != nil
}

// pureValues are the names of the standard library, by import path, that a
// call of pureCalls may take where it takes a constant. The months are
// constants, of a package whose source the judgement does not read. time.UTC
// is a variable that nothing sets anew, and its location has no zone to look
// up, so that time.Date makes its value of the other arguments alone. No
// other location is listed: time.Local reads the environment and the files
// of the system the test runs on, and what a variable or a call holds the
// text does not show.
var pureValues = map[string]map[string]bool{
	"time": {
		"UTC": true, "January": true, "February": true, "March": true, "April": true, "May": true, "June": true, "July": true,
		"August": true, "September": true, "October": true, "November": true, "December": true,
	},
}

// onceCalls are the functions of the standard library's package sync that
// return a function which runs another at its first call. Given a function
// literal, or a function of the workspace by its name (runsLater), a pure
// initialiser may call one: it makes the function it returns and runs nothing of
// the other, which the tests execute that call the variable (VarsFunc, for a
// literal). Another argument is not judged: a call that returns the function runs
// at start, a method's value reads what it is a method of, and what a variable
// holds the text does not show. Nor is a call of the variable: that runs the
// function, at start where another initialiser makes it. A declared function counts
// only where no two variables of the package act at start: Go makes a variable after
// those that its initialiser names, by itself or by the functions that it names, so
// another function may have the two act the other way round (inTurn).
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
// initialiser reads another.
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

// pureVar is a variable of the workspace whose value a read of a
// descriptor may stand on (descriptorRead): its declaration, the scope of
// its file, and its package's directory and its name, by which the
// judgement knows it follows it already.
type pureVar struct {
	packageVar
	scope initScope
	key   string
}

// pureInit judges the initialisers of a variable specification: why is ""
// when they are pure, else what keeps one from being so; fails is set when
// a pure one may still panic when the process starts.
func pureInit(spec *ast.ValueSpec, scope initScope) (why string, fails bool) {
	named := false
	scope.named = &named
	for _, value := range spec.Values {
		w, f := scope.pure(value, nil)
		if w != "" && scope.types != nil && scope.types.declares != nil && scope.types.declares("") {
			// declaredIn's empty name: a file of the package does not
			// parse, and may declare any name.
			return "a file of its package does not parse, so what its names are cannot be told", false
		}
		if w != "" {
			return w, false
		}
		fails = fails || f
	}
	if named && scope.types.inTurn() {
		return "it hands on a function that runs later, and what that names may decide which variable of the package acts first", false
	}
	return "", fails
}

// pure is pureInit for one expression. elided is the type a composite
// literal without one takes from the literal around it; nil where there is
// none.
func (sc initScope) pure(e ast.Expr, elided ast.Expr) (why string, fails bool) {
	switch x := e.(type) {
	case *ast.BasicLit, *ast.FuncLit:
		return "", false
	case *ast.Ident:
		return sc.pureName(x), false
	case *ast.SelectorExpr:
		if name, ok := x.X.(*ast.Ident); ok && sc.packageName(name.Name) {
			return sc.pureName(x), false
		}
		return "it selects " + types.ExprString(x) + " on a value", false
	case *ast.ParenExpr:
		return sc.pure(x.X, nil)
	case *ast.UnaryExpr:
		if x.Op == token.ARROW {
			return "it receives from a channel", false
		}
		if inertUnary[x.Op] {
			return sc.pure(x.X, nil)
		}
	case *ast.BinaryExpr:
		if inertBinary[x.Op] {
			why, fails := sc.pure(x.X, nil)
			if why != "" {
				return why, false
			}
			why, more := sc.pure(x.Y, nil)
			return why, why == "" && (fails || more)
		}
		if sc.constant(x.X) && sc.constant(x.Y) {
			return "", false
		}
	case *ast.CompositeLit:
		return sc.pureLiteral(x, elided)
	case *ast.CallExpr:
		return sc.pureCall(x)
	}
	return "it evaluates " + types.ExprString(e) + ", which may fail or act at run time", false
}

// pureLiteral: a composite literal is pure when its elements are, and each
// key cannot fail to hash (inertKey).
func (sc initScope) pureLiteral(lit *ast.CompositeLit, elided ast.Expr) (why string, fails bool) {
	typ := lit.Type
	if typ == nil {
		typ = elided
	}
	keys, elem := sc.literalKeys(typ)
	for _, element := range lit.Elts {
		value := element
		if pair, ok := element.(*ast.KeyValueExpr); ok {
			if !sc.inertKey(pair.Key, keys) {
				return "a key of its literal, " + types.ExprString(pair.Key) + ", may fail to hash", false
			}
			value = pair.Value
		}
		why, more := sc.pure(value, elem)
		if why != "" {
			return why, false
		}
		fails = fails || more
	}
	return "", fails
}

// pureName judges a name that is read, bare or through an import's name:
// outside a function of the workspace, reading any name acts on nothing.
// Within one (workspaceCall), only a parameter, a constant and the
// predeclared nil are read.
func (sc initScope) pureName(e ast.Expr) string {
	if len(sc.calls) == 0 {
		return ""
	}
	if name, ok := e.(*ast.Ident); ok && (sc.params[name.Name] || name.Name == "nil" && !sc.types.declares("nil")) {
		return ""
	}
	if sc.constant(e) {
		return ""
	}
	return "it reads " + types.ExprString(e) + ", which is not known to be a parameter or a constant"
}

// pureCall: a conversion that cannot fail of a pure value, a call of
// pureCalls with constant arguments, one of onceCalls with a function that is
// there without a call (runsLater), a read of pureTypeReads, or a call of a
// function of the workspace (workspaceFunc, workspaceCall).
func (sc initScope) pureCall(call *ast.CallExpr) (why string, fails bool) {
	if sc.conversions.runsNothing(call) || sc.nilPointer(call) {
		return "", false
	}
	if len(call.Args) == 1 && !call.Ellipsis.IsValid() && sc.convertible(call.Fun) {
		return sc.pure(call.Args[0], nil)
	}
	if sc.typeRead(call) {
		return "", false
	}
	if _, _, fails, ok := sc.descriptorRead(call, nil); ok {
		return "", fails
	}
	name := types.ExprString(call.Fun)
	if pkg, fn := sc.imported(call.Fun); pkg != "" {
		if panics, known := pureCalls[sc.stdImport(pkg)][fn]; known {
			for _, arg := range call.Args {
				if !sc.constant(arg) && !sc.pureValue(arg) {
					return "it calls " + name + " with " + types.ExprString(arg) + ", which is no constant", false
				}
			}
			return "", panics(call.Args)
		}
		if len(call.Args) == 1 && onceCalls[fn] && sc.stdImport(pkg) == "sync" && sc.runsLater(call.Args[0]) {
			return "", false
		}
	}
	if fn, ok := sc.workspaceFunc(call.Fun); ok && !sc.types.uncalled {
		return sc.workspaceCall(call, name, fn)
	}
	return "it calls " + name + ", which is not known to act on its arguments alone", false
}

// runsLater reports whether an argument of one of onceCalls is a function that is
// there without a call: a function literal, or a declared one by its name.
func (sc initScope) runsLater(arg ast.Expr) bool {
	arg = ast.Unparen(arg)
	_, literal := arg.(*ast.FuncLit)
	_, named := sc.workspaceFunc(arg)
	if named && sc.named != nil {
		*sc.named = true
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
	if name, bare := e.(*ast.Ident); bare && !sc.params[name.Name] && sc.types.funcs != nil {
		return sc.types.funcs(name.Name)
	}
	if pkg, name := sc.imported(e); pkg != "" && sc.importOf(pkg) != "" && sc.types.importedFuncs != nil {
		return sc.types.importedFuncs(sc.importOf(pkg), name)
	}
	return fn, false
}

// workspaceCall judges a call of a function of the workspace, which call
// names name. Its arguments are judged where the call stands, and the
// expression it returns in the scope of its own file, with its parameters
// for names that hold pure values, no constants: what the expression does
// with them, the function does with the arguments. A function of another
// shape (returned), a call of another number of arguments or with a slice
// for the variadic ones (...), a function the judgement is within already
// and one more than pureDepth calls deep are not pure, and none is for a
// plan that carries tests (Input.Carries).
func (sc initScope) workspaceCall(call *ast.CallExpr, name string, fn pureFunc) (why string, fails bool) {
	if sc.types.carries {
		return "it calls " + name + ", which every test of the binary executes from now on: a record carried to the next map would not say so", false
	}
	result, params, variadic, ok := returned(fn.decl)
	fits := len(call.Args) == len(params) || variadic && len(call.Args) >= len(params)-1
	if !ok || call.Ellipsis.IsValid() || !fits || len(sc.calls) >= pureDepth {
		return "it calls " + name + ", which is not known to act on its arguments alone", false
	}
	if slices.Contains(sc.calls, fn.key) {
		return "it calls " + name + ", which is recursive", false
	}
	for _, arg := range call.Args {
		why, more := sc.pure(arg, nil)
		if why != "" {
			return why, false
		}
		fails = fails || more
	}
	within := fn.scope
	within.params = map[string]bool{}
	for _, param := range params {
		within.params[param] = true
	}
	within.calls = append(slices.Clip(sc.calls), fn.key)
	within.named = sc.named
	why, more := within.pure(result, nil)
	if why != "" {
		return "it calls " + name + ", whose result is not pure: " + why, false
	}
	return "", fails || more
}

// returned returns the one expression a function of the workspace returns
// and the names of its parameters, one for each ("_" for one without a
// name); variadic is set when the last takes any number of arguments. ok is
// false for a method, a generic function, one whose body is anything but a
// return statement of one expression, one without exactly one result or
// with a named one, and one with a parameter, a variadic one too, whose type
// is written as a function type.
func returned(fn *ast.FuncDecl) (result ast.Expr, params []string, variadic, ok bool) {
	t := fn.Type
	if fn.Recv != nil || t.TypeParams != nil || fn.Body == nil || len(fn.Body.List) != 1 {
		return nil, nil, false, false
	}
	ret, isReturn := fn.Body.List[0].(*ast.ReturnStmt)
	if !isReturn || len(ret.Results) != 1 || t.Results == nil || len(t.Results.List) != 1 || len(t.Results.List[0].Names) != 0 {
		return nil, nil, false, false
	}
	for _, field := range t.Params.List {
		typ := field.Type
		if rest, ok := typ.(*ast.Ellipsis); ok {
			typ, variadic = rest.Elt, true
		}
		if _, isFunc := ast.Unparen(typ).(*ast.FuncType); isFunc {
			return nil, nil, false, false
		}
		if len(field.Names) == 0 {
			params = append(params, "_")
		}
		for _, param := range field.Names {
			params = append(params, param.Name)
		}
	}
	return ret.Results[0], params, variadic, true
}

// typeRead reports whether call is reflect.TypeFor[T]() followed by a
// method of pureTypeReads, reflect being the standard library's package
// that the file imports. The compiler takes nothing but a type for T, and
// a type runs no code.
func (sc initScope) typeRead(call *ast.CallExpr) bool {
	method, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || len(call.Args) != 0 || !pureTypeReads[method.Sel.Name] {
		return false
	}
	typeFor, ok := ast.Unparen(method.X).(*ast.CallExpr)
	if !ok || len(typeFor.Args) != 0 {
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
		if sc.params[x.Name] || sc.types.vars == nil {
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

// nilPointer reports whether call converts the predeclared nil to a
// pointer to a type that the package, or a workspace package the file
// imports, declares (any type, an alias among them): a nil pointer of any
// type is made without running code or failing. The nil is the predeclared
// one where the package declares no nil of its own; and a name that is a
// type there, *T can be no dereference of a function's pointer.
func (sc initScope) nilPointer(call *ast.CallExpr) bool {
	if len(call.Args) != 1 || call.Ellipsis.IsValid() || sc.types == nil || sc.types.declares("nil") || sc.params["nil"] {
		return false
	}
	if arg, ok := call.Args[0].(*ast.Ident); !ok || arg.Name != "nil" {
		return false
	}
	fun := call.Fun
	for paren, ok := fun.(*ast.ParenExpr); ok; paren, ok = fun.(*ast.ParenExpr) {
		fun = paren.X
	}
	star, ok := fun.(*ast.StarExpr)
	if !ok {
		return false
	}
	switch t := star.X.(type) {
	case *ast.Ident:
		return !sc.params[t.Name] && sc.types.typeNames != nil && sc.types.typeNames(t.Name)
	case *ast.SelectorExpr:
		q, ok := t.X.(*ast.Ident)
		if !ok || !sc.packageName(q.Name) || sc.types.importedTypeNames == nil {
			return false
		}
		importPath := sc.importOf(q.Name)
		return importPath != "" && sc.types.importedTypeNames(importPath, t.Sel.Name)
	}
	return false
}

// pureValue reports whether an argument of a call of pureCalls is a name of
// pureValues, read through the file's import of its package.
func (sc initScope) pureValue(arg ast.Expr) bool {
	name, ok := ast.Unparen(arg).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	q, ok := name.X.(*ast.Ident)
	return ok && sc.packageName(q.Name) && pureValues[sc.stdImport(q.Name)][name.Sel.Name]
}

// stdImport returns the path of the standard library package of pureCalls,
// sync or reflect, that the file imports under a name; "" for any other name.
func (sc initScope) stdImport(name string) string {
	for _, spec := range sc.imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil || pureCalls[importPath] == nil && importPath != "sync" && importPath != "reflect" {
			continue
		}
		if spec.Name != nil && spec.Name.Name == name || spec.Name == nil && path.Base(importPath) == name {
			return importPath
		}
	}
	return ""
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
		if sc.types == nil || sc.params[t.Name] {
			return false
		}
		if _, isType := types.Universe.Lookup(t.Name).(*types.TypeName); isType && !sc.types.declares(t.Name) {
			return true
		}
		return sc.types.convertible != nil && sc.types.convertible(t.Name)
	case *ast.SelectorExpr:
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
// imports (pureDecls), or an operator on constants. A parameter is none,
// whatever name it hides.
func (sc initScope) constant(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.BasicLit:
		return true
	case *ast.Ident:
		if sc.types == nil || sc.params[x.Name] {
			return false
		}
		if (x.Name == "true" || x.Name == "false") && !sc.types.declares(x.Name) {
			return true
		}
		return sc.types.constants != nil && sc.types.constants(x.Name)
	case *ast.SelectorExpr:
		q, ok := x.X.(*ast.Ident)
		if !ok || !sc.packageName(q.Name) || sc.types.importedConstants == nil {
			return false
		}
		importPath := sc.importOf(q.Name)
		return importPath != "" && sc.types.importedConstants(importPath, x.Sel.Name)
	case *ast.ParenExpr:
		return sc.constant(x.X)
	case *ast.UnaryExpr:
		return x.Op != token.ARROW && x.Op != token.AND && sc.constant(x.X)
	case *ast.BinaryExpr:
		return sc.constant(x.X) && sc.constant(x.Y)
	}
	return false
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
	// package declares and no other file declares at all; vars the
	// variables so.
	funcs map[string]packageFunc
	vars  map[string]packageVar
}

// packageFunc is a function of a package as pureNames reads it: its
// declaration, and the imports of the file that declares it.
type packageFunc struct {
	decl    *ast.FuncDecl
	imports []*ast.ImportSpec
}

// packageVar is a variable of a package as pureNames reads it: the
// specification that declares it, its place among the names of that, the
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
// parse leaves the package with none. It reads the functions and the
// variables of the package too, of the names only one of its files
// declares: one of a name two files declare (two builds of the package) is
// none.
func pureNames(files [][]byte, syntax *syntaxes) pureDecls {
	constants, convertible, other := map[string]bool{}, map[string]bool{}, map[string]bool{}
	typeNames, values := map[string]bool{}, map[string]bool{}
	declared := map[string]bool{}
	funcs, times := map[string]packageFunc{}, map[string]int{}
	vars := map[string]packageVar{}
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
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.ValueSpec:
					for i, name := range s.Names {
						values[name.Name] = true
						if d.Tok == token.CONST {
							constants[name.Name] = true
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
					default:
						other[name] = true
					}
					if s.TypeParams != nil {
						other[name] = true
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
	for name := range funcs {
		// packageNames counts no init function, which no code can call.
		if times[name] != 1 {
			delete(funcs, name)
		}
	}
	for name := range vars {
		if times[name] != 1 {
			delete(vars, name)
		}
	}
	return pureDecls{constants: constants, convertible: convertible, typeNames: typeNames, funcs: funcs, vars: vars}
}
