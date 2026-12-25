// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"regexp"
	"slices"
	"strings"
)

// What the code that sqlc generates imports once a file of the queries or of the
// schema changed (madeCode), where it uses pgx v5, the driver whose packages the
// map then lists for it. Into each such package sqlc writes the same few imports
// whatever the queries are (its db.go). Any other hangs on the types of the
// columns and of the parameters, and on the kinds of the queries (buildImports
// and its callers in internal/codegen/golang/imports.go of sqlc). So it is one
// that the map lists, one of sqlc's own choice, or one that an override of its
// config names, which is read in the tree in question.
//
// None of it is told for another driver, for the code of a plugin of sqlc, and
// where no config of sqlc says which types the package may have.

// sqlcAlways are the packages that sqlc has each package import that uses pgx
// v5, and sqlcTyped those that it chooses for a type, an enum or a batch of
// queries. pgx waits for each of the latter itself.
var (
	sqlcAlways = []string{"context", "github.com/jackc/pgx/v5", "github.com/jackc/pgx/v5/pgconn"}
	sqlcTyped  = []string{"database/sql", "database/sql/driver", "encoding/json", "errors", "fmt", "github.com/jackc/pgx/v5/pgtype", "net", "net/netip", "time"}
)

// sqlcVector is the package that a column of the type vector brings, and
// vectorType that type in a .sql file.
const sqlcVector = "github.com/pgvector/pgvector-go"

var vectorType = regexp.MustCompile(`(?i)\bvector\b`)

// madeOfQueries puts into made what the package of typed queries in dir imports
// in a tree in which some of the files that sqlc makes it from are others than at
// the map's commit.
func (s *selection) madeOfQueries(made *madeCode, dir string, old bool, files []string) {
	why := "code is generated from " + files[0] + ", which changed"
	pkg := s.sqlcPackages(old).of[dir]
	switch {
	case pkg == nil:
		made.why = why + ", and no config of sqlc says which types " + dir + " may have"
		return
	case pkg.untold != "":
		made.why = why + ", and " + pkg.untold
		return
	}
	types := slices.Concat(sqlcTyped, pkg.types)
	for _, file := range files {
		for _, src := range [][]byte{s.in.Source.Old(file), s.reader(old)(file)} {
			if vectorType.Match(src) {
				types = append(types, sqlcVector)
			}
		}
	}
	types = without(types, []string{s.in.Config.ImportPath(dir)})
	for i, b := range made.builds {
		if len(without(sqlcAlways, b.surely)) > 0 {
			made.why = why + ", and " + dir + " does not use pgx v5"
			return
		}
		made.builds[i] = madeBuild{surely: sqlcAlways, maybe: without(sortedSet(slices.Concat(b.surely, types)), sqlcAlways)}
	}
	made.sources = sortedSet(slices.Clone(files))
}

// sqlcPackages are the packages that the configs of sqlc say it makes in one
// tree, by their directories (Generated.Sqlc), and unlisted is set where the
// files of the tree cannot be listed, so that any package may be one.
type sqlcPackages struct {
	of       map[string]*sqlcPackage
	unlisted bool
}

// sqlcPackage is one of them: the import paths of the packages it may take types
// from by the config, and why these cannot be told, "" where they can.
type sqlcPackage struct {
	types  []string
	untold string
}

// holds reports whether the package in dir may be one that sqlc makes: a config
// of it says so, or the fixed layout of the queries does by the directory alone.
func (t *sqlcPackages) holds(cfg *Config, dir string) bool {
	sqlc := cfg.Generated.Sqlc
	return t.unlisted || t.of[dir] != nil ||
		sqlc.Gen != "" && strings.HasSuffix(dir, "/"+sqlc.Gen) ||
		sqlc.QueriesPackage.To != "" && strings.HasSuffix(dir, sqlc.QueriesPackage.To)
}

// sqlcPackages returns the sqlcPackages of the tree before the change where
// old is set, and of the one under test where it is not.
func (s *selection) sqlcPackages(old bool) *sqlcPackages {
	key := s.treeName(old)
	packages, ok := s.start.typed[key]
	if !ok {
		packages = s.readSqlcPackages(old)
		s.start.typed[key] = packages
	}
	return packages
}

// readSqlcPackages is sqlcPackages' reading.
func (s *selection) readSqlcPackages(old bool) *sqlcPackages {
	cfg, packages := s.in.Config, &sqlcPackages{of: map[string]*sqlcPackage{}}
	var files []string
	lister, ok := s.in.Source.(ListSource)
	if ok {
		files, ok = lister.List()
	}
	packages.unlisted = !ok
	files = slices.Clone(files)
	for _, c := range slices.Concat(s.in.Changes, s.in.Since) {
		files = append(files, c.Path)
	}
	of := func(dir string) *sqlcPackage {
		if packages.of[dir] == nil {
			packages.of[dir] = &sqlcPackage{}
		}
		return packages.of[dir]
	}
	for _, file := range sortedSet(files) {
		out, layout := cfg.sqlcConfig(file)
		if !layout && !cfg.sqlcFile(file) {
			continue
		}
		data := s.reader(old)(file)
		if data == nil {
			continue
		}
		entries, err := readSqlcConfig(file, data)
		if layout && (err != nil || !slices.ContainsFunc(entries, func(e sqlcEntry) bool { return slices.Contains(e.outs, out) })) {
			of(out).untold = file + " does not say what it makes " + out + " of"
		}
		for _, e := range entries {
			for _, dir := range e.outs {
				pkg := of(dir)
				switch {
				case dir != e.made:
					pkg.untold = "a plugin of sqlc makes " + dir
				case e.untold != "":
					pkg.untold = "the types of " + file + " cannot be read (" + e.untold + ")"
				}
				pkg.types = append(pkg.types, e.types...)
			}
			if e.models != "" {
				of(e.models).untold = "sqlc writes the models of " + file + " there"
			}
		}
	}
	return packages
}

// modelsOf returns the directories that sqlc writes the models of a changed file
// into beside the packages of its queries (generatedInto): the file is one of the
// queries or of the schema, or a config of sqlc.
func (s *selection) modelsOf(file string) (dirs []string) {
	for config, entries := range s.typed().entries {
		for _, e := range entries {
			if e.models != "" && (config == file || sqlcReads(e.queries, file) || sqlcReads(e.schema, file)) {
				dirs = append(dirs, e.models)
			}
		}
	}
	return dirs
}
