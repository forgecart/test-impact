// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

// The typed queries of sqlc. sqlc generates Go packages from query files
// and schema files, as its config files say, and generated code is often
// not committed: a changed query file then changes no Go file of the tree
// under test, and no rule of Go code sees it. The rules here follow the
// change into what sqlc generates from it:
//
//   - a query file reaches the tests that executed its changed queries,
//     the methods of Queries of their names, in each package generated
//     from it; where one side holds no query (the file came, went or was
//     emptied), the tests that executed any function generated from it;
//   - a schema file reaches the tests that executed any function of each
//     package generated against it: a column it changes changes the
//     models and the queries that read them. What it does to the tests'
//     databases is for the database's rules to say;
//   - a config of sqlc reaches the tests that executed any function of
//     each package it generates, as either tree has it.
//
// Two things say which packages a file generates. The config's
// Sqlc.ConfigFiles name sqlc's own config files: each entry of each (sql
// of version 2, packages of version 1) lists its query files, its schema
// files and its packages (gen.go.out and codegen[].out, path of version
// 1), each path taken from the config's directory, as sqlc takes it. And
// the fixed layout of Sqlc.Queries and Sqlc.Gen, and of Sqlc.Configs and
// Sqlc.ConfigOut, says it by a file's path alone.
//
// Where a config of sqlc cannot be read, or the tree cannot be listed to
// find them, nothing says which packages a .sql file generates: a changed
// .sql file then makes the plan full, and the reason names the config.

// ListSource is a Source that also lists every file of the tree under
// test, by which the selection finds the configs of sqlc
// (Sqlc.ConfigFiles); ok is false when it could not list them. Where the
// config names configs of sqlc, with a Source that is none, or one that
// could not list, which code a .sql file generates is not known, and a
// changed .sql file makes the plan full.
type ListSource interface {
	Source
	List() (files []string, ok bool)
}

// SqlcConfigName reports whether file has the name of a config of sqlc:
// one ending in .yaml, .yml or .json.
func SqlcConfigName(file string) bool {
	return strings.HasSuffix(file, ".yaml") || strings.HasSuffix(file, ".yml") || strings.HasSuffix(file, ".json")
}

// sqlcFile reports whether file is a config of sqlc the config names
// (Sqlc.ConfigFiles): a .yaml, .yml or .json file a pattern matches, in no
// testdata directory, which holds fixtures and no package of the
// workspace.
func (c *Config) sqlcFile(file string) bool {
	sqlc := c.Generated.Sqlc
	if sqlc == nil || !SqlcConfigName(file) || !anyMatches(sqlc.ConfigFiles, file) {
		return false
	}
	return !inTestdata(file)
}

// inTestdata reports whether file lies in a testdata directory, which the
// go command leaves out: it holds fixtures the tests read, no package of
// the workspace and nothing code is generated from.
func inTestdata(file string) bool {
	return slices.Contains(strings.Split(path.Dir(file), "/"), "testdata")
}

// sqlcEntry is an entry of a config of sqlc: the paths of its query files
// and of its schema files, and the directories of its Go packages, each
// from the root.
type sqlcEntry struct {
	queries, schema, outs []string
	// made is that of outs which sqlc's own generator of Go code writes, "" for
	// none, and models the directory it writes the models into where that is
	// another package (output_models_path). types are the import paths of the
	// packages that the code may take a type from by the config: those that its
	// overrides name and those for every entry, and the one of the models. untold
	// says why these cannot be told.
	made, models string
	types        []string
	untold       string
}

// sqlcState is what a selection read of the configs of sqlc (typed).
type sqlcState struct {
	// entries are the entries of each config, of both its versions.
	entries map[string][]sqlcEntry
	// broken says why each config that cannot be read cannot.
	broken map[string]string
	// problem says why which code a .sql file generates is not known; ""
	// when every config was read.
	problem string
}

// reads reports whether an entry of a config of sqlc reads file as a
// query file, and whether one reads it as a schema file.
func (st *sqlcState) reads(file string) (query, schema bool) {
	for _, entries := range st.entries {
		for _, e := range entries {
			query = query || sqlcReads(e.queries, file)
			schema = schema || sqlcReads(e.schema, file)
		}
	}
	return query, schema
}

// typed reads the configs of sqlc the config names, once: those of the
// tree under test, and those the change or the files since the map's
// commit hold, in the map's commit too. Elsewhere the two trees have the
// same config.
func (s *selection) typed() *sqlcState {
	if s.read.sqlc != nil {
		return s.read.sqlc
	}
	st := &sqlcState{entries: map[string][]sqlcEntry{}, broken: map[string]string{}}
	s.read.sqlc = st
	if sqlc := s.in.Config.Generated.Sqlc; sqlc == nil || len(sqlc.ConfigFiles) == 0 {
		return st
	}
	changed := map[string]bool{}
	for _, c := range append(slices.Clone(s.in.Changes), s.in.Since...) {
		if s.in.Config.sqlcFile(c.Path) {
			changed[c.Path] = true
		}
	}
	configs := maps.Clone(changed)
	var files []string
	lister, ok := s.in.Source.(ListSource)
	if ok {
		files, ok = lister.List()
	}
	if !ok {
		st.problem = "the files of the tree could not be listed to find the configs of sqlc (generated.sqlc.configFiles)"
	}
	for _, file := range files {
		if s.in.Config.sqlcFile(file) {
			configs[file] = true
		}
	}
	for _, file := range slices.Sorted(maps.Keys(configs)) {
		versions := [][]byte{s.in.Source.New(file)}
		if changed[file] {
			versions = append(versions, s.in.Source.Old(file))
		}
		for _, data := range versions {
			if data == nil {
				continue
			}
			entries, err := readSqlcConfig(file, data)
			if err != nil {
				if st.broken[file] == "" {
					st.broken[file] = err.Error()
				}
				if st.problem == "" {
					st.problem = "the config of sqlc " + file + " cannot be read (" + err.Error() + ")"
				}
				continue
			}
			st.entries[file] = append(st.entries[file], entries...)
		}
	}
	return st
}

// sqlcListed reports whether a rule of the typed queries says what file
// reaches (unlisted): it is a config of sqlc, a query file of one of their
// entries or, while a config cannot be read, any .sql file. A schema file
// is none: what it does to the tests' databases is for the database's
// rules to say.
func (s *selection) sqlcListed(file string) bool {
	if s.in.Config.sqlcFile(file) {
		return true
	}
	if !strings.HasSuffix(file, ".sql") {
		return false
	}
	st := s.typed()
	query, _ := st.reads(file)
	return query || st.problem != ""
}

// sqlcSource reports whether code is generated from file by a config of
// sqlc: it is one, or a query or schema file of one of their entries.
func (s *selection) sqlcSource(file string) bool {
	if s.in.Config.sqlcFile(file) {
		return true
	}
	if !strings.HasSuffix(file, ".sql") {
		return false
	}
	query, schema := s.typed().reads(file)
	return query || schema
}

// typedQueries applies the rules of the typed queries to a changed file,
// and reports whether it reached a test. A .sql file whose generated code
// is not known, and a config of sqlc that cannot be read, make the plan
// full.
func (s *selection) typedQueries(c Change, plan *Plan) bool {
	sqlc := s.in.Config.Generated.Sqlc
	if sqlc == nil {
		return false
	}
	reached := false
	if gen, ok := s.in.Config.sqlcConfig(c.Path); ok {
		reached = s.generatedBy(gen, c.Path)
	}
	if s.in.Config.sqlcFile(c.Path) {
		st := s.typed()
		if why, broken := st.broken[c.Path]; broken {
			plan.Full = append(plan.Full, c.Path+" changed: a config of sqlc that cannot be read ("+why+"): which code it generates is not known")
			return true
		}
		var outs []string
		for _, e := range st.entries[c.Path] {
			outs = append(outs, e.outs...)
		}
		for _, out := range sortedSet(outs) {
			reached = s.generatedBy(out, c.Path) || reached
		}
	}
	if !strings.HasSuffix(c.Path, ".sql") {
		return reached
	}
	var queryOuts, schemaOuts []string
	if s.in.Config.queryFile(c.Path) {
		queryOuts = append(queryOuts, path.Dir(path.Dir(c.Path))+"/"+sqlc.Gen)
	}
	if len(sqlc.ConfigFiles) > 0 {
		st := s.typed()
		if st.problem != "" {
			plan.Full = append(plan.Full, c.Path+" changed: "+st.problem+", so which code is generated from it is not known")
			return true
		}
		for _, entries := range st.entries {
			for _, e := range entries {
				if sqlcReads(e.queries, c.Path) {
					queryOuts = append(queryOuts, e.outs...)
				}
				if sqlcReads(e.schema, c.Path) {
					schemaOuts = append(schemaOuts, e.outs...)
				}
			}
		}
	}
	if len(queryOuts) > 0 {
		before, after := Queries(s.in.Source.Old(c.Path)), Queries(s.judged(c.Path))
		for _, out := range sortedSet(queryOuts) {
			reached = s.queriesOf(c.Path, out, before, after) || reached
		}
	}
	for _, out := range sortedSet(schemaOuts) {
		reached = s.pickFuncs(s.ix.byDir[out], func(string) string {
			return "executed a typed query of " + out + ", generated against the schema " + c.Path + ", which changed"
		}) || reached
	}
	return reached
}

// generatedBy picks the tests that executed a function of the package of
// typed queries in out, which the changed config file generates.
func (s *selection) generatedBy(out, file string) bool {
	return s.pickFuncs(s.ix.byDir[out], func(string) string {
		return "executed a typed query of " + out + ", generated by " + file + ", which changed"
	})
}

// queriesOf picks the tests that executed the typed queries sqlc generates
// from a changed query file into the package in out, the file's queries
// before and after the change by name: each query that changed, by its
// method of Queries, wherever in the package sqlc writes it (into the file
// named after the query file, or into that of the batches or the copies).
// Where one side holds no query (the file came, went or was emptied), every
// function generated from the file: those of the files named after it,
// and the methods of its queries.
func (s *selection) queriesOf(file, out string, before, after map[string]string) bool {
	whole := len(before) == 0 || len(after) == 0
	name := path.Base(file)
	reached := false
	for _, at := range s.ix.byDir[out] {
		key := s.in.Map.Funcs[at]
		generated, fn := splitKey(key)
		query, method := strings.CutPrefix(fn, "Queries.")
		was, wasThere := before[query]
		is, isThere := after[query]
		ofFile := method && (wasThere || isThere)
		switch {
		case whole && (ofFile || strings.HasPrefix(path.Base(generated), name)):
			reached = s.byExecution(func() bool {
				return s.pickFuncs([]int{at}, func(key string) string {
					return "executed " + show(key) + ", generated from " + file + ", which was added, removed or emptied"
				})
			}) || reached
		case !whole && ofFile && (wasThere != isThere || was != is):
			reached = s.byExecution(func() bool {
				return s.pickKey(key, "executed the query "+query+" of "+file+", which changed")
			}) || reached
		}
	}
	return reached
}

// sqlcReads reports whether sqlc reads file for one of the paths, as it
// reads them: a path names a file, or a directory whose files it reads and
// not those of the directories below; a path that holds *, ?, [ or ] is a
// pattern of either. Only a .sql file counts, and neither a hidden one nor
// a down migration (.down.sql).
func sqlcReads(paths []string, file string) bool {
	name := path.Base(file)
	if !strings.HasSuffix(name, ".sql") || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".down.sql") {
		return false
	}
	dir := path.Dir(file)
	for _, p := range paths {
		if !strings.ContainsAny(p, "*?[]") {
			if p == file || p == dir {
				return true
			}
			continue
		}
		if matched, _ := path.Match(p, file); matched {
			return true
		}
		if matched, _ := path.Match(p, dir); matched {
			return true
		}
	}
	return false
}

// readSqlcConfig reads a config of sqlc of version 1 or 2: as JSON for a
// .json file, as YAML otherwise. Each path is taken from the config's
// directory, as sqlc takes it; one outside the root (absolute, or above it)
// names no file of the tree and is left out. A config that does not parse,
// of another version, or with a value of the wrong kind where a path or an
// entry is read, is an error.
func readSqlcConfig(file string, data []byte) ([]sqlcEntry, error) {
	var doc any
	var err error
	if strings.HasSuffix(file, ".json") {
		err = json.Unmarshal(data, &doc)
	} else {
		err = yaml.Unmarshal(data, &doc)
	}
	if err != nil {
		return nil, err
	}
	top, ok := doc.(map[string]any)
	if !ok {
		return nil, errors.New("it holds no mapping")
	}
	list := "sql"
	switch version := top["version"]; fmt.Sprint(version) {
	case "1":
		list = "packages"
	case "2":
	case "<nil>":
		return nil, errors.New("it names no version")
	default:
		return nil, fmt.Errorf("its version is %v: sqlc reads 1 and 2", version)
	}
	r := &sqlcReader{dir: path.Dir(file)}
	// What the config says of types has a reader of its own: only the order in
	// which a binary starts hangs on it.
	shared := &sqlcReader{dir: r.dir}
	var every []string
	if list == "packages" {
		every = shared.goTypes(top["overrides"], "overrides")
	} else {
		for _, key := range []string{"overrides", "options"} {
			of := shared.mapping(shared.mapping(top[key], key)["go"], key+".go")
			every = append(every, shared.goTypes(of["overrides"], key+".go.overrides")...)
		}
	}
	var entries []sqlcEntry
	for i, item := range r.list(top[list], list) {
		at := fmt.Sprintf("%s[%d]", list, i)
		fields := r.mapping(item, at)
		e := sqlcEntry{queries: r.paths(fields["queries"], at+".queries"), schema: r.paths(fields["schema"], at+".schema")}
		settings, in := fields, at
		if list == "packages" {
			e.outs = r.out(e.outs, fields["path"], at+".path")
		} else {
			settings, in = r.mapping(r.mapping(fields["gen"], at+".gen")["go"], at+".gen.go"), at+".gen.go"
			e.outs = r.out(e.outs, settings["out"], in+".out")
		}
		if len(e.outs) > 0 {
			e.made = e.outs[0]
		}
		if list != "packages" {
			for j, plugin := range r.list(fields["codegen"], at+".codegen") {
				where := fmt.Sprintf("%s.codegen[%d]", at, j)
				e.outs = r.out(e.outs, r.mapping(plugin, where)["out"], where+".out")
			}
		}
		own := &sqlcReader{dir: r.dir, err: shared.err}
		e.types = append(slices.Clip(every), own.goTypes(settings["overrides"], in+".overrides")...)
		if models, ok := settings["output_models_import"].(string); ok && models != "" {
			e.types = append(e.types, models)
		}
		for _, dir := range own.out(nil, settings["output_models_path"], in+".output_models_path") {
			e.models = dir
		}
		if own.err != nil {
			e.untold = own.err.Error()
		}
		entries = append(entries, e)
	}
	return entries, r.err
}

// sqlcReader reads the values of a config of sqlc whose directory is dir,
// and keeps the first that is of the wrong kind (err).
type sqlcReader struct {
	dir string
	err error
}

func (r *sqlcReader) wrong(at, kind string) {
	if r.err == nil {
		r.err = fmt.Errorf("%s is no %s", at, kind)
	}
}

// mapping reads a mapping; nil for none.
func (r *sqlcReader) mapping(v any, at string) map[string]any {
	m, ok := v.(map[string]any)
	if !ok && v != nil {
		r.wrong(at, "mapping")
	}
	return m
}

// list reads a list; nil for none.
func (r *sqlcReader) list(v any, at string) []any {
	l, ok := v.([]any)
	if !ok && v != nil {
		r.wrong(at, "list")
	}
	return l
}

// paths reads a path or a list of paths, each taken from the config's
// directory: a pattern sqlc could not expand is of the wrong kind.
func (r *sqlcReader) paths(v any, at string) []string {
	items := []any{v}
	switch v := v.(type) {
	case nil:
		return nil
	case []any:
		items = v
	}
	var out []string
	for _, item := range items {
		p, ok := item.(string)
		if !ok {
			r.wrong(at, "path or list of paths")
			continue
		}
		if _, err := path.Match(p, ""); err != nil {
			r.wrong(at, "pattern sqlc can expand")
			continue
		}
		if resolved, ok := r.resolve(p); ok {
			out = append(out, resolved)
		}
	}
	return out
}

// out adds to outs the directory of a package the value names, taken from
// the config's directory; none for no value.
func (r *sqlcReader) out(outs []string, v any, at string) []string {
	p, ok := v.(string)
	if !ok {
		if v != nil {
			r.wrong(at, "path")
		}
		return outs
	}
	if resolved, ok := r.resolve(p); ok {
		outs = append(outs, resolved)
	}
	return outs
}

// goTypes reads the import paths of the packages that a list of overrides takes
// types from: the import of a go_type, or in its short form what stands before
// the type's name ("path/to/pkg.Type", with a "*" before it for a pointer). A
// type of the language has none, nor has an override of a field's tag alone.
func (r *sqlcReader) goTypes(v any, at string) []string {
	var paths []string
	for i, item := range r.list(v, at) {
		where := fmt.Sprintf("%s[%d]", at, i)
		switch of := r.mapping(item, where)["go_type"].(type) {
		case nil:
		case string:
			spec := strings.TrimLeft(of, "*[]")
			dot, slash := strings.LastIndex(spec, "."), strings.LastIndex(spec, "/")
			switch {
			case dot > slash:
				paths = append(paths, spec[:dot])
			case slash >= 0:
				r.wrong(where+".go_type", "type of a package")
			}
		case map[string]any:
			importPath, ok := of["import"].(string)
			if !ok && of["import"] != nil {
				r.wrong(where+".go_type.import", "import path")
			}
			if importPath != "" {
				paths = append(paths, importPath)
			}
		default:
			r.wrong(where+".go_type", "type")
		}
	}
	return paths
}

// resolve takes a path from the config's directory, and reports whether
// it names one under the root.
func (r *sqlcReader) resolve(p string) (string, bool) {
	if p == "" || path.IsAbs(p) || strings.Contains(p, `\`) {
		return "", false
	}
	joined := path.Join(r.dir, p)
	return joined, joined != ".." && !strings.HasPrefix(joined, "../")
}
