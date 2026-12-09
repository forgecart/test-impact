// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// hooksFile is the registry of the example repository's rules: the
// variable, its writers, its helper and its reader, as the config's
// registries entry names them.
const hooksFile = "libs/rules/api/hook.go"

const hooksSource = `package api

import (
	"slices"
	"sync"
	"time"
)

// Hook is work of the engine that recurs on a clock.
type Hook interface{ Run() error }

// HookMaker makes a hook when the engine starts.
type HookMaker func() Hook

// HookRegistration is one registered hook.
type HookRegistration struct {
	Name     string
	Interval time.Duration
	Make     HookMaker
	Closing  bool
}

// HooksReconcilerName is the name the engine runs the hooks under.
const HooksReconcilerName = "hooks"

// registeredHooks are the hooks registered with RegisterHook and
// RegisterClosingHook.
var registeredHooks struct {
	mu   sync.Mutex
	list []HookRegistration
}

// RegisterHook registers a hook, from an init function.
func RegisterHook(name string, interval time.Duration, f HookMaker) {
	registerHook(HookRegistration{Name: name, Interval: interval, Make: f})
}

// RegisterClosingHook registers a hook that runs while the engine closes.
func RegisterClosingHook(name string, interval time.Duration, f HookMaker) {
	registerHook(HookRegistration{Name: name, Interval: interval, Make: f, Closing: true})
}

func registerHook(reg HookRegistration) {
	registeredHooks.mu.Lock()
	defer registeredHooks.mu.Unlock()
	registeredHooks.list = append(registeredHooks.list, reg)
}

// RegisteredHooks returns the registered hooks.
func RegisteredHooks() []HookRegistration {
	registeredHooks.mu.Lock()
	defer registeredHooks.mu.Unlock()
	return slices.Clone(registeredHooks.list)
}
`

// A registry is seen only through its readers, and the invariant finds
// each way around that in the registry's package: a function, a test file
// or a declaration that names the variable, a variable of a named type, a
// writer that does more than call the helper with arguments that cannot
// fail, a helper or reader that does more than its one statement, a file
// of another package clause, and a link directive.
func TestARegistryInvariantFindsEachWayAroundIt(t *testing.T) {
	t.Parallel()
	r := exampleConfig(t).Registries[0]
	const writerCall = "registerHook(HookRegistration{Name: name, Interval: interval, Make: f})"
	cases := []struct {
		name, old, updated string
		extra              map[string]string
		rule               string
	}{
		{"a new function names the variable", "", "\nfunc peek() int { return len(registeredHooks.list) }\n", nil, "rule 1"},
		{
			"a writer gains a statement",
			"\tregisterHook(HookRegistration{Name: name, Interval: interval, Make: f})\n}\n\n// RegisterClosingHook",
			"\tregisterHook(HookRegistration{Name: name, Interval: interval, Make: f})\n\tregisterHook(HookRegistration{Name: name + \"-again\", Interval: interval, Make: f})\n}\n\n// RegisterClosingHook",
			nil, "rule 4",
		},
		{
			"a helper reads the list", "\tregisteredHooks.list = append(registeredHooks.list, reg)\n",
			"\tregisteredHooks.list = append(registeredHooks.list, reg)\n\t_ = len(registeredHooks.list)\n", nil, "rule 5",
		},
		{"a test file names the variable", "", "", map[string]string{"libs/rules/api/export_test.go": "package api\n\nfunc Hooks() int { return len(registeredHooks.list) }\n"}, "rule 2"},
		{"the variable of a named type", "var registeredHooks struct {", "type hookRegistry struct {", map[string]string{"libs/rules/api/registry.go": "package api\n\nvar registeredHooks hookRegistry\n"}, "rule 3"},
		{"a reader hands out the list itself", "return slices.Clone(registeredHooks.list)", "return registeredHooks.list", nil, "rule 6"},
		{
			"a link directive names the variable", "", "", map[string]string{
				"libs/rules/api/link.go": "package api\n\nimport _ \"unsafe\"\n\n//go:linkname leaked " + testimpact.FixturePrefix + "libs/rules/api.registeredHooks\nvar leaked int\n",
			}, "rule 8",
		},
		{"a file of another package clause", "", "", map[string]string{"libs/rules/api/other.go": "package other\n"}, "rule 7"},
		{"a writer's argument slices", writerCall, strings.Replace(writerCall, "Name: name,", "Name: name[1:],", 1), nil, "rule 4"},
		{"a writer's argument divides", writerCall, strings.Replace(writerCall, "Interval: interval,", "Interval: time.Hour / interval,", 1), nil, "rule 4"},
		{"a writer's argument dereferences", writerCall, strings.Replace(writerCall, "Make: f}", "Make: *&f}", 1), nil, "rule 4"},
		{"a writer's argument calls", writerCall, strings.Replace(writerCall, "Name: name,", "Name: strings.ToLower(name),", 1), nil, "rule 4"},
		{"a writer's literal is keyed by a declared name", writerCall, strings.Replace(writerCall, "Name: name,", "HooksReconcilerName: name,", 1), nil, "rule 4"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			src := hooksSource
			switch {
			case c.old != "" && !strings.Contains(src, c.old):
				t.Fatalf("%s no longer holds %q: name another place for the case", hooksFile, c.old)
			case c.old != "":
				src = strings.Replace(src, c.old, c.updated, 1)
			default:
				src += c.updated
			}
			files := map[string][]byte{hooksFile: []byte(src)}
			for name, body := range c.extra {
				files[name] = []byte(body)
			}
			faults := registryFaults(r, files)
			if !slices.ContainsFunc(faults, func(fault string) bool { return strings.Contains(fault, ": "+c.rule+": ") }) {
				t.Errorf("faults %q, want one of %s", faults, c.rule)
			}
		})
	}
	if faults := registryFaults(r, map[string][]byte{hooksFile: []byte(hooksSource)}); len(faults) != 0 {
		t.Errorf("the registry's file alone: faults %q, want none", faults)
	}
}

// registryFaults returns what breaks the invariant of a registry in the
// files of its package (path → source), its test files among them, each
// fault "<file>: rule <n>: <what>".
func registryFaults(r testimpact.Registry, files map[string][]byte) []string {
	var faults []string
	fault := func(file string, rule int, what string) {
		faults = append(faults, file+": rule "+strconv.Itoa(rule)+": "+what)
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	readers := map[string]string{}
	for _, key := range r.Readers {
		file, fn, _ := strings.Cut(key, "#")
		readers[file+"#"+fn] = fn
		if _, ok := files[file]; !ok || path.Dir(file) != r.Package {
			fault(file, 6, "the reader "+key+" names no file of "+r.Package)
		}
	}
	declared, writers, helpers := false, map[string]bool{}, map[string]bool{}
	packageNames := packageLevelNames(files, names)
	for _, name := range names {
		parsed, err := parser.ParseFile(token.NewFileSet(), name, files[name], parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			fault(name, 1, "it does not parse, and may name anything")
			continue
		}
		for _, group := range parsed.Comments {
			for _, comment := range group.List {
				if !strings.HasPrefix(comment.Text, "//go:linkname") {
					continue
				}
				for _, field := range strings.Fields(comment.Text)[1:] {
					for _, guarded := range append(append([]string{r.Var}, r.Helpers...), r.Writers...) {
						if field == guarded || strings.HasSuffix(field, "."+guarded) {
							fault(name, 8, "a link directive names "+guarded)
						}
					}
				}
			}
		}
		if strings.HasSuffix(name, "_test.go") {
			if names := identsNamed(parsed, r.Var); names > 0 {
				fault(name, 2, "a test file names "+r.Var)
			}
			continue
		}
		if parsed.Name.Name != path.Base(r.Package) {
			fault(name, 7, "its package clause is "+parsed.Name.Name+", not "+path.Base(r.Package)+", by which an import of the package is known")
		}
		for _, decl := range parsed.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if value, ok := spec.(*ast.ValueSpec); ok && d.Tok == token.VAR && slices.ContainsFunc(value.Names, func(n *ast.Ident) bool { return n.Name == r.Var }) {
						declared = true
						if _, anonymous := value.Type.(*ast.StructType); !anonymous || len(value.Names) != 1 || len(value.Values) != 0 {
							fault(name, 3, r.Var+" is not declared alone as a struct of no named type")
						}
						continue
					}
					if identsNamed(spec, r.Var) > 0 {
						fault(name, 1, "a declaration names "+r.Var)
					}
				}
			case *ast.FuncDecl:
				fn := d.Name.Name
				switch {
				case d.Recv == nil && slices.Contains(r.Helpers, fn):
					helpers[fn] = true
					if !helperShape(d, r.Var) {
						fault(name, 5, "the helper "+fn+" does more than append its parameter to "+r.Var+".list under the lock")
					}
				case d.Recv == nil && readers[name+"#"+fn] != "":
					delete(readers, name+"#"+fn)
					if !readerShape(parsed, d, r.Var) {
						fault(name, 6, "the reader "+fn+" does more than return a copy of "+r.Var+".list under the lock")
					}
				default:
					if d.Recv == nil && slices.Contains(r.Writers, fn) {
						writers[fn] = true
						if !writerShape(parsed, d, r.Helpers, packageNames) {
							fault(name, 4, "the writer "+fn+" does more than call a helper with arguments that cannot fail")
						}
					}
					if identsNamed(d, r.Var) > 0 {
						fault(name, 1, "the function "+fn+" names "+r.Var)
					}
				}
				if identsNamed(d.Type, r.Var) > 0 {
					fault(name, 1, "the signature of "+fn+" names "+r.Var)
				}
			}
		}
	}
	if !declared {
		faults = append(faults, r.Package+": rule 3: no file declares "+r.Var)
	}
	for _, list := range []struct {
		names []string
		found map[string]bool
		rule  int
	}{{r.Writers, writers, 4}, {r.Helpers, helpers, 5}} {
		for _, fn := range list.names {
			if !list.found[fn] {
				faults = append(faults, r.Package+": rule "+strconv.Itoa(list.rule)+": no file declares the function "+fn)
			}
		}
	}
	for key := range readers {
		faults = append(faults, r.Package+": rule 6: the reader "+key+" is no function its file declares")
	}
	return faults
}

// identsNamed counts the names in a node that are name.
func identsNamed(node ast.Node, name string) int {
	n := 0
	ast.Inspect(node, func(x ast.Node) bool {
		if id, ok := x.(*ast.Ident); ok && id.Name == name {
			n++
		}
		return true
	})
	return n
}

// isSelector reports whether e is <variable>.<field>, or with method,
// <variable>.<field>.<method>.
func isSelector(e ast.Expr, variable string, fields ...string) bool {
	for at := len(fields) - 1; at >= 0; at-- {
		sel, ok := e.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != fields[at] {
			return false
		}
		e = sel.X
	}
	id, ok := e.(*ast.Ident)
	return ok && id.Name == variable
}

// lockedPrefix reports whether a body starts with <variable>.mu.Lock()
// and defer <variable>.mu.Unlock(), and has n statements.
func lockedPrefix(body *ast.BlockStmt, variable string, n int) bool {
	if body == nil || len(body.List) != n {
		return false
	}
	lock, ok := body.List[0].(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := lock.X.(*ast.CallExpr)
	if !ok || len(call.Args) != 0 || !isSelector(call.Fun, variable, "mu", "Lock") {
		return false
	}
	unlock, ok := body.List[1].(*ast.DeferStmt)
	return ok && len(unlock.Call.Args) == 0 && isSelector(unlock.Call.Fun, variable, "mu", "Unlock")
}

// helperShape reports whether a helper is exactly: the lock, the deferred
// unlock, and <variable>.list = append(<variable>.list, <a parameter>).
func helperShape(fn *ast.FuncDecl, variable string) bool {
	if !lockedPrefix(fn.Body, variable, 3) {
		return false
	}
	assign, ok := fn.Body.List[2].(*ast.AssignStmt)
	if !ok || assign.Tok != token.ASSIGN || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 || !isSelector(assign.Lhs[0], variable, "list") {
		return false
	}
	call, ok := assign.Rhs[0].(*ast.CallExpr)
	if !ok || call.Ellipsis.IsValid() || len(call.Args) != 2 || !isSelector(call.Args[0], variable, "list") {
		return false
	}
	if builtin, ok := call.Fun.(*ast.Ident); !ok || builtin.Name != "append" {
		return false
	}
	param, ok := call.Args[1].(*ast.Ident)
	if !ok {
		return false
	}
	for _, field := range fn.Type.Params.List {
		for _, name := range field.Names {
			if name.Name == param.Name {
				return true
			}
		}
	}
	return false
}

// readerShape reports whether a reader is exactly: the lock, the deferred
// unlock, and return slices.Clone(<variable>.list), with the file's
// import of slices.
func readerShape(file *ast.File, fn *ast.FuncDecl, variable string) bool {
	if !lockedPrefix(fn.Body, variable, 3) {
		return false
	}
	ret, ok := fn.Body.List[2].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return false
	}
	call, ok := ret.Results[0].(*ast.CallExpr)
	if !ok || call.Ellipsis.IsValid() || len(call.Args) != 1 || !isSelector(call.Args[0], variable, "list") || !isSelector(call.Fun, "slices", "Clone") {
		return false
	}
	return slices.ContainsFunc(file.Imports, func(spec *ast.ImportSpec) bool { return spec.Name == nil && spec.Path.Value == `"slices"` })
}

// writerShape reports whether a writer is exactly one call of a helper
// whose arguments cannot fail (writerArg).
func writerShape(file *ast.File, fn *ast.FuncDecl, helpers []string, packageNames map[string]bool) bool {
	if fn.Body == nil || len(fn.Body.List) != 1 {
		return false
	}
	stmt, ok := fn.Body.List[0].(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := stmt.X.(*ast.CallExpr)
	if !ok || call.Ellipsis.IsValid() {
		return false
	}
	if helper, ok := call.Fun.(*ast.Ident); !ok || !slices.Contains(helpers, helper.Name) {
		return false
	}
	dot := slices.ContainsFunc(file.Imports, func(spec *ast.ImportSpec) bool { return spec.Name != nil && spec.Name.Name == "." })
	params := map[string]bool{}
	for _, field := range fn.Type.Params.List {
		for _, name := range field.Names {
			params[name.Name] = true
		}
	}
	// A key that names nothing the file can see as a value is a field's
	// name: the literal is a struct's.
	field := func(name string) bool {
		return !dot && !params[name] && !packageNames[name] && types.Universe.Lookup(name) == nil
	}
	for _, arg := range call.Args {
		if !writerArg(arg, field) {
			return false
		}
	}
	return true
}

// writerArg reports whether evaluating an argument a writer hands its
// helper cannot fail, whatever the init function passed: a name, a
// literal, or a composite literal of a named type whose every element is a
// field (by a name field accepts) set to such an argument. An index, a
// slice, a dereference, a selector, an operator, a conversion or a call is
// refused: a registry-only init function is run only by the readers' tests
// and one probe per binary, so a writer that could fail at start would fail
// every other test of those binaries unseen.
func writerArg(e ast.Expr, field func(string) bool) bool {
	switch x := e.(type) {
	case *ast.Ident, *ast.BasicLit:
		return true
	case *ast.CompositeLit:
		switch x.Type.(type) {
		case *ast.Ident, *ast.SelectorExpr:
		default:
			return false
		}
		for _, element := range x.Elts {
			pair, ok := element.(*ast.KeyValueExpr)
			if !ok {
				return false
			}
			key, ok := pair.Key.(*ast.Ident)
			if !ok || !field(key.Name) || !writerArg(pair.Value, field) {
				return false
			}
		}
		return true
	}
	return false
}

// packageLevelNames returns the names the files of a package, test files
// left out, declare at its top level.
func packageLevelNames(files map[string][]byte, names []string) map[string]bool {
	declared := map[string]bool{}
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), name, files[name], parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		for _, decl := range parsed.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil {
					declared[d.Name.Name] = true
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch sp := spec.(type) {
					case *ast.ValueSpec:
						for _, n := range sp.Names {
							declared[n.Name] = true
						}
					case *ast.TypeSpec:
						declared[sp.Name.Name] = true
					}
				}
			}
		}
	}
	return declared
}
