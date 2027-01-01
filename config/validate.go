// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"fmt"
	"go/token"
	"maps"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/mod/module"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// validator checks the file's keys and turns them into a config; err is
// the first refusal, which names the key.
type validator struct {
	name string
	err  error
}

// refuse keeps the first refusal.
func (v *validator) refuse(key, format string, args ...any) {
	if v.err == nil {
		v.err = fail.Newf(entry.CodeUsage, "the config %s is refused: %s %s", v.name, key, fmt.Sprintf(format, args...))
	}
}

// patternKind says which forms a pattern may take beside a file.
type patternKind int

const (
	// anyPattern is a file, "<dir>/" or "**/<name>".
	anyPattern patternKind = iota
	// filePattern is a file and nothing else.
	filePattern
	// prefixPattern is any pattern, or the start of a file's path with a
	// closing "*" (shared[].paths, related.sources).
	prefixPattern
)

// pattern checks a pattern of the given kind.
func (v *validator) pattern(key string, p text, kind patternKind) string {
	s := string(p)
	switch {
	case s == "":
		v.refuse(key, "is empty")
	case strings.HasPrefix(s, "/"):
		v.refuse(key, "is %q, an absolute path: a pattern is a path under the root", s)
	case strings.Contains(s, `\`):
		v.refuse(key, "is %q: a pattern separates its elements by /, never by a backslash", s)
	case hasDotDot(s):
		v.refuse(key, "is %q: a pattern holds no .. element", s)
	case strings.HasPrefix(s, "**/"):
		name := s[3:]
		if kind == filePattern {
			v.refuse(key, "is %q: a file is wanted here, not **/<name>", s)
		} else if name == "" || strings.ContainsAny(name, "/*") {
			v.refuse(key, "is %q: **/ is followed by a file's name, with no / and no *", s)
		}
	case strings.Contains(s, "*"):
		if kind != prefixPattern || strings.Count(s, "*") != 1 || !strings.HasSuffix(s, "*") {
			v.refuse(key, "is %q: a * stands only at the end of a path of shared[].paths and related.sources, or in **/<name>", s)
		}
	case kind == filePattern && strings.HasSuffix(s, "/"):
		v.refuse(key, "is %q, which ends in /: a file is wanted here", s)
	case path.Clean(strings.TrimSuffix(s, "/")) != strings.TrimSuffix(s, "/"):
		v.refuse(key, "is %q, not a clean path", s)
	}
	return s
}

// excepts checks the except list of a fullRun rule: globs of path.Match,
// each matched against a file's name where it holds no /, else against
// the file's path under the rule's directory. Only a rule of a directory
// has files to leave out.
func (v *validator) excepts(key string, r fullRunKeys) []string {
	if len(r.Except) == 0 {
		return nil
	}
	if !strings.HasSuffix(string(r.Path), "/") || strings.HasPrefix(string(r.Path), "**/") {
		v.refuse(key+".except", "is set on %q: only a rule of a directory (<dir>/) has files to leave out", string(r.Path))
	}
	for i, p := range r.Except {
		at := fmt.Sprintf("%s.except[%d]", key, i)
		s := string(p)
		_, err := path.Match(s, "")
		switch {
		case s == "":
			v.refuse(at, "is empty")
		case strings.HasPrefix(s, "/") || strings.HasSuffix(s, "/"):
			v.refuse(at, "is %q: a glob of a file under the rule's directory, without a leading or a closing /", s)
		case strings.Contains(s, `\`):
			v.refuse(at, "is %q: a glob separates its elements by /, never by a backslash", s)
		case strings.Contains(s, "**"):
			v.refuse(at, "is %q: ** is no glob here; a glob without a / matches a file's name in any directory under the rule's", s)
		case err != nil:
			v.refuse(at, "is %q: %v", s, err)
		case hasDotDot(s) || s == "." || path.Clean(s) != s:
			v.refuse(at, "is %q, not a clean path", s)
		}
	}
	return texts(r.Except)
}

// once checks the once of a fullRun rule: it is refused where it could never
// spare a run.
func (v *validator) once(key string, r fullRunKeys) bool {
	switch {
	case r.Once && r.RecordingOnly:
		v.refuse(key+".once", "is true beside recordingOnly: only the plan of a recording reads such a rule, and a recording rests on no earlier run")
	case r.Once && (r.Path == "go.work" || r.Path == "go.work.sum"):
		v.refuse(key+".once", "is true on %s, for which a built-in rule runs every test each time: the file decides what the tests are built from", string(r.Path))
	}
	return r.Once
}

// gateOnly checks the mark of a rule whose path the gate alone reads. A
// recording reads what a built-in rule names, and the selector's own code
// is the recorder's too.
func (v *validator) gateOnly(key string, r fullRunKeys) bool {
	switch {
	case !r.GateOnly:
	case r.RecordingOnly:
		v.refuse(key+".gateOnly", "is true beside recordingOnly: a path is read by the gate alone or by the recording alone")
	case r.Selector:
		v.refuse(key+".gateOnly", "is true beside selector: the recorder is built from the selector's own code")
	case slices.ContainsFunc(testimpact.BuiltinFullRun(), func(rule testimpact.Rule) bool { return rule.Pattern == string(r.Path) }):
		v.refuse(key+".gateOnly", "is true on %s, for which a built-in rule runs every test: a recording reads it too", string(r.Path))
	}
	return r.GateOnly
}

// marksTheRecording refuses a mark gateOnly that says of the recording's own
// workflow that the gate alone reads it: a marked rule takes the file, and
// none without the mark does. It runs after the github section, which names
// the workflow.
func (v *validator) marksTheRecording(cfg *testimpact.Config) {
	workflow, marked := cfg.GitHub.MapWorkflow, -1
	for i, rule := range cfg.FullRun {
		switch {
		case !rule.Takes(workflow):
		case !rule.GateOnly:
			return
		case marked < 0:
			marked = i
		}
	}
	if marked >= 0 {
		v.refuse(fmt.Sprintf("fullRun[%d].gateOnly", marked), "is true on %s, which takes the recording's own workflow (github.mapWorkflow, %s): the recording reads it", cfg.FullRun[marked].Pattern, workflow)
	}
}

// patterns checks a list of patterns.
func (v *validator) patterns(key string, list []text, kind patternKind) []string {
	for i, p := range list {
		v.pattern(fmt.Sprintf("%s[%d]", key, i), p, kind)
	}
	return texts(list)
}

// dir checks a directory under the root: no closing slash, no star.
func (v *validator) dir(key string, d text) string {
	s := string(d)
	switch {
	case s == "":
		v.refuse(key, "is empty")
	case strings.HasPrefix(s, "/") || strings.Contains(s, `\`) || hasDotDot(s):
		v.refuse(key, "is %q: a directory under the root, its elements separated by /, with no .. element", s)
	case strings.HasSuffix(s, "/") || strings.Contains(s, "*") || path.Clean(s) != s:
		v.refuse(key, "is %q: a directory is a clean path without a closing / or a *", s)
	}
	return s
}

// dirs checks a list of directories.
func (v *validator) dirs(key string, list []text) []string {
	for i, d := range list {
		v.dir(fmt.Sprintf("%s[%d]", key, i), d)
	}
	return texts(list)
}

// element checks one element of a path: a name with no /.
func (v *validator) element(key string, n text) string {
	s := string(n)
	if s == "" || s == "." || s == ".." || strings.ContainsAny(s, `/\*`) {
		v.refuse(key, "is %q: one element of a path is wanted, with no / and no *", s)
	}
	return s
}

// elements checks a list of path elements.
func (v *validator) elements(key string, list []text) []string {
	for i, n := range list {
		v.element(fmt.Sprintf("%s[%d]", key, i), n)
	}
	return texts(list)
}

// nonEmpty checks a text that must say something.
func (v *validator) nonEmpty(key string, t text) string {
	if strings.TrimSpace(string(t)) == "" {
		v.refuse(key, "is empty")
	}
	return string(t)
}

// why checks a reason, which reaches the plan as "<file> changed: <why>".
func (v *validator) why(key string, t text) string {
	if strings.TrimSpace(string(t)) == "" {
		v.refuse(key, "is empty: say what the path decides, for the plan names it")
	}
	return string(t)
}

// funcKey checks a function's key, "<file>#<Func>" or
// "<file>#<Type.Method>".
func (v *validator) funcKey(key string, k text) string {
	s := string(k)
	file, fn, ok := strings.Cut(s, "#")
	valid := ok && file != "" && !strings.ContainsAny(file, `*\#`) && !strings.HasPrefix(file, "/") && !strings.HasSuffix(file, "/") && !hasDotDot(file) && path.Clean(file) == file
	if valid {
		parts := strings.Split(fn, ".")
		valid = len(parts) <= 2
		for _, part := range parts {
			valid = valid && token.IsIdentifier(part)
		}
	}
	if !valid {
		v.refuse(key, "is %q: a function is named <file>#<Func> or <file>#<Type.Method>", s)
	}
	return s
}

// funcKeys checks a list of function keys.
func (v *validator) funcKeys(key string, list []text) []string {
	for i, k := range list {
		v.funcKey(fmt.Sprintf("%s[%d]", key, i), k)
	}
	return texts(list)
}

// envName checks the name of an environment variable.
func (v *validator) envName(key string, t text) string {
	s := string(t)
	valid := s != ""
	for i, c := range s {
		valid = valid && (c == '_' || c >= 'A' && c <= 'Z' || i > 0 && c >= '0' && c <= '9')
	}
	if !valid {
		v.refuse(key, "is %q: an environment variable's name matches [A-Z_][A-Z0-9_]*", s)
	}
	return s
}

// digest checks a digest of a function's body: 12 lower-case hex digits.
func (v *validator) digest(key string, t text) string {
	s := string(t)
	valid := len(s) == 12
	for _, c := range s {
		valid = valid && (c >= '0' && c <= '9' || c >= 'a' && c <= 'f')
	}
	if !valid {
		v.refuse(key, "is %q: a digest is 12 lower-case hex digits", s)
	}
	return s
}

// hasDotDot reports whether a slash-separated path has a .. element.
func hasDotDot(s string) bool {
	for _, part := range strings.Split(s, "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

// config checks every key of the file and returns the config it says,
// with the neutral defaults for the keys it leaves out.
func (v *validator) config(f *fileKeys) testimpact.Config {
	cfg := Neutral()
	if f.Version == nil || *f.Version != Version {
		got := "missing"
		if f.Version != nil {
			got = fmt.Sprint(*f.Version)
		}
		v.refuse("version", "is %s: this selector reads version: %d", got, Version)
	}
	if p := string(f.Module.Prefix); p != "" {
		if !strings.HasSuffix(p, "/") || strings.HasPrefix(p, "/") || strings.ContainsAny(p, " \t\\") || p == "/" {
			v.refuse("module.prefix", "is %q: an import path that ends in /, which each module's directory follows", p)
		}
		cfg.ModulePrefix = p
	}
	if len(f.Module.Paths) > 0 {
		cfg.ModulePaths = map[string]string{}
		// In the order of the directories, so that the first refusal is the
		// same each time. Resolve holds each to the module's go.mod.
		for _, dir := range slices.Sorted(maps.Keys(f.Module.Paths)) {
			key := "module.paths." + string(dir)
			p := string(f.Module.Paths[dir])
			if err := module.CheckImportPath(p); err != nil {
				v.refuse(key, "is not the module's import path: %v", err)
			}
			cfg.ModulePaths[v.dir(key, dir)] = p
		}
	}
	for i, r := range f.FullRun {
		key := fmt.Sprintf("fullRun[%d]", i)
		cfg.FullRun = append(cfg.FullRun, testimpact.Rule{
			Pattern: v.pattern(key+".path", r.Path, anyPattern), Why: v.why(key+".why", r.Why),
			Selector: r.Selector, RecordingOnly: r.RecordingOnly, GateOnly: v.gateOnly(key, r), Except: v.excepts(key, r), Once: v.once(key, r),
		})
	}
	for i, t := range f.Tooling {
		key := fmt.Sprintf("tooling[%d]", i)
		cfg.Tooling = append(cfg.Tooling, testimpact.Tool{
			Path: v.pattern(key+".path", t.Path, anyPattern), Package: v.dir(key+".package", t.Package), Why: v.why(key+".why", t.Why),
		})
	}
	for i, s := range f.Shared {
		key := fmt.Sprintf("shared[%d]", i)
		if len(s.Paths) == 0 {
			v.refuse(key+".paths", "is empty: name the files whose change reaches the package's tests")
		}
		cfg.Shared = append(cfg.Shared, testimpact.Share{
			Paths: v.patterns(key+".paths", s.Paths, prefixPattern), Package: v.dir(key+".package", s.Package),
			Entry: v.funcKey(key+".entry", s.Entry), Builders: v.funcKeys(key+".builders", s.Builders), Why: v.why(key+".why", s.Why),
			Held: s.Held,
		})
		if s.Held && (f.Kit == nil || f.Kit.Hold == nil) {
			v.refuse(key+".held", "is true without kit.hold: only the kit's holder builds a held fixture")
		}
	}
	for i, r := range f.Registries {
		cfg.Registries = append(cfg.Registries, v.registry(fmt.Sprintf("registries[%d]", i), r))
	}
	for i, k := range f.Keyed {
		key := fmt.Sprintf("keyedEmbeds[%d]", i)
		if len(k.Paths) == 0 {
			v.refuse(key+".paths", "is empty: name the embedded files whose keys the code names")
		}
		cfg.KeyedEmbeds = append(cfg.KeyedEmbeds, testimpact.KeyedEmbed{
			Paths: v.patterns(key+".paths", k.Paths, anyPattern), Every: v.funcKeys(key+".every", k.Every), Why: v.why(key+".why", k.Why),
		})
	}
	switch testimpact.OtherFiles(f.OtherFiles) {
	case "":
	case testimpact.OtherFilesFull, testimpact.OtherFilesReached:
		cfg.OtherFiles = testimpact.OtherFiles(f.OtherFiles)
	default:
		v.refuse("otherFiles", "is %q: it is full or reached", string(f.OtherFiles))
	}
	cfg.Quiet = v.patterns("quiet", f.Quiet, anyPattern)
	v.build(f, &cfg)
	v.variants(f, &cfg)
	v.generated(f, &cfg)
	v.database(f, &cfg)
	if f.Kit != nil {
		cfg.Kit = v.kit(f.Kit)
	}
	if f.Nx != nil {
		cfg.Nx = v.nx(f.Nx)
	}
	if f.Related != nil {
		cfg.Related = v.related(f.Related)
	}
	v.gitHub(f, &cfg)
	v.marksTheRecording(&cfg)
	if f.Names.Gate != "" {
		cfg.Names.Gate = v.nonEmpty("names.gate", f.Names.Gate)
	}
	if f.Record.MaxAutoLanes != nil {
		if *f.Record.MaxAutoLanes < 1 {
			v.refuse("record.maxAutoLanes", "is %d: a recording runs at least 1 test at one time", *f.Record.MaxAutoLanes)
		}
		cfg.Record.MaxAutoLanes = *f.Record.MaxAutoLanes
	}
	if f.Trust != nil {
		v.trust(f.Trust, &cfg)
	}
	return cfg
}

// registry checks one registry.
func (v *validator) registry(key string, r registryKeys) testimpact.Registry {
	if !token.IsIdentifier(string(r.Var)) {
		v.refuse(key+".var", "is %q: the name of a package-level variable", string(r.Var))
	}
	if len(r.Writers) == 0 {
		v.refuse(key+".writers", "is empty: name the exported functions an init function registers by")
	}
	for i, w := range r.Writers {
		if !token.IsIdentifier(string(w)) || !token.IsExported(string(w)) {
			v.refuse(fmt.Sprintf("%s.writers[%d]", key, i), "is %q: a writer is an exported function's name", string(w))
		}
	}
	for i, h := range r.Helpers {
		if !token.IsIdentifier(string(h)) || token.IsExported(string(h)) {
			v.refuse(fmt.Sprintf("%s.helpers[%d]", key, i), "is %q: a helper is an unexported function's name", string(h))
		}
	}
	if len(r.Readers) == 0 {
		v.refuse(key+".readers", "is empty: name the functions that read the registry")
	}
	onCall := r.Acts == "on-call"
	switch {
	case onCall && r.Enumerators == nil:
		v.refuse(key+".enumerators", "is missing: name the functions that go through the entries or their names, or [] for none")
	case r.Acts != "" && r.Acts != "at-start" && !onCall:
		v.refuse(key+".acts", "is %q: the entries act at-start or on-call", string(r.Acts))
	case !onCall && r.Enumerators != nil:
		v.refuse(key+".enumerators", "is given where the entries act at start: every reader's tests see them")
	}
	return testimpact.Registry{
		Package: v.dir(key+".package", r.Package), Var: string(r.Var), Writers: texts(r.Writers), Helpers: texts(r.Helpers),
		Readers: v.funcKeys(key+".readers", r.Readers), OnCall: onCall, Enumerators: v.funcKeys(key+".enumerators", r.Enumerators), Why: v.why(key+".why", r.Why),
	}
}

// build checks the build section.
func (v *validator) build(f *fileKeys, cfg *testimpact.Config) {
	switch testimpact.Constraints(f.Build.Constraints) {
	case "":
	case testimpact.ConstraintsAll, testimpact.ConstraintsGate:
		cfg.Build.Constraints = testimpact.Constraints(f.Build.Constraints)
	default:
		v.refuse("build.constraints", "is %q: it is all or gate", string(f.Build.Constraints))
	}
	cfg.Build.Cgo = f.Build.Cgo
	for i, tag := range f.Build.Tags {
		if tag == "" || strings.ContainsAny(string(tag), " \t,") {
			v.refuse(fmt.Sprintf("build.tags[%d]", i), "is %q: one build tag, with no space or comma", string(tag))
		}
	}
	cfg.Build.Tags = texts(f.Build.Tags)
}

// variants checks the variants: each a name of its own, and the build tags
// or the environment variables that make its pass another than the plain
// one. The functions by which a test meets that (metBy) come with why no test
// meets it otherwise.
func (v *validator) variants(f *fileKeys, cfg *testimpact.Config) {
	names := map[string]bool{}
	for i, variant := range f.Variants {
		key := fmt.Sprintf("variants[%d]", i)
		name := string(variant.Name)
		valid := name != "" && name[0] >= 'a' && name[0] <= 'z'
		for _, c := range name {
			valid = valid && (c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-')
		}
		switch {
		case !valid:
			v.refuse(key+".name", "is %q: a variant's name is lower-case letters, digits and -, and starts with a letter", name)
		case names[name]:
			v.refuse(key+".name", "is %q, which an earlier variant has", name)
		}
		names[name] = true
		if len(variant.Tags) == 0 && len(variant.Env) == 0 {
			v.refuse(key, "has no tags and no env: a variant without either is the plain pass")
		}
		for j, tag := range variant.Tags {
			if tag == "" || strings.ContainsAny(string(tag), " \t,") {
				v.refuse(fmt.Sprintf("%s.tags[%d]", key, j), "is %q: one build tag, with no space or comma", string(tag))
			}
		}
		var env []string
		for j, name := range variant.Env {
			env = append(env, v.envName(fmt.Sprintf("%s.env[%d]", key, j), name))
		}
		metBy := v.funcKeys(key+".metBy", variant.MetBy)
		switch said := strings.TrimSpace(string(variant.Why)) != ""; {
		case len(metBy) > 0 && !said:
			v.refuse(key+".why", "is empty: say why a test meets what the variant changes by the functions of metBy alone")
		case len(metBy) == 0 && said:
			v.refuse(key+".metBy", "is empty, and why is given: name the functions by which a test meets what the variant changes")
		}
		cfg.Variants = append(cfg.Variants, testimpact.Variant{Name: name, Tags: texts(variant.Tags), Env: env, MetBy: metBy, Why: string(variant.Why)})
	}
}

// generated checks the generated section.
func (v *validator) generated(f *fileKeys, cfg *testimpact.Config) {
	g := f.Generated
	cfg.Generated.Dirs = v.elements("generated.dirs", g.Dirs)
	cfg.Generated.From = v.patterns("generated.from", g.From, anyPattern)
	for i, part := range g.FromContaining {
		v.nonEmpty(fmt.Sprintf("generated.fromContaining[%d]", i), part)
	}
	cfg.Generated.FromContaining = texts(g.FromContaining)
	// "." names no directory the .proto files lie in: it says no more than a
	// config without the key, and no file's path begins with "./".
	if g.Proto.Root != "" && g.Proto.Root != "." {
		cfg.Generated.Proto.Root = v.dir("generated.proto.root", g.Proto.Root)
	}
	cfg.Generated.Proto.ImportsEvery = v.dirs("generated.proto.importsEvery", g.Proto.ImportsEvery)
	for i, s := range g.Proto.ServicesOnly {
		key := fmt.Sprintf("generated.proto.servicesOnly[%d]", i)
		cfg.Generated.Proto.ServicesOnly = append(cfg.Generated.Proto.ServicesOnly, testimpact.ServicesOnly{
			Function: v.funcKey(key+".function", s.Function), Why: v.why(key+".why", s.Why),
		})
	}
	if g.Sqlc != nil {
		cfg.Generated.Sqlc = v.sqlc(g.Sqlc)
	}
}

// sqlc checks the generated.sqlc section: sqlc's config files, and the
// keys of a fixed layout, each pair given whole or left out.
func (v *validator) sqlc(s *sqlcKeys) *testimpact.Sqlc {
	const key = "generated.sqlc"
	out := &testimpact.Sqlc{ConfigFiles: v.patterns(key+".configFiles", s.ConfigFiles, anyPattern)}
	for i, p := range out.ConfigFiles {
		if !strings.HasSuffix(p, "/") && !testimpact.SqlcConfigName(p) {
			v.refuse(fmt.Sprintf("%s.configFiles[%d]", key, i), "is %q: a config of sqlc is a .yaml, .yml or .json file", p)
		}
	}
	// pair checks two keys that are given together or not at all.
	pair := func(first, second string, a, b text) bool {
		if (a == "") != (b == "") {
			v.refuse(key, "sets one of %s and %s: set both, or neither", first, second)
		}
		return a != "" && b != ""
	}
	if pair("queries", "gen", s.Queries, s.Gen) {
		out.Queries, out.Gen = v.element(key+".queries", s.Queries), v.element(key+".gen", s.Gen)
	}
	if pair("configs", "configOut", s.Configs, s.ConfigOut) {
		if !strings.Contains(string(s.ConfigOut), "{name}") {
			v.refuse(key+".configOut", "is %q: it names the package a generator's file writes, {name} standing for the file's name", string(s.ConfigOut))
		}
		out.Configs, out.ConfigOut = v.dir(key+".configs", s.Configs), string(s.ConfigOut)
	}
	if pair("queriesPackage.from", "queriesPackage.to", s.QueriesPackage.From, s.QueriesPackage.To) {
		out.QueriesPackage = testimpact.Replace{
			From: v.nonEmpty(key+".queriesPackage.from", s.QueriesPackage.From),
			To:   v.nonEmpty(key+".queriesPackage.to", s.QueriesPackage.To),
		}
	}
	if len(out.ConfigFiles) == 0 && out.Queries == "" && out.Configs == "" && out.QueriesPackage.From == "" {
		v.refuse(key, "sets nothing: name sqlc's config files (configFiles), or the layout of the typed queries")
	}
	return out
}

// database checks the database section.
func (v *validator) database(f *fileKeys, cfg *testimpact.Config) {
	d := f.Database
	schema := cfg.Database.DefaultSchema
	cfg.Database = v.oneDatabase("database", databaseKindKeys{
		Roles: d.Roles, Migrations: d.Migrations, Fixtures: d.Fixtures, FixturesDir: d.FixturesDir,
		DefaultSchema: d.DefaultSchema, FilesMap: d.FilesMap, ArgumentFunctions: d.ArgumentFunctions,
	})
	if cfg.Database.DefaultSchema == "" {
		cfg.Database.DefaultSchema = schema
	}
	cfg.Database.SetupCode = v.patterns("database.setupCode", d.SetupCode, anyPattern)
	if len(d.Kinds) > 0 {
		cfg.Database.Kinds = map[string]*testimpact.Database{}
		for _, name := range slices.Sorted(maps.Keys(d.Kinds)) {
			key := "database.kinds." + string(name)
			if !kindName(string(name)) {
				v.refuse(key, "is %q: a kind's name matches [a-z0-9][a-z0-9_-]*, at most 64 characters, as the kit writes its catalog to <name>.json", string(name))
			}
			kind := databaseKindKeys{}
			if d.Kinds[name] != nil {
				kind = *d.Kinds[name]
			}
			one := v.oneDatabase(key, kind)
			if len(one.Migrations)+len(one.Fixtures)+len(one.Roles) == 0 {
				v.refuse(key, "names no migrations, fixtures or roles: a kind is known by its files")
			}
			cfg.Database.Kinds[string(name)] = &one
		}
	}
	if l := d.LegacySeed; l != nil {
		legacy := &testimpact.LegacySeed{Func: v.funcKey("database.legacySeed.func", l.Func), Ways: map[string]testimpact.SeedWay{}}
		if len(l.Ways) == 0 {
			v.refuse("database.legacySeed.ways", "is empty: name the blocks of each text of Seed by its sum")
		}
		for _, sum := range slices.Sorted(maps.Keys(l.Ways)) {
			way := l.Ways[sum]
			key := "database.legacySeed.ways." + string(sum)
			v.digest(key, sum)
			valid := way.Blocks >= 1 && way.Rows >= 0 && way.Rows < way.Blocks
			for _, block := range way.Other {
				valid = valid && block >= 0 && block < way.Blocks
			}
			if !valid {
				v.refuse(key, "is {blocks: %d, rows: %d, other: %v}: rows and other are blocks of the text, from 0 to blocks-1", way.Blocks, way.Rows, way.Other)
			}
			legacy.Ways[string(sum)] = testimpact.SeedWay{Blocks: way.Blocks, Rows: way.Rows, Other: append([]int(nil), way.Other...)}
		}
		cfg.Database.LegacySeed = legacy
	}
}

// oneDatabase checks the keys of one database, under key: the section's
// own, or a kind's.
func (v *validator) oneDatabase(key string, d databaseKindKeys) testimpact.Database {
	var out testimpact.Database
	out.Roles = v.patterns(key+".roles", d.Roles, filePattern)
	out.Migrations = v.patterns(key+".migrations", d.Migrations, anyPattern)
	out.Fixtures = v.patterns(key+".fixtures", d.Fixtures, anyPattern)
	if d.FixturesDir != "" {
		out.FixturesDir = v.dir(key+".fixturesDir", d.FixturesDir)
	}
	if d.DefaultSchema != "" {
		if strings.ContainsAny(string(d.DefaultSchema), ". \t\"") {
			v.refuse(key+".defaultSchema", "is %q: one schema's name", string(d.DefaultSchema))
		}
		out.DefaultSchema = string(d.DefaultSchema)
	}
	if d.FilesMap != nil {
		out.FilesMap = &testimpact.FilesMap{
			EmbeddedOpen:  v.funcKey(key+".filesMap.embeddedOpen", d.FilesMap.EmbeddedOpen),
			EmbeddedRoles: v.funcKey(key+".filesMap.embeddedRoles", d.FilesMap.EmbeddedRoles),
			Migrate:       v.funcKey(key+".filesMap.migrate", d.FilesMap.Migrate),
			Exclusive:     d.FilesMap.Exclusive,
		}
	}
	if len(d.ArgumentFunctions) > 0 {
		out.ArgumentFunctions = map[string]string{}
		// In the order of the names, so that the first refusal is the
		// same each time.
		for _, fn := range slices.Sorted(maps.Keys(d.ArgumentFunctions)) {
			v.nonEmpty(key+".argumentFunctions", fn)
			out.ArgumentFunctions[string(fn)] = v.digest(key+".argumentFunctions."+string(fn), d.ArgumentFunctions[fn])
		}
	}
	return out
}

// kindName reports whether a database kind's name is one: lower-case
// letters, digits, _ and -, starting with a letter or a digit, at most 64.
func kindName(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for i, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case i > 0 && (c == '_' || c == '-'):
		default:
			return false
		}
	}
	return true
}

// kit checks the kit section.
func (v *validator) kit(k *kitKeys) *testimpact.Kit {
	if string(k.Protocol) != testimpact.KitProtocol {
		v.refuse("kit.protocol", "is %q: this selector reads the kit protocol %s alone", string(k.Protocol), testimpact.KitProtocol)
	}
	kit := &testimpact.Kit{
		Protocol: string(k.Protocol), UseVar: testimpact.NeutralUseVar, CatalogVar: testimpact.NeutralCatalogVar,
		CatalogsVar: testimpact.NeutralCatalogsVar, SeedSource: string(k.SeedSource),
	}
	if k.UseVar != "" {
		kit.UseVar = v.envName("kit.useVar", k.UseVar)
	}
	if k.CatalogVar != "" {
		kit.CatalogVar = v.envName("kit.catalogVar", k.CatalogVar)
	}
	if k.CatalogsVar != "" {
		kit.CatalogsVar = v.envName("kit.catalogsVar", k.CatalogsVar)
	}
	if k.DirVar != "" {
		kit.DirVar = v.envName("kit.dirVar", k.DirVar)
	}
	if c := k.Copy; c != nil {
		if k.DirVar == "" {
			v.refuse("kit.copy", "is given without kit.dirVar: the kit is told the copy by that variable")
		}
		kit.Copy = &testimpact.KitCopy{
			From: v.dir("kit.copy.from", c.From), Dirs: v.elements("kit.copy.dirs", c.Dirs), Files: v.elements("kit.copy.files", c.Files),
		}
		if c.Requires != "" {
			kit.Copy.Requires = v.element("kit.copy.requires", c.Requires)
		}
	}
	if s := k.SeedFailure; s != nil {
		if s.Keep < 1 {
			v.refuse("kit.seedFailure.keep", "is %d: keep at least the fixture's own name", s.Keep)
		}
		kit.SeedFailure = &testimpact.SeedFailure{Prefix: v.nonEmpty("kit.seedFailure.prefix", s.Prefix), Keep: s.Keep}
	}
	if h := k.Hold; h != nil {
		kit.Hold = v.kitHold(h, kit)
	}
	if kit.SeedSource == "" {
		kit.SeedSource = testimpact.NeutralSeedSource
	}
	return kit
}

// kitHold checks the kit's hold, beside the kit's own variables: the
// holder's variable is none of them, its value can stand in an
// environment, and the start of its line holds no line end.
func (v *validator) kitHold(h *kitHoldKeys, kit *testimpact.Kit) *testimpact.KitHold {
	hold := &testimpact.KitHold{
		Var: v.envName("kit.hold.var", h.Var), Value: v.nonEmpty("kit.hold.value", h.Value), LinePrefix: v.nonEmpty("kit.hold.linePrefix", h.LinePrefix),
	}
	others := []struct{ key, name string }{{"kit.useVar", kit.UseVar}, {"kit.catalogVar", kit.CatalogVar}, {"kit.catalogsVar", kit.CatalogsVar}, {"kit.dirVar", kit.DirVar}}
	for _, other := range others {
		if hold.Var == other.name {
			v.refuse("kit.hold.var", "is %q, the variable of %s too: the handover needs a variable of its own", hold.Var, other.key)
		}
	}
	if h.CoverVar != "" {
		hold.CoverVar = v.envName("kit.hold.coverVar", h.CoverVar)
		for _, other := range append(others, struct{ key, name string }{"kit.hold.var", hold.Var}) {
			if hold.CoverVar == other.name {
				v.refuse("kit.hold.coverVar", "is %q, the variable of %s too: the holder's coverage needs a variable of its own", hold.CoverVar, other.key)
			}
		}
		if hold.CoverVar == "GOCOVERDIR" {
			v.refuse("kit.hold.coverVar", "is GOCOVERDIR, which the recorder sets itself: name a variable the holder reads only at its end")
		}
	}
	if strings.ContainsRune(hold.Value, 0) {
		v.refuse("kit.hold.value", "holds a NUL byte, which no environment variable's value can")
	}
	if strings.ContainsAny(hold.LinePrefix, "\r\n") {
		v.refuse("kit.hold.linePrefix", "is %q: the start of one line holds no line end", hold.LinePrefix)
	}
	return hold
}

// nx checks the nx section.
func (v *validator) nx(n *nxKeys) *testimpact.Nx {
	nx := &testimpact.Nx{ProjectFile: v.element("nx.projectFile", n.ProjectFile)}
	for i, input := range n.JobInputs {
		key := fmt.Sprintf("nx.jobInputs[%d]", i)
		nx.JobInputs = append(nx.JobInputs, testimpact.Rule{Pattern: v.pattern(key+".path", input.Path, anyPattern), Why: v.why(key+".why", input.Why)})
	}
	for i, input := range n.JudgedInputs {
		v.nonEmpty(fmt.Sprintf("nx.judgedInputs[%d]", i), input)
	}
	nx.JudgedInputs = texts(n.JudgedInputs)
	for i, project := range n.ImplicitDependencies {
		v.nonEmpty(fmt.Sprintf("nx.implicitDependencies[%d]", i), project)
	}
	nx.ImplicitDependencies = texts(n.ImplicitDependencies)
	for i, job := range n.TestsOnly {
		project, target, ok := strings.Cut(string(job), ":")
		if !ok || project == "" || target == "" {
			v.refuse(fmt.Sprintf("nx.testsOnly[%d]", i), "is %q: a job is <project>:<target>", string(job))
		}
	}
	nx.TestsOnly = texts(n.TestsOnly)
	return nx
}

// related checks the related section: what a service is, and how far a plan is
// narrowed to those that a change touches.
func (v *validator) related(r *relatedKeys) *testimpact.Related {
	related := &testimpact.Related{
		Sources: v.servicePatterns("related.sources", r.Sources), Tests: v.servicePatterns("related.tests", r.Tests),
		Except: v.elements("related.except", r.Except), Always: v.dirs("related.always", r.Always),
		Share: v.count("related.share", r.Share, 1, testimpact.NeutralCommonShare), WholeUpTo: testimpact.NeutralWholeUpTo,
	}
	for i, p := range related.Tests {
		v.testFolder(fmt.Sprintf("related.tests[%d]", i), p)
	}
	sources, tests := len(related.Sources), len(related.Tests)
	for _, name := range slices.Sorted(maps.Keys(r.Services)) {
		key := "related.services." + string(name)
		v.element(key, name)
		if slices.Contains(r.Except, name) {
			v.refuse(key, "is a name of related.except too: it is a service or it is none")
		}
		given := relatedService{}
		if r.Services[name] != nil {
			given = *r.Services[name]
		}
		if len(given.Sources)+len(given.Tests) == 0 {
			v.refuse(key, "names no sources and no tests: say what the patterns do not say of the service")
		}
		s := testimpact.Service{Sources: v.patterns(key+".sources", given.Sources, anyPattern), Tests: v.patterns(key+".tests", given.Tests, anyPattern)}
		for i, p := range s.Tests {
			v.testFolder(fmt.Sprintf("%s.tests[%d]", key, i), p)
		}
		if related.Services == nil {
			related.Services = map[string]testimpact.Service{}
		}
		related.Services[string(name)] = s
		sources, tests = sources+len(s.Sources), tests+len(s.Tests)
	}
	if sources == 0 {
		v.refuse("related.sources", "is empty: say where the code of a service lies, such as libs/%s/", testimpact.ServiceName)
	}
	if tests == 0 {
		v.refuse("related.tests", "is empty: say where the test packages of a service lie, such as e2e/%s/", testimpact.ServiceName)
	}
	if related.Share > 100 {
		v.refuse("related.share", "is %d: it is a share of the tests in percent, at most 100", related.Share)
	}
	if r.WholeUpTo != "" {
		related.WholeUpTo = v.duration("related.wholeUpTo", r.WholeUpTo)
	}
	return related
}

// servicePatterns checks patterns that hold the name of a service: a file, a folder
// with its closing slash, or the start of a file's path with a closing "*", with
// testimpact.ServiceName in it once. A "*" right after the name would leave open where
// the name ends.
func (v *validator) servicePatterns(key string, list []text) []string {
	for i, p := range list {
		at, s := fmt.Sprintf("%s[%d]", key, i), string(p)
		rest := strings.Replace(s, testimpact.ServiceName, "", 1)
		switch {
		case strings.Count(s, testimpact.ServiceName) != 1 || strings.ContainsAny(rest, "{}"):
			v.refuse(at, "is %q: a pattern of a service holds %s once, where the service's name stands", s, testimpact.ServiceName)
		case strings.HasPrefix(s, "**/"):
			v.refuse(at, "is %q: a pattern of a service starts at the root, not with **/", s)
		case strings.HasSuffix(s, testimpact.ServiceName+"*"):
			v.refuse(at, "is %q: nothing says where the name ends before the *", s)
		}
		v.pattern(at, p, prefixPattern)
	}
	return texts(list)
}

// testFolder checks that a pattern of test packages is one of a folder.
func (v *validator) testFolder(key, pattern string) {
	if !strings.HasSuffix(pattern, "/") || strings.HasPrefix(pattern, "**/") {
		v.refuse(key, "is %q: the folder of the test packages is wanted, with a closing /", pattern)
	}
}

// gitHub checks the github section.
func (v *validator) gitHub(f *fileKeys, cfg *testimpact.Config) {
	g := f.GitHub
	if g.Trunk != "" {
		cfg.GitHub.Trunk = v.nonEmpty("github.trunk", g.Trunk)
	}
	if g.MapWorkflow != "" {
		cfg.GitHub.MapWorkflow = v.pattern("github.mapWorkflow", g.MapWorkflow, filePattern)
	}
	if g.GateWorkflow != "" {
		cfg.GitHub.GateWorkflow = v.pattern("github.gateWorkflow", g.GateWorkflow, filePattern)
	}
	if g.MapArtifact != "" {
		cfg.GitHub.MapArtifact = v.nonEmpty("github.mapArtifact", g.MapArtifact)
	}
	if g.SelectionArtifact != "" {
		cfg.GitHub.SelectionArtifact = v.nonEmpty("github.selectionArtifact", g.SelectionArtifact)
	}
}

// trust checks the trust section, over the neutral values of cfg.Trust
// for what it leaves out. It runs after the github section: a mode that
// acts needs the trunk and both workflows.
func (v *validator) trust(t *trustKeys, cfg *testimpact.Config) {
	trust := &cfg.Trust
	switch testimpact.TrustMode(t.Mode) {
	case "":
	case testimpact.TrustOff, testimpact.TrustShadow, testimpact.TrustOn:
		trust.Mode = testimpact.TrustMode(t.Mode)
	default:
		v.refuse("trust.mode", "is %q: it is off, shadow or on", string(t.Mode))
	}
	if trust.Mode != testimpact.TrustOff {
		g := cfg.GitHub
		if g.Trunk == "" || g.MapWorkflow == "" || g.GateWorkflow == "" {
			v.refuse("trust.mode", "is %q, which needs github.trunk, github.mapWorkflow and github.gateWorkflow: the levels are moved by the trunk's recordings and the gate's runs", string(trust.Mode))
		}
	}
	switch testimpact.TrustScope(t.Scope) {
	case "":
	case testimpact.ScopeRepo, testimpact.ScopeModule:
		trust.Scope = testimpact.TrustScope(t.Scope)
	default:
		v.refuse("trust.scope", "is %q: it is repo or module", string(t.Scope))
	}
	// In the order of the rules' names, so that the first refusal is the
	// same each time.
	for _, name := range slices.Sorted(maps.Keys(t.Ladders)) {
		key := "trust.ladders." + string(name)
		rule := testimpact.RuleID(name)
		if known, ok := testimpact.LadderOf(rule); !ok {
			v.refuse(key, "names no rule with levels: the rules are %s", ruleList())
		} else {
			trust.Ladders[rule] = v.ladder(key, t.Ladders[name], known)
		}
	}
	trust.Common.Share = v.count("trust.common.share", t.Common.Share, 1, trust.Common.Share)
	if trust.Common.Share > 100 {
		v.refuse("trust.common.share", "is %d: it is a share of the tests in percent, at most 100", trust.Common.Share)
	}
	s := t.Shared
	n := s.Narrow
	trust.Shared.Narrow.Window = v.count("trust.shared.narrow.window", n.Window, 1, trust.Shared.Narrow.Window)
	trust.Shared.Narrow.MaxReachMisses = v.count("trust.shared.narrow.maxReachMisses", n.MaxReachMisses, 0, trust.Shared.Narrow.MaxReachMisses)
	trust.Shared.Narrow.FewRunners = v.count("trust.shared.narrow.fewRunners", n.FewRunners, 1, trust.Shared.Narrow.FewRunners)
	trust.Shared.Narrow.Step = v.count("trust.shared.narrow.step", n.Step, 1, trust.Shared.Narrow.Step)
	if n.Every != "" {
		trust.Shared.Narrow.Every = v.duration("trust.shared.narrow.every", n.Every)
	}
	trust.Shared.OnMiss = v.move("trust.shared.onMiss", s.OnMiss, trust.Shared.OnMiss, testimpact.MoveReset, testimpact.MoveStep)
	trust.Shared.Steps = v.count("trust.shared.steps", s.Steps, 1, trust.Shared.Steps)
	trust.Shared.RuleGap = v.move("trust.shared.ruleGap", s.RuleGap, trust.Shared.RuleGap, testimpact.MoveNone, testimpact.MoveStep, testimpact.MoveReset)
	if s.Cooldown != "" {
		trust.Shared.Cooldown = v.duration("trust.shared.cooldown", s.Cooldown)
	}
	p := t.PR
	trust.PR.Reds = v.count("trust.pr.reds", p.Reds, 1, trust.PR.Reds)
	trust.PR.OnRed = v.move("trust.pr.onRed", p.OnRed, trust.PR.OnRed, testimpact.MoveReset, testimpact.MoveStep)
	trust.PR.Steps = v.count("trust.pr.steps", p.Steps, 1, trust.PR.Steps)
	trust.PR.OnGreen = v.move("trust.pr.onGreen", p.OnGreen, trust.PR.OnGreen, testimpact.MoveStep, testimpact.MoveShared, testimpact.MoveStay)
	if p.Counts != nil {
		if len(*p.Counts) == 0 {
			v.refuse("trust.pr.counts", "is empty: name the failures that count as the pull request's own red (%s)", testimpact.CountTest)
		}
		for i, c := range *p.Counts {
			switch {
			case string(c) != testimpact.CountTest:
				v.refuse(fmt.Sprintf("trust.pr.counts[%d]", i), "is %q: the one failure that counts for now is %s", string(c), testimpact.CountTest)
			case slices.Contains((*p.Counts)[:i], c):
				v.refuse(fmt.Sprintf("trust.pr.counts[%d]", i), "is %q, which the list holds already", string(c))
			}
		}
		trust.PR.Counts = texts(*p.Counts)
	}
	trust.Checks.Rerun = v.count("trust.checks.rerun", t.Checks.Rerun, 0, trust.Checks.Rerun)
	switch testimpact.BaseCheck(t.Checks.Base) {
	case "":
	case testimpact.BaseKnown, testimpact.BaseOff:
		trust.Checks.Base = testimpact.BaseCheck(t.Checks.Base)
	default:
		v.refuse("trust.checks.base", "is %q: it is known or off", string(t.Checks.Base))
	}
}

// ladder checks a rule's ladder: the widest levels of the rule's known
// ladder, in their order and none left out, from the widest to the floor.
func (v *validator) ladder(key string, list []text, known []string) []string {
	if len(list) == 0 {
		v.refuse(key, "is empty: a ladder starts at the rule's widest level, %s", known[0])
		return known[:1:1]
	}
	levels := texts(list)
	for i, level := range levels {
		if !slices.Contains(known, level) {
			v.refuse(fmt.Sprintf("%s[%d]", key, i), "is %q, no level of the rule: its levels are %s, widest first", level, strings.Join(known, ", "))
			return levels
		}
	}
	switch {
	case levels[0] != known[0]:
		v.refuse(key, "starts at %s: a ladder starts at the rule's widest level, %s", levels[0], known[0])
	case len(levels) > len(known) || !slices.Equal(levels, known[:len(levels)]):
		v.refuse(key, "is %s: a ladder takes the rule's levels in their order, widest first, and skips none (%s)", strings.Join(levels, ", "), strings.Join(known, ", "))
	}
	return levels
}

// count checks a whole number of at least least; given is nil where the
// file leaves it out, and the value is then neutral.
func (v *validator) count(key string, given *int, least, neutral int) int {
	if given == nil {
		return neutral
	}
	if *given < least {
		v.refuse(key, "is %d: it is at least %d", *given, least)
	}
	return *given
}

// move checks a move that is one of the values allowed; "" keeps neutral.
func (v *validator) move(key string, t text, neutral testimpact.Move, allowed ...testimpact.Move) testimpact.Move {
	if t == "" {
		return neutral
	}
	if !slices.Contains(allowed, testimpact.Move(t)) {
		names := make([]string, len(allowed))
		for i, m := range allowed {
			names[i] = string(m)
		}
		v.refuse(key, "is %q: it is %s", string(t), strings.Join(names, ", "))
	}
	return testimpact.Move(t)
}

// durationUnits are the units a duration takes.
var durationUnits = map[byte]time.Duration{'m': time.Minute, 'h': time.Hour, 'd': 24 * time.Hour}

// duration checks a duration: a whole number of at least 1 and its unit, m, h
// or d, such as 30m, 24h or 7d.
func (v *validator) duration(key string, t text) time.Duration {
	s := string(t)
	refused := func() time.Duration {
		v.refuse(key, "is %q: a duration is a whole number of at least 1 and m, h or d, such as 24h or 7d", s)
		return 0
	}
	if len(s) < 2 {
		return refused()
	}
	unit, ok := durationUnits[s[len(s)-1]]
	digits := s[:len(s)-1]
	if !ok || strings.TrimLeft(digits, "0123456789") != "" {
		return refused()
	}
	n, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || n < 1 || n > math.MaxInt64/int64(unit) {
		return refused()
	}
	return time.Duration(n) * unit
}

// ruleList lists the rules that have levels, for a refusal.
func ruleList() string {
	var names []string
	for _, l := range testimpact.Rules() {
		names = append(names, string(l.Rule))
	}
	return strings.Join(names, ", ")
}
