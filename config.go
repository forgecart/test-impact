// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"go/build"
	"go/build/constraint"
	"io"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

// DefaultConfigFile is the config's file at the repository's root, read
// when no other file is named.
const DefaultConfigFile = ".testimpact.yaml"

// configWhy says why a change to the config runs every test.
const configWhy = "the selector's config decides every rule"

// The neutral values of the config's keys that have one: what holds where a
// repository says nothing (package config applies them).
const (
	// NeutralUseVar, NeutralCatalogVar and NeutralCatalogsVar are the
	// variables a test kit is told its use file, its catalog file and the
	// directory of the catalogs of the database kinds by, where the
	// config's kit names none.
	NeutralUseVar      = "TESTIMPACT_DB_USE"
	NeutralCatalogVar  = "TESTIMPACT_DB_CATALOG"
	NeutralCatalogsVar = "TESTIMPACT_DB_CATALOGS"
	// NeutralMapArtifact and NeutralSelectionArtifact start the names of
	// the artifacts a map and a gate job's plans are published as.
	NeutralMapArtifact       = "test-impact-map-"
	NeutralSelectionArtifact = "test-impact-selection-"
	// NeutralGate is how outputs name the CI check that runs plans.
	NeutralGate = "gate"
	// NeutralSchema is the schema of a database object named without one.
	NeutralSchema = "public"
	// NeutralSeedSource names, in the reason of a stand-in, where Seed
	// writes the same rows into every test.
	NeutralSeedSource = "the test kit"
	// NeutralMaxAutoLanes bounds the tests a recording runs at one time
	// where -jobs does not say.
	NeutralMaxAutoLanes = 16
	// KitProtocol is the one test-kit protocol this version reads: use
	// lines and a catalog (README, the test-kit protocol).
	KitProtocol = "use-v1"
)

// Config is what a repository tells the selector and the recorder about
// itself: its module paths, the files no map can follow, its test kit.
// Package config reads it from the repository's file; its zero value
// holds the neutral defaults but for the module prefix.
type Config struct {
	// ModulePrefix is what every module path of the workspace starts with;
	// the rest of a package's import path is its directory under the root.
	// A module of ModulePaths is the exception.
	ModulePrefix string
	// ModulePaths are the import paths of modules, by their directory under
	// the root: those whose path is not ModulePrefix and their directory
	// (module.paths of the config); nil for none. Where it holds any,
	// config.Resolve adds every other module of the workspace, so that a
	// package of modules that nest is the innermost module's. PackageDir
	// and ImportPath turn an import path into a directory and back.
	ModulePaths map[string]string
	// FullRun are the repository's own paths whose change runs every test,
	// read in order after the built-in ones (BuiltinFullRun): the first
	// that matches gives the reason.
	FullRun []Rule
	// Tooling are the files outside the Go code that stand behind one
	// package. They are read before FullRun.
	Tooling []Tool
	// Shared is the state test processes share and one of them builds.
	Shared []Share
	// Registries are the registries whose writers an init function may call
	// and still be seen by the readers' tests alone.
	Registries []Registry
	// KeyedEmbeds are the embedded files whose keys the code names: a key
	// that came, went or changed its value, and a file that came, reaches the
	// tests that may have asked for it (keyed.go).
	KeyedEmbeds []KeyedEmbed
	// OtherFiles says what a changed file outside the planned module that
	// no rule of the config lists reaches; Quiet are the patterns of files
	// exempt from OtherFilesFull.
	OtherFiles OtherFiles
	Quiet      []string
	// Build says which test files the tests are built from.
	Build BuildSettings
	// Variants are the passes the tests run in beside the plain one, each
	// with build tags and environment variables of its own; nil for none.
	Variants []Variant
	// Generated says which code is generated and from what.
	Generated Generated
	// Database says which files make the tests' databases.
	Database Database
	// dbAll and dbName make a config one database's (forDatabase): dbAll
	// is the whole database section, by which a file is placed in its
	// database, and dbName the database the config is of; dbAll is nil in
	// a config of every database.
	dbAll  *Database
	dbName string
	// Kit is the tests' kit and the protocol it writes; nil for none.
	Kit *Kit
	// Nx is the workspace's task runner; nil for none.
	Nx *Nx
	// Related says what a service of the repository is, by which a plan is narrowed
	// to the tests related to its change (Plan.Relate); nil for none.
	Related *Related
	// GitHub names the branch, the workflows and the artifacts of the
	// recording and of the gate.
	GitHub GitHub
	// Names are how outputs name the repository's CI.
	Names Names
	// Record bounds a recording.
	Record Record
	// Trust says how far the rules that have levels may narrow (levels.go),
	// and what moves their levels.
	Trust Trust
	// File is the config's own path under the root, "" when it lies
	// outside the root or there is none: a change to it runs every test.
	File string
	// variant is the variant the config was taken for (ForVariant); ""
	// for the plain pass. plain are then the plain pass's Build.Tags.
	variant string
	plain   []string
}

// OtherFiles is what a changed file reaches that no rule of the config
// lists: not Go, not under the planned module, of no rule, embedded by no
// package.
type OtherFiles string

// The values of OtherFiles.
const (
	// OtherFilesFull runs every test: nothing says what the file decides.
	OtherFilesFull OtherFiles = "full"
	// OtherFilesReached leaves the file to the rules of any change: the
	// tests that opened it, and the packages that embed it.
	OtherFilesReached OtherFiles = "reached"
)

// Constraints says which test files count as declaring tests.
type Constraints string

// The values of Constraints.
const (
	// ConstraintsAll counts every test file, whatever its build
	// constraint: a test of a file the run does not build matches nothing.
	ConstraintsAll Constraints = "all"
	// ConstraintsGate counts the test files the gate's build holds, by
	// Build.Cgo and Build.Tags.
	ConstraintsGate Constraints = "gate"
)

// BuildSettings is how the tests are built.
type BuildSettings struct {
	// Constraints says which test files declare tests.
	Constraints Constraints
	// Cgo and Tags are the gate's build, read with ConstraintsGate; Tags
	// are also given to go test as -tags where there are any.
	Cgo  bool
	Tags []string
}

// Variant is a pass of the tests beside the plain one: the same packages,
// built with more build tags and run with more environment variables set,
// such as a pass that runs the database tests through a connection proxy.
// Code that only such a pass runs is in no record of the plain pass: a
// recording of the variant (testimpact record -variant) holds it, and the
// map holds what each test did in every pass recorded (Merge).
type Variant struct {
	// Name names the variant in the commands' -variant and in the map.
	Name string
	// Tags are the build tags the variant adds to Build.Tags.
	Tags []string
	// Env are the names of the environment variables the variant's pass
	// sets: their values are the environment's, never the config's.
	Env []string
	// MetBy are the keys of the functions by which a test meets what the
	// variant changes, and Why says why none meets it otherwise: a plan of the
	// variant's pass made from the change's base leaves out the tests that come
	// to none of them (metby.go). nil for a variant whose plans leave out none.
	MetBy []string
	Why   string
}

// Variant returns the variant of the name.
func (c *Config) Variant(name string) (Variant, bool) {
	for _, v := range c.Variants {
		if v.Name == name {
			return v, true
		}
	}
	return Variant{}, false
}

// ForVariant returns the config of the variant's pass: its tags added to
// Build.Tags, so that the tests are built with them and, with
// ConstraintsGate, only the test files its build holds count (Built). ""
// returns the config itself; false for a name the config does not list.
func (c *Config) ForVariant(name string) (*Config, bool) {
	if name == "" {
		return c, true
	}
	v, ok := c.Variant(name)
	if !ok {
		return nil, false
	}
	out := *c
	out.plain = c.Build.Tags
	out.Build.Tags = slices.Clone(c.Build.Tags)
	for _, tag := range v.Tags {
		if !slices.Contains(out.Build.Tags, tag) {
			out.Build.Tags = append(out.Build.Tags, tag)
		}
	}
	out.variant = name
	return &out, true
}

// VariantName is the variant the config was taken for (ForVariant); "" for
// the plain pass.
func (c *Config) VariantName() string { return c.variant }

// Generated is the repository's generated code.
type Generated struct {
	// Dirs are the path elements of packages that are generated code the
	// tree under test does not hold.
	Dirs []string
	// From are the patterns, and FromContaining the parts, of the files
	// code is generated from; a .proto file always is one.
	From           []string
	FromContaining []string
	// Proto is where the proto files lie.
	Proto Proto
	// Sqlc is the layout of the typed queries; nil for none.
	Sqlc *Sqlc
}

// Proto is the layout of the proto files.
type Proto struct {
	// Root is the directory of the proto files code is generated from, by
	// their paths under which they import each other: prune reads their
	// imports. With "", for none, a changed one keeps every job.
	Root string
	// ImportsEvery are the generated packages that import every package of
	// proto code, or that hold code made from any proto file.
	ImportsEvery []string
	// ServicesOnly are the functions that list the files of the registry, read
	// nothing of a file but its path and its services, and come to the same
	// where one without a service is among them or not: by that none has a new
	// file at hand that shows in no service (protohand.go).
	ServicesOnly []ServicesOnly
}

// ServicesOnly is a function of Proto.ServicesOnly.
type ServicesOnly struct {
	// Function is its key, "<file>#<function>".
	Function string
	// Why says what shows that a file without a service does not change what it
	// comes to.
	Why string
}

// Sqlc is the layout of the typed queries.
type Sqlc struct {
	// ConfigFiles are the patterns of sqlc's own config files, which the
	// selection reads for the query files, the schema files and the Go
	// packages of each of their entries (sqlc.go); without any, it reads
	// none.
	ConfigFiles []string
	// Queries is the name of the directories of query files, Gen that of
	// the directories beside them their code is generated into; "" for
	// none.
	Queries, Gen string
	// Configs is the directory of the generator's files, and ConfigOut
	// the package each writes, "{name}" standing for the file's name
	// without ".yaml"; "" for none.
	Configs, ConfigOut string
	// QueriesPackage turns a query file's path into its generated
	// package's: the path up to From, then To; the zero value for none.
	QueriesPackage Replace
}

// Replace is a part of a path and what stands for it.
type Replace struct {
	From, To string
}

// Database is what makes the tests' databases.
type Database struct {
	// Roles, Migrations and Fixtures are the patterns of the files of each
	// kind (dbKind); a migration and a fixture end in .sql.
	Roles, Migrations, Fixtures []string
	// FixturesDir is the directory the kit seeds from; "" when the
	// fixtures cannot be listed.
	FixturesDir string
	// DefaultSchema is the schema of an object named without one.
	DefaultSchema string
	// FilesMap names the functions whose execution says that a test read
	// the embedded migrations or roles, or applied migrations itself; nil
	// reads every map as one of tests on a shared database.
	FilesMap *FilesMap
	// SetupCode are the patterns of the code that sets a test's database
	// up the same way for every test that runs it.
	SetupCode []string
	// ArgumentFunctions are the database functions believed to change only
	// the table their argument names, each with the digest of the body it
	// was reviewed at.
	ArgumentFunctions map[string]string
	// LegacySeed reads the way a record of an older kit seeded from the
	// blocks it executed of the kit's Seed; nil reads such a record as
	// seeded by the fixtures.
	LegacySeed *LegacySeed
	// Kinds are the databases of a named kind that the tests hold beside
	// the one the keys above describe, each by its name, with its own
	// files, catalog and use: a migration of a kind is judged by the
	// catalog and the use of that kind's database alone (dbuse.go). Each
	// holds the keys above but SetupCode and LegacySeed, which are the
	// whole section's, and no Kinds. nil for one database, the unnamed one.
	Kinds map[string]*Database
}

// KindNames are the names of the database kinds, sorted; nil for none.
func (d *Database) KindNames() []string {
	if len(d.Kinds) == 0 {
		return nil
	}
	return slices.Sorted(maps.Keys(d.Kinds))
}

// fileKind says what a file is to this database alone: "migration",
// "fixture", "roles", or empty.
func (d *Database) fileKind(file string) string {
	switch {
	case anyMatches(d.Roles, file):
		return "roles"
	case !strings.HasSuffix(file, ".sql"):
		return ""
	case anyMatches(d.Migrations, file):
		return "migration"
	case anyMatches(d.Fixtures, file):
		return "fixture"
	}
	return ""
}

// databaseOf returns the database a file makes, "" for the unnamed one,
// and what it is to it (fileKind): a kind's patterns, in the order of the
// kinds' names, before those of the unnamed database, so that a kind's
// files may lie under a pattern of the unnamed one. kind is empty for a
// file of no database.
func (d *Database) databaseOf(file string) (name, kind string) {
	for _, name := range d.KindNames() {
		if kind := d.Kinds[name].fileKind(file); kind != "" {
			return name, kind
		}
	}
	return "", d.fileKind(file)
}

// FilesMap names, by key, the functions that read the embedded migrations
// and roles and the one that applies migrations.
type FilesMap struct {
	EmbeddedOpen, EmbeddedRoles, Migrate string
	// Exclusive says that these functions are the only ways a test reads
	// or applies the embedded files of the database: a changed file its
	// roles, migrations or fixtures patterns hold is judged by the
	// database's rules alone, and not also by the //go:embed rule, and the
	// map's tests are read as on a shared database whether or not the map
	// holds the three functions (dbuse.go). False keeps both readings.
	Exclusive bool
}

// LegacySeed is how the blocks of the kit's Seed said the way a test
// seeded, before the kit wrote it itself.
type LegacySeed struct {
	// Func is Seed's key.
	Func string
	// Ways are the blocks of each text of Seed, by the sum of the text
	// (FuncBlocks.Sum).
	Ways map[string]SeedWay
}

// SeedWay are the blocks of one text of Seed that tell how it seeded:
// Blocks is how many the text has, Rows the block that runs only where it
// wrote the fixtures' rows, Other those that run only where it seeded
// otherwise.
type SeedWay struct {
	Blocks, Rows int
	Other        []int
}

// Kit is the tests' kit: the variables the recorder sets for it, the files
// it reads for its own setup, and how it fails in Seed.
type Kit struct {
	// Protocol is what the kit writes (KitProtocol).
	Protocol string
	// UseVar, CatalogVar and DirVar name the variables of the use file,
	// the catalog file and the copy of the kit's files; DirVar "" makes no
	// copy.
	UseVar, CatalogVar, DirVar string
	// CatalogsVar names the variable of the directory the kit writes the
	// catalog of each database kind into (Database.Kinds), as
	// "<kind>.json"; the recorder sets it only where the config has kinds.
	CatalogsVar string
	// Copy is what the recorder copies for the kit; nil for nothing.
	Copy *KitCopy
	// SeedFailure is the kit's one failure in Seed; nil for none.
	SeedFailure *SeedFailure
	// SeedSource names where Seed writes the same rows into every test.
	SeedSource string
	// Hold is how the kit holds one fixture for every test process of a
	// package; nil for a kit whose every test process makes its own.
	Hold *KitHold
}

// KitHold is a kit that holds one fixture for the test processes of a
// package (docs/kit.md): the recorder starts the package's test binary once
// more, asked to run no test and with Var set to Value, before the
// package's tests; that process, the holder, makes the fixture, writes one
// line that starts with LinePrefix and waits until its standard input ends.
// The rest of the line is the handover, which every test process of the
// package is given as Var. CoverVar, where set, names the variable by which
// the holder is told the directory it writes its coverage into as its last
// act (runtime/coverage's WriteMetaDir and WriteCountersDir): the recording
// then keeps what the holder executed (Map.Holders).
type KitHold struct {
	Var, Value, LinePrefix string
	CoverVar               string
}

// KitCopy is the kit's own setup files, copied before the recording's
// watch starts: From's Dirs and Files, made only where From/Requires is a
// directory (From itself where Requires is "").
type KitCopy struct {
	From     string
	Dirs     []string
	Files    []string
	Requires string
}

// SeedFailure is the message by which the kit fails a test in Seed:
// "<Prefix><fixture path>: <error>", of whose path the last Keep elements
// are kept.
type SeedFailure struct {
	Prefix string
	Keep   int
}

// Nx is the workspace's task runner.
type Nx struct {
	// ProjectFile is the base name of a project's file.
	ProjectFile string
	// JobInputs are the files every Go job reads beside the code.
	JobInputs []Rule
	// JudgedInputs are the named inputs whose files are judged already;
	// ImplicitDependencies the projects a module may depend on beyond its
	// code.
	JudgedInputs, ImplicitDependencies []string
	// TestsOnly are the project jobs, "<project>:<target>", whose only
	// work is tests that run by a plan.
	TestsOnly []string
}

// GitHub names what the recording and the gate publish.
type GitHub struct {
	// Trunk is the branch the recording runs on; MapWorkflow its workflow
	// file, GateWorkflow the gate's.
	Trunk, MapWorkflow, GateWorkflow string
	// MapArtifact and SelectionArtifact start the artifacts' names.
	MapArtifact, SelectionArtifact string
}

// Names are how outputs name the repository's CI.
type Names struct {
	// Gate is the CI check that runs plans.
	Gate string
}

// Record bounds a recording.
type Record struct {
	// MaxAutoLanes is the most tests a recording runs at one time where
	// -jobs does not say.
	MaxAutoLanes int
}

// Trust is the config's trust section: the mode of the impact levels, the
// ladder of each rule, and what moves its level. Its zero value is mode off
// with every rule locked at its widest; package config fills the rest.
type Trust struct {
	// Mode is off, shadow or on; "" is off.
	Mode TrustMode
	// Scope says what a level is kept for: the whole repository, or each
	// module.
	Scope TrustScope
	// Ladders are the levels each rule may take, widest first, by rule: the
	// first is the widest of the rule's ladder (Rules), and the last is the
	// floor, below which no level narrows it. One level locks the rule at
	// its widest; a rule Ladders leaves out is locked so, and RuleCommon is
	// then not judged at all (Rules).
	Ladders map[RuleID][]string
	// Common says which code the rule common takes for common.
	Common CommonTrust
	// Shared is what moves the level that every pull request shares: only
	// recordings of every test after a landing (full runs).
	Shared SharedTrust
	// PR is what moves a pull request's own level: only its own gate runs.
	PR PRTrust
	// Checks are what a failed test of a gate run is checked by before it
	// counts as the pull request's own.
	Checks TrustChecks
}

// CommonTrust says which code the rule common takes for common.
type CommonTrust struct {
	// Share is how many of the map's tests have to execute a function for it to
	// be common, in percent, 1 to 100; 0 stands for NeutralCommonShare.
	Share int
}

// SharedTrust is what moves the shared level of a rule.
type SharedTrust struct {
	// Narrow says when a rule narrows one step.
	Narrow Narrow
	// OnMiss is how a narrowing miss widens the rule: MoveReset to the
	// widest, MoveStep by Steps levels.
	OnMiss Move
	// Steps is how many levels MoveStep widens by.
	Steps int
	// RuleGap is what a miss that even the widest level would have made
	// does: MoveNone, MoveStep or MoveReset.
	RuleGap Move
	// Cooldown is how long no narrowing follows a widening.
	Cooldown time.Duration
}

// Narrow says when a rule narrows: when its last Window exposures hold at
// most MaxReachMisses reach misses and no narrowing miss, by Step levels,
// at most once each Every. A function that FewRunners or more tests of the
// new map execute makes no reach miss.
type Narrow struct {
	Window, MaxReachMisses, FewRunners, Step int
	Every                                    time.Duration
}

// PRTrust is what moves a pull request's own level of a rule.
type PRTrust struct {
	// Reds is how many gate runs with a red of the pull request's own, since
	// its last green one, widen it: the one that reaches the number applies
	// OnRed, and so does each after it. 0 stands for NeutralReds.
	Reds int
	// OnRed is how the pull request's own red widens it: MoveReset to the
	// widest, MoveStep by Steps levels.
	OnRed Move
	// Steps is how many levels MoveStep widens by.
	Steps int
	// OnGreen is what a green run does: MoveStep one level back toward the
	// shared level, MoveShared straight back, MoveStay nothing until it
	// lands.
	OnGreen Move
	// Counts are the failures that count as the pull request's own red
	// (CountTest).
	Counts []string
}

// TrustChecks are the checks of a failed test of a gate run.
type TrustChecks struct {
	// Rerun is how often a failed pick runs again before it counts as red.
	Rerun int
	// Base says whether a test known to fail on the base is no red of the
	// pull request (BaseKnown) or the base is not asked (BaseOff).
	Base BaseCheck
}

// TrustMode is how the impact levels act on a plan.
type TrustMode string

// The values of TrustMode.
const (
	// TrustOff leaves every plan as it is without levels.
	TrustOff TrustMode = "off"
	// TrustShadow works the levels and the plans at them out, and runs the
	// plan without levels.
	TrustShadow TrustMode = "shadow"
	// TrustOn runs the plan at the levels.
	TrustOn TrustMode = "on"
)

// TrustScope is what a level is kept for.
type TrustScope string

// The values of TrustScope.
const (
	// ScopeRepo keeps one level of each rule for the whole repository.
	ScopeRepo TrustScope = "repo"
	// ScopeModule keeps one for each module.
	ScopeModule TrustScope = "module"
)

// Move is how a level moves.
type Move string

// The values of Move. Each key takes some of them.
const (
	// MoveReset goes to the widest level.
	MoveReset Move = "reset"
	// MoveStep goes some levels.
	MoveStep Move = "step"
	// MoveNone moves nothing.
	MoveNone Move = "none"
	// MoveShared goes back to the shared level.
	MoveShared Move = "shared"
	// MoveStay stays where it is.
	MoveStay Move = "stay"
)

// BaseCheck says what a failure is checked against on the base.
type BaseCheck string

// The values of BaseCheck.
const (
	// BaseKnown takes a test known to fail on the base as inherited.
	BaseKnown BaseCheck = "known"
	// BaseOff asks nothing of the base.
	BaseOff BaseCheck = "off"
)

// CountTest is the failure of a picked test, the one failure that counts as
// a pull request's own red for now.
const CountTest = "test"

// The neutral values of the trust section: what holds where a config has
// one and leaves a key out (package config applies them).
const (
	// NeutralWindow is how many exposures a rule narrows by.
	NeutralWindow = 30
	// NeutralMaxReachMisses is how many reach misses they may hold.
	NeutralMaxReachMisses = 0
	// NeutralFewRunners is how many tests of the new map may execute a
	// function before a test that first executes it makes no reach miss.
	NeutralFewRunners = 50
	// NeutralStep is how many levels a rule narrows by.
	NeutralStep = 1
	// NeutralEvery is how often a rule may narrow at most.
	NeutralEvery = 24 * time.Hour
	// NeutralSteps is how many levels a step widens by.
	NeutralSteps = 1
	// NeutralReds is how many reds of its own widen a pull request's level.
	NeutralReds = 1
	// NeutralCooldown is how long no rule narrows after it widened.
	NeutralCooldown = 7 * 24 * time.Hour
	// NeutralRerun is how often a failed pick runs again.
	NeutralRerun = 1
	// NeutralCommonShare is how many of the map's tests execute common code, in
	// percent.
	NeutralCommonShare = 20
)

// Rules returns the rules that the config judges, as the package's Rules does:
// every rule but RuleCommon, and that one too where Ladders names it. A version
// that does not know a rule sets a level file aside that names it, so a
// repository names RuleCommon once each of its branches has a version that
// knows it.
func (t Trust) Rules() []Ladder {
	return slices.DeleteFunc(Rules(), func(l Ladder) bool { return !t.judges(l.Rule) })
}

// judges reports whether the config judges a rule (Rules).
func (t Trust) judges(rule RuleID) bool {
	return rule != RuleCommon || len(t.Ladders[rule]) > 0
}

// commonShare is Common.Share, or the neutral value where it says none.
func (t Trust) commonShare() int {
	if t.Common.Share == 0 {
		return NeutralCommonShare
	}
	return t.Common.Share
}

// Ladder returns the levels a rule may take, widest first: those of
// Ladders, or the rule locked at its widest where Ladders leaves it out;
// nil for a rule this version does not know.
func (t Trust) Ladder(rule RuleID) []string {
	if ladder, ok := t.Ladders[rule]; ok && len(ladder) > 0 {
		return slices.Clone(ladder)
	}
	known, ok := LadderOf(rule)
	if !ok {
		return nil
	}
	return known[:1:1]
}

// Floor returns the narrowest level a rule may take: the last of its
// ladder.
func (t Trust) Floor(rule RuleID) string {
	ladder := t.Ladder(rule)
	if len(ladder) == 0 {
		return ""
	}
	return ladder[len(ladder)-1]
}

// BuiltinFullRun are the rules every config has, before its own: a
// module's files, the workspace's, and the config's own file. None is marked
// Once; fullRules marks that of the config's file where the config says so.
func BuiltinFullRun() []Rule {
	return []Rule{
		{Pattern: "**/go.mod", Why: "a module's requirements decide what every test binary is built from", moduleFile: true},
		{Pattern: "**/go.sum", Why: "a module's requirements decide what every test binary is built from", moduleFile: true},
		{Pattern: "go.work", Why: "the workspace decides which modules every test binary is built from"},
		{Pattern: "go.work.sum", Why: "the workspace decides which modules every test binary is built from"},
		{Pattern: DefaultConfigFile, Why: configWhy},
	}
}

// fullRules are the rules of every test in the order they are read: the
// built-in ones, the config's file where it lies under the root elsewhere
// than DefaultConfigFile, then the config's own. The built-in rule of the
// config's file is marked Once where a rule of the config so marked lists that
// very path. A directory or a name that covers it does not mark it: the config
// decides which tests a change picks at all.
func (c *Config) fullRules() []Rule {
	rules := BuiltinFullRun()
	if c.File != "" && c.File != DefaultConfigFile {
		rules = append(rules, Rule{Pattern: c.File, Why: configWhy})
	}
	if c.File != "" && slices.ContainsFunc(c.FullRun, func(r Rule) bool { return r.Once && r.Pattern == c.File }) {
		for i := range rules {
			rules[i].Once = rules[i].Pattern == c.File
		}
	}
	return append(rules, c.FullRun...)
}

// FullRule returns the rule of every test that file falls under, as the
// recording after a landing asks.
func (c *Config) FullRule(file string) (Rule, bool) { return c.fullRuleBut(file, false, false, false) }

// fullRuleBut is FullRule, without the two rules for a module's go.mod and
// go.sum when butModuleFiles is set, without the rules only the
// recording runs when fromBase is set (Input.Blocks: the change is judged
// from its base), and without those marked Once when butOnce is set.
func (c *Config) fullRuleBut(file string, butModuleFiles, fromBase, butOnce bool) (Rule, bool) {
	for _, rule := range c.fullRules() {
		if butModuleFiles && rule.moduleFile {
			continue
		}
		if fromBase && rule.RecordingOnly {
			continue
		}
		if butOnce && rule.Once {
			continue
		}
		if rule.Takes(file) {
			return rule, true
		}
	}
	return Rule{}, false
}

// gateAlone reports whether a rule of every test takes a changed file and
// each that does is marked GateOnly. The two rules for a module's go.mod and
// go.sum are left out when butModuleFiles is set.
func (c *Config) gateAlone(file string, butModuleFiles bool) bool {
	alone := false
	for _, rule := range c.fullRules() {
		if butModuleFiles && rule.moduleFile || !rule.Takes(file) {
			continue
		}
		if !rule.GateOnly {
			return false
		}
		alone = true
	}
	return alone
}

// excepts reports whether a glob of the rule's Except names file, a file
// under the rule's directory.
func (r Rule) excepts(file string) bool {
	under := strings.TrimPrefix(file, r.Pattern)
	for _, glob := range r.Except {
		name := under
		if !strings.Contains(glob, "/") {
			name = path.Base(file)
		}
		// The config refuses a glob that is no pattern of path.Match.
		if ok, _ := path.Match(glob, name); ok {
			return true
		}
	}
	return false
}

// toolOf returns the tool file falls under.
func (c *Config) toolOf(file string) (Tool, bool) {
	for _, tool := range c.Tooling {
		if matches(tool.Path, file) {
			return tool, true
		}
	}
	return Tool{}, false
}

// sharedBy returns the first Share a Go file is a path of.
func (c *Config) sharedBy(file string) (Share, bool) {
	if shares := c.sharesOf(file); len(shares) > 0 {
		return shares[0], true
	}
	return Share{}, false
}

// sharesOf returns every Share a Go file is a path of, in the config's
// order.
func (c *Config) sharesOf(file string) []Share {
	var shares []Share
	for _, share := range c.Shared {
		for _, pattern := range share.Paths {
			if start, ok := strings.CutSuffix(pattern, "*"); (ok && strings.HasPrefix(file, start)) || (!ok && matches(pattern, file)) {
				shares = append(shares, share)
				break
			}
		}
	}
	return shares
}

// GeneratedFrom reports whether code is generated from file: a proto file
// (ProtoSource), or a file the config's Generated.From or
// Generated.FromContaining names.
func (c *Config) GeneratedFrom(file string) bool {
	if anyMatches(c.Generated.From, file) || c.ProtoSource(file) {
		return true
	}
	for _, part := range c.Generated.FromContaining {
		if strings.Contains(file, part) {
			return true
		}
	}
	return false
}

// ProtoSource reports whether file is a proto file code is generated
// from: a .proto file in no testdata directory (inTestdata), and under
// Generated.Proto.Root where the config names one. Any other .proto file is
// a fixture or a file of some other use, judged as any file is: it picks
// the tests that opened it. A fixture's go_package, where it has one, names
// no package of the workspace, and a rule that wanted it to would make
// every change to it run every test.
func (c *Config) ProtoSource(file string) bool {
	if !strings.HasSuffix(file, ".proto") || inTestdata(file) {
		return false
	}
	root := c.Generated.Proto.Root
	return root == "" || strings.HasPrefix(file, root+"/")
}

// GeneratedDir reports whether the package in dir is generated code the
// tree under test does not hold: one of its path elements is one of
// Generated.Dirs.
func (c *Config) GeneratedDir(dir string) bool {
	for _, part := range strings.Split(dir, "/") {
		if slices.Contains(c.Generated.Dirs, part) {
			return true
		}
	}
	return false
}

// queryFile reports whether file is a file of typed queries:
// "<dir>/<Sqlc.Queries>/<name>.sql".
func (c *Config) queryFile(file string) bool {
	sqlc := c.Generated.Sqlc
	return sqlc != nil && sqlc.Queries != "" && strings.HasSuffix(file, ".sql") && path.Base(path.Dir(file)) == sqlc.Queries
}

// queriesInto returns the packages that a .sql file generates by its path alone,
// as the fixed layout of the queries has it: Sqlc.Gen beside the directory of a
// file of typed queries, and what Sqlc.QueriesPackage makes of the path.
func (c *Config) queriesInto(file string) (dirs []string) {
	sqlc := c.Generated.Sqlc
	if sqlc == nil || !strings.HasSuffix(file, ".sql") {
		return nil
	}
	if c.queryFile(file) {
		dirs = append(dirs, path.Join(path.Dir(path.Dir(file)), sqlc.Gen))
	}
	if from := sqlc.QueriesPackage.From; from != "" {
		if at := strings.Index(file, from); at >= 0 {
			dirs = append(dirs, file[:at]+sqlc.QueriesPackage.To)
		}
	}
	return dirs
}

// sqlcConfig reports whether file is one of the query generator's files,
// and returns the package it writes.
func (c *Config) sqlcConfig(file string) (string, bool) {
	sqlc := c.Generated.Sqlc
	if sqlc == nil || sqlc.Configs == "" || path.Dir(file) != sqlc.Configs || !strings.HasSuffix(file, ".yaml") {
		return "", false
	}
	return strings.ReplaceAll(sqlc.ConfigOut, "{name}", strings.TrimSuffix(path.Base(file), ".yaml")), true
}

// IsProjectFile reports whether file is a project's file of the
// workspace's task runner: its targets, their inputs and the projects it
// depends on. Without Nx no file is one.
func (c *Config) IsProjectFile(file string) bool {
	return c.Nx != nil && path.Base(file) == c.Nx.ProjectFile
}

// ProjectOf says why a changed project file runs every test of the module
// in dir module, or "" when it does not: the file is the project of the
// module, of a directory the module lies under, or of one under the module.
// Which file it is decides here; a change that leaves how the targets run
// as it was runs none of them (SameRuns, which the callers ask).
// A project's targets decide how its own tests run and no other project's;
// the projects whose targets every target runs first belong under FullRun.
// The projects a file names as dependencies decide which jobs the task
// runner lists for a change, not what a test executes. A test that opened
// the file is picked as the reader of any file.
func (c *Config) ProjectOf(file, module string) string {
	if !c.IsProjectFile(file) {
		return ""
	}
	dir := path.Dir(file)
	switch {
	case dir == ".":
		return "the project file of the workspace's root, which every module lies under"
	case dir == module:
		return "the module's own project file: its targets decide how its tests run"
	case strings.HasPrefix(module+"/", dir+"/"):
		return "the project file of " + dir + ", which the module lies under: its targets decide how the module's tests run"
	case strings.HasPrefix(dir+"/", module+"/"):
		return "a project file inside the module: its targets run the module's code"
	}
	return ""
}

// Built reports whether a test file declares tests of the tree: with
// ConstraintsGate, whether the gate's build holds the file (its build
// constraint and the system or processor in its name match the system the
// tests run on, with Build.Tags and Build.Cgo); with ConstraintsAll, every
// file. A file that cannot be judged is held. Of a config taken for a
// variant (ForVariant) the build is the variant's; of any other, a file
// that the build of one of the config's variants holds counts too, so that
// the plain pass's plans, the recording's among them, never lose a test
// that only a variant's build has (its -run pattern in the plain pass
// matches nothing, which is harmless).
func (c *Config) Built(file string, src []byte) bool {
	switch c.Build.Constraints {
	case ConstraintsGate:
		if c.builds(file, src, c.Build.Tags) {
			return true
		}
		if c.variant != "" {
			return false
		}
		for _, v := range c.Variants {
			if c.builds(file, src, append(slices.Clone(c.Build.Tags), v.Tags...)) {
				return true
			}
		}
		return false
	case ConstraintsAll:
		return true
	}
	return true
}

// builds reports whether a build for the system the tests run on, with
// Build.Cgo and these tags, holds the file; a file that cannot be judged is
// held.
func (c *Config) builds(file string, src []byte, tags []string) bool {
	return buildHolds(file, src, c.Build.Cgo, tags)
}

// buildHolds is builds for a build with cgo or without.
func buildHolds(file string, src []byte, cgo bool, tags []string) bool {
	ctx := build.Default
	ctx.CgoEnabled = cgo
	ctx.BuildTags = slices.Clone(tags)
	ctx.OpenFile = func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(src)), nil }
	match, err := ctx.MatchFile(path.Dir(file), path.Base(file))
	return err != nil || match
}

// somePass reports whether a pass of the tests, the plain one or a variant's,
// builds a Go file. Unlike Built it does not ask which test files count.
func (c *Config) somePass(file string, src []byte) bool {
	return c.builds(file, src, c.Build.Tags) || slices.ContainsFunc(c.Variants, func(v Variant) bool {
		return c.builds(file, src, slices.Concat(c.Build.Tags, v.Tags))
	})
}

// everyPass reports whether the passes of the tests, the plain one and each
// variant's, build a Go file alike: all of them, or none.
func (c *Config) everyPass(file string, src []byte) bool {
	plain := c.Build.Tags
	if c.variant != "" {
		// Build.Tags hold that variant's too.
		plain = c.plain
	}
	held := c.builds(file, src, plain)
	return !slices.ContainsFunc(c.Variants, func(v Variant) bool {
		return c.builds(file, src, slices.Concat(plain, v.Tags)) != held
	})
}

// everyBuild reports whether every build of the tests for their system holds
// a Go file, whatever Build.Cgo says of the gate's: with cgo and without, in
// the plain pass and each variant's, and with the tag that the go command
// sets for a flag of go test (-race, -msan, -asan).
func (c *Config) everyBuild(file string, src []byte) bool {
	tags := [][]string{nil, {"race"}, {"msan"}, {"asan"}}
	for _, v := range c.Variants {
		tags = append(tags, v.Tags)
	}
	return !slices.ContainsFunc(tags, func(more []string) bool {
		with := slices.Concat(c.Build.Tags, more)
		return !buildHolds(file, src, false, with) || !buildHolds(file, src, true, with)
	})
}

// someBuild reports whether some build of the tests for their system may hold
// a Go file, whatever Build.Cgo says of the gate's: with cgo or without, in the
// plain pass or a variant's, with or without the tag that the go command sets for
// a flag of go test (-race, -msan, -asan) and those that its environment has it
// set (environmentTags), and by a later release of Go than the one that built the
// selector.
func (c *Config) someBuild(file string, src []byte) bool {
	passes, more := [][]string{nil}, [][]string{nil, {"race"}, {"msan"}, {"asan"}, environmentTags(src), nil}
	for _, v := range c.Variants {
		passes = append(passes, v.Tags)
	}
	for release := len(build.Default.ReleaseTags) + 1; release <= len(build.Default.ReleaseTags)+20; release++ {
		more[len(more)-1] = append(more[len(more)-1], "go1."+strconv.Itoa(release))
	}
	return slices.ContainsFunc(passes, func(pass []string) bool {
		return slices.ContainsFunc(more, func(more []string) bool {
			with := slices.Concat(c.Build.Tags, pass, more)
			return buildHolds(file, src, false, with) || buildHolds(file, src, true, with)
		})
	})
}

// environmentTags returns the tags of a Go file's build lines that the go command
// may set for its environment, which is not known where a plan is made:
// goexperiment.jsonv2 for GOEXPERIMENT, amd64.v3 for GOAMD64. They hold a dot.
func environmentTags(src []byte) (tags []string) {
	for line := range strings.Lines(string(src)) {
		if !constraint.IsGoBuild(line) {
			continue
		}
		if of, err := constraint.Parse(line); err == nil {
			of.Eval(func(tag string) bool {
				if strings.Contains(tag, ".") {
					tags = append(tags, tag)
				}
				return false
			})
		}
	}
	return tags
}

// AllConstraints reports whether every test file counts, whatever its
// build constraint (ConstraintsAll): two files may then declare a test of
// one name.
func (c *Config) AllConstraints() bool { return c.Build.Constraints != ConstraintsGate }

// ManyBuilds reports whether the test files of more than one build count:
// every test file (AllConstraints), or those of the plain build and of the
// variants' builds. Two files may then declare a test of one name.
func (c *Config) ManyBuilds() bool {
	return c.AllConstraints() || (c.variant == "" && len(c.Variants) > 0)
}

// otherFilesFull reports whether a file no rule lists runs every test.
func (c *Config) otherFilesFull() bool {
	switch c.OtherFiles {
	case OtherFilesReached:
		return false
	case OtherFilesFull:
		return true
	}
	return true
}

// dbKind says what a changed file is to a database: "migration",
// "fixture", "roles", or empty. In a config of one database
// (forDatabase) it is empty for a file of another.
func (c *Config) dbKind(file string) string {
	if c.dbAll == nil {
		_, kind := c.Database.databaseOf(file)
		return kind
	}
	name, kind := c.dbAll.databaseOf(file)
	if name != c.dbName {
		return ""
	}
	return kind
}

// dbOf returns the database a changed file makes, "" for the unnamed one
// (Database.Kinds).
func (c *Config) dbOf(file string) string {
	all := c.dbAll
	if all == nil {
		all = &c.Database
	}
	name, _ := all.databaseOf(file)
	return name
}

// forDatabase returns the config of one database: its Database is the
// kind's section, with the whole section's SetupCode and LegacySeed, and
// dbKind places a file in no other database. For the unnamed database of
// a config without kinds it is the config itself.
func (c *Config) forDatabase(name string) *Config {
	if len(c.Database.Kinds) == 0 && name == "" {
		return c
	}
	one := *c
	one.dbAll, one.dbName = &c.Database, name
	if name != "" {
		kind := Database{}
		if d := c.Database.Kinds[name]; d != nil {
			kind = *d
		}
		kind.SetupCode, kind.LegacySeed, kind.Kinds = c.Database.SetupCode, c.Database.LegacySeed, nil
		one.Database = kind
	}
	return &one
}

// dbFile reports whether file lies under a pattern of a database's roles,
// migrations or fixtures, whatever its name: what the kit reads of the
// repository for its own setup.
func (c *Config) dbFile(file string) bool {
	d := &c.Database
	if anyMatches(d.Roles, file) || anyMatches(d.Migrations, file) || anyMatches(d.Fixtures, file) {
		return true
	}
	for _, kind := range d.Kinds {
		if anyMatches(kind.Roles, file) || anyMatches(kind.Migrations, file) || anyMatches(kind.Fixtures, file) {
			return true
		}
	}
	return false
}

// dbFolder returns the folder that holds a file of a database: the one that the
// config names with all below it, else the file's own.
func (c *Config) dbFolder(file string) string {
	name, kind := c.Database.databaseOf(file)
	d := &c.Database
	if name != "" {
		d = c.Database.Kinds[name]
	}
	for _, pattern := range map[string][]string{"roles": d.Roles, "migration": d.Migrations, "fixture": d.Fixtures}[kind] {
		if folder, ok := strings.CutSuffix(pattern, "/"); ok && matches(pattern, file) {
			return folder
		}
	}
	return path.Dir(file)
}

// setupCode reports whether a Go file is of Database.SetupCode.
func (c *Config) setupCode(file string) bool { return anyMatches(c.Database.SetupCode, file) }

// schema is the schema of an object named without one.
func (c *Config) schema() string {
	if c.Database.DefaultSchema == "" {
		return NeutralSchema
	}
	return c.Database.DefaultSchema
}

// GateName is how outputs name the CI check that runs plans.
func (c *Config) GateName() string {
	if c.Names.Gate == "" {
		return NeutralGate
	}
	return c.Names.Gate
}

// standInReason starts the reason of the test that answers for Seed.
func (c *Config) standInReason() string {
	source := NeutralSeedSource
	if c.Kit != nil && c.Kit.SeedSource != "" {
		source = c.Kit.SeedSource
	}
	return "the cheapest test that seeds its database by the fixtures' rows: Seed writes the same rows into every such test of the module (" + source + "), so it fails in this one as it would in every other, and "
}

// anyMatches reports whether file falls under one of the patterns.
func anyMatches(patterns []string, file string) bool {
	return slices.ContainsFunc(patterns, func(pattern string) bool { return matches(pattern, file) })
}

// Matches reports whether file falls under a pattern of the config: a
// file, a directory with its closing slash, or "**/<name>" for a file of
// that name in any directory.
func Matches(pattern, file string) bool { return matches(pattern, file) }
