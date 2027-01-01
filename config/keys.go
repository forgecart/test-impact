// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"fmt"

	"go.yaml.in/yaml/v4"
)

// fileKeys is the file as YAML holds it: every key the file may have.
// It is apart from testimpact.Config so that the file's keys may grow
// without changing the library's API.
type fileKeys struct {
	Version    *int           `yaml:"version"`
	Module     moduleKeys     `yaml:"module"`
	FullRun    []fullRunKeys  `yaml:"fullRun"`
	Tooling    []toolKeys     `yaml:"tooling"`
	Shared     []shareKeys    `yaml:"shared"`
	Registries []registryKeys `yaml:"registries"`
	Keyed      []keyedKeys    `yaml:"keyedEmbeds"`
	OtherFiles text           `yaml:"otherFiles"`
	Quiet      []text         `yaml:"quiet"`
	Build      buildKeys      `yaml:"build"`
	Variants   []variantKeys  `yaml:"variants"`
	Generated  generatedKeys  `yaml:"generated"`
	Database   databaseKeys   `yaml:"database"`
	Kit        *kitKeys       `yaml:"kit"`
	Nx         *nxKeys        `yaml:"nx"`
	Related    *relatedKeys   `yaml:"related"`
	GitHub     gitHubKeys     `yaml:"github"`
	Names      namesKeys      `yaml:"names"`
	Record     recordKeys     `yaml:"record"`
	Trust      *trustKeys     `yaml:"trust"`
}

type moduleKeys struct {
	Prefix text          `yaml:"prefix"`
	Paths  map[text]text `yaml:"paths"`
}

type fullRunKeys struct {
	Path          text   `yaml:"path"`
	Why           text   `yaml:"why"`
	Selector      bool   `yaml:"selector"`
	RecordingOnly bool   `yaml:"recordingOnly"`
	GateOnly      bool   `yaml:"gateOnly"`
	Except        []text `yaml:"except"`
	Once          bool   `yaml:"once"`
}

type toolKeys struct {
	Path    text `yaml:"path"`
	Package text `yaml:"package"`
	Why     text `yaml:"why"`
}

type shareKeys struct {
	Paths    []text `yaml:"paths"`
	Package  text   `yaml:"package"`
	Entry    text   `yaml:"entry"`
	Builders []text `yaml:"builders"`
	Why      text   `yaml:"why"`
	Held     bool   `yaml:"held"`
}

type registryKeys struct {
	Package text   `yaml:"package"`
	Var     text   `yaml:"var"`
	Writers []text `yaml:"writers"`
	Helpers []text `yaml:"helpers"`
	Readers []text `yaml:"readers"`
	// Enumerators is nil where the key is missing, and empty for [].
	Acts        text   `yaml:"acts"`
	Enumerators []text `yaml:"enumerators"`
	Why         text   `yaml:"why"`
}

type keyedKeys struct {
	Paths []text `yaml:"paths"`
	Every []text `yaml:"every"`
	Why   text   `yaml:"why"`
}

type buildKeys struct {
	Constraints text   `yaml:"constraints"`
	Cgo         bool   `yaml:"cgo"`
	Tags        []text `yaml:"tags"`
}

type variantKeys struct {
	Name  text   `yaml:"name"`
	Tags  []text `yaml:"tags"`
	Env   []text `yaml:"env"`
	MetBy []text `yaml:"metBy"`
	Why   text   `yaml:"why"`
}

type generatedKeys struct {
	Dirs           []text    `yaml:"dirs"`
	From           []text    `yaml:"from"`
	FromContaining []text    `yaml:"fromContaining"`
	Proto          protoKeys `yaml:"proto"`
	Sqlc           *sqlcKeys `yaml:"sqlc"`
}

type protoKeys struct {
	Root         text               `yaml:"root"`
	ImportsEvery []text             `yaml:"importsEvery"`
	ServicesOnly []servicesOnlyKeys `yaml:"servicesOnly"`
}

type servicesOnlyKeys struct {
	Function text `yaml:"function"`
	Why      text `yaml:"why"`
}

type sqlcKeys struct {
	ConfigFiles    []text      `yaml:"configFiles"`
	Queries        text        `yaml:"queries"`
	Gen            text        `yaml:"gen"`
	Configs        text        `yaml:"configs"`
	ConfigOut      text        `yaml:"configOut"`
	QueriesPackage replaceKeys `yaml:"queriesPackage"`
}

type replaceKeys struct {
	From text `yaml:"from"`
	To   text `yaml:"to"`
}

type databaseKeys struct {
	Roles             []text          `yaml:"roles"`
	Migrations        []text          `yaml:"migrations"`
	Fixtures          []text          `yaml:"fixtures"`
	FixturesDir       text            `yaml:"fixturesDir"`
	DefaultSchema     text            `yaml:"defaultSchema"`
	FilesMap          *filesMapKeys   `yaml:"filesMap"`
	SetupCode         []text          `yaml:"setupCode"`
	ArgumentFunctions map[text]text   `yaml:"argumentFunctions"`
	LegacySeed        *legacySeedKeys `yaml:"legacySeed"`
	// Kinds are the databases of a named kind: the keys of one database,
	// without those that are the whole section's.
	Kinds map[text]*databaseKindKeys `yaml:"kinds"`
}

type databaseKindKeys struct {
	Roles             []text        `yaml:"roles"`
	Migrations        []text        `yaml:"migrations"`
	Fixtures          []text        `yaml:"fixtures"`
	FixturesDir       text          `yaml:"fixturesDir"`
	DefaultSchema     text          `yaml:"defaultSchema"`
	FilesMap          *filesMapKeys `yaml:"filesMap"`
	ArgumentFunctions map[text]text `yaml:"argumentFunctions"`
}

type filesMapKeys struct {
	EmbeddedOpen  text `yaml:"embeddedOpen"`
	EmbeddedRoles text `yaml:"embeddedRoles"`
	Migrate       text `yaml:"migrate"`
	Exclusive     bool `yaml:"exclusive"`
}

type legacySeedKeys struct {
	Func text                 `yaml:"func"`
	Ways map[text]seedWayKeys `yaml:"ways"`
}

type seedWayKeys struct {
	Blocks int   `yaml:"blocks"`
	Rows   int   `yaml:"rows"`
	Other  []int `yaml:"other"`
}

type kitKeys struct {
	Protocol    text             `yaml:"protocol"`
	UseVar      text             `yaml:"useVar"`
	CatalogVar  text             `yaml:"catalogVar"`
	CatalogsVar text             `yaml:"catalogsVar"`
	DirVar      text             `yaml:"dirVar"`
	Copy        *kitCopyKeys     `yaml:"copy"`
	SeedFailure *seedFailureKeys `yaml:"seedFailure"`
	SeedSource  text             `yaml:"seedSource"`
	Hold        *kitHoldKeys     `yaml:"hold"`
}

type kitHoldKeys struct {
	Var        text `yaml:"var"`
	Value      text `yaml:"value"`
	LinePrefix text `yaml:"linePrefix"`
	CoverVar   text `yaml:"coverVar"`
}

type kitCopyKeys struct {
	From     text   `yaml:"from"`
	Dirs     []text `yaml:"dirs"`
	Files    []text `yaml:"files"`
	Requires text   `yaml:"requires"`
}

type seedFailureKeys struct {
	Prefix text `yaml:"prefix"`
	Keep   int  `yaml:"keep"`
}

type nxKeys struct {
	ProjectFile          text           `yaml:"projectFile"`
	JobInputs            []jobInputKeys `yaml:"jobInputs"`
	JudgedInputs         []text         `yaml:"judgedInputs"`
	ImplicitDependencies []text         `yaml:"implicitDependencies"`
	TestsOnly            []text         `yaml:"testsOnly"`
}

type jobInputKeys struct {
	Path text `yaml:"path"`
	Why  text `yaml:"why"`
}

type relatedKeys struct {
	Sources   []text                   `yaml:"sources"`
	Tests     []text                   `yaml:"tests"`
	Except    []text                   `yaml:"except"`
	Services  map[text]*relatedService `yaml:"services"`
	Always    []text                   `yaml:"always"`
	Share     *int                     `yaml:"share"`
	WholeUpTo text                     `yaml:"wholeUpTo"`
}

type relatedService struct {
	Sources []text `yaml:"sources"`
	Tests   []text `yaml:"tests"`
}

type gitHubKeys struct {
	Trunk             text `yaml:"trunk"`
	MapWorkflow       text `yaml:"mapWorkflow"`
	GateWorkflow      text `yaml:"gateWorkflow"`
	MapArtifact       text `yaml:"mapArtifact"`
	SelectionArtifact text `yaml:"selectionArtifact"`
}

type namesKeys struct {
	Gate text `yaml:"gate"`
}

type recordKeys struct {
	MaxAutoLanes *int `yaml:"maxAutoLanes"`
}

type trustKeys struct {
	Mode    text            `yaml:"mode"`
	Scope   text            `yaml:"scope"`
	Ladders map[text][]text `yaml:"ladders"`
	Common  trustCommonKeys `yaml:"common"`
	Shared  trustSharedKeys `yaml:"shared"`
	PR      trustPRKeys     `yaml:"pr"`
	Checks  trustChecksKeys `yaml:"checks"`
}

type trustCommonKeys struct {
	Share *int `yaml:"share"`
}

type trustSharedKeys struct {
	Narrow   narrowKeys `yaml:"narrow"`
	OnMiss   text       `yaml:"onMiss"`
	Steps    *int       `yaml:"steps"`
	RuleGap  text       `yaml:"ruleGap"`
	Cooldown text       `yaml:"cooldown"`
}

type narrowKeys struct {
	Window         *int `yaml:"window"`
	MaxReachMisses *int `yaml:"maxReachMisses"`
	FewRunners     *int `yaml:"fewRunners"`
	Step           *int `yaml:"step"`
	Every          text `yaml:"every"`
}

type trustPRKeys struct {
	Reds    *int    `yaml:"reds"`
	OnRed   text    `yaml:"onRed"`
	Steps   *int    `yaml:"steps"`
	OnGreen text    `yaml:"onGreen"`
	Counts  *[]text `yaml:"counts"`
}

type trustChecksKeys struct {
	Rerun *int `yaml:"rerun"`
	Base  text `yaml:"base"`
}

// text is a YAML text, and nothing else: a number or a boolean where a text
// is wanted is refused, not turned into its text, since a pattern or a
// reason is taken byte for byte.
type text string

// UnmarshalYAML takes a node that is a text and refuses any other.
func (t *text) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode || node.ShortTag() != "!!str" {
		return fmt.Errorf("a text is wanted here, not %s %q: put it in quotes if it is one", node.ShortTag(), node.Value)
	}
	*t = text(node.Value)
	return nil
}

// texts turns a list of texts into strings; nil for none.
func texts(list []text) []string {
	if len(list) == 0 {
		return nil
	}
	out := make([]string, len(list))
	for i, t := range list {
		out[i] = string(t)
	}
	return out
}
