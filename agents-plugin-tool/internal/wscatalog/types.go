// Package wscatalog discovers authoring contributions and verifies explicit,
// declaration-bound executable consent. It does not start processes.
package wscatalog

import "io/fs"

type Kind string

const (
	Skills     Kind = "skills"
	Agents     Kind = "agents"
	MCP        Kind = "mcp"
	Avatars    Kind = "avatars"
	Shaders    Kind = "shaders"
	Extensions Kind = "extensions"
)

var kinds = []Kind{Skills, Agents, MCP, Avatars, Shaders, Extensions}

type Tier string

const (
	Asset       Tier = "asset"
	Declarative Tier = "declarative"
	Executable  Tier = "executable"
)

func (k Kind) Tier() Tier {
	switch k {
	case Avatars, Shaders:
		return Asset
	case Skills, Agents:
		return Declarative
	case MCP, Extensions:
		return Executable
	default:
		return ""
	}
}

func (k Kind) SessionBound() bool { return k == Skills || k == Agents || k == MCP }

// Source is an explicit legacy or bundled adapter. Paths name kind directories,
// not their parents. FS supports the daemon's embedded package without extraction.
// Repository-scoped sources are supplied by the resolver, never by manifests.
type Source struct {
	Provenance string
	Root       string
	Dirs       map[Kind]string
	Paths      map[Kind][]string
	FS         fs.FS
}

type Entry struct {
	Kind            Kind   `json:"kind"`
	ID              string `json:"id"`
	Tier            Tier   `json:"tier"`
	Provenance      string `json:"provenance"`
	Scope           string `json:"scope"`
	Repository      string `json:"repository,omitempty"`
	Path            string `json:"path"`
	Bundle          string `json:"bundle,omitempty"`
	Hash            string `json:"hash,omitempty"`
	Consented       bool   `json:"consented"`
	Refusal         string `json:"refusal,omitempty"`
	ImportCandidate bool   `json:"import_candidate,omitempty"`
	// Boundary and SessionRoot are computed, private to the resolver.
	boundary     string
	packBoundary string
	sessionRoot  string
}

type Conflict struct {
	Kind     Kind   `json:"kind"`
	ID       string `json:"id"`
	Winner   Entry  `json:"winner"`
	Shadowed Entry  `json:"shadowed"`
}

type Inventory struct {
	Entries          []Entry    `json:"entries"`
	ImportCandidates []Entry    `json:"import_candidates"`
	Conflicts        []Conflict `json:"conflicts"`
	Errors           []string   `json:"errors"`
}

type Options struct {
	Home          string
	ConfigDir     string
	NeutralDir    string
	Legacy        []Source
	LegacySources func() ([]Source, error)
	Bundled       []Source
	// LegacyConsent adapts the existing extension field-set consent, not a new
	// whole-declaration receipt. Existing extension launchers remain unchanged.
	LegacyConsent func(Entry, []byte) (bool, error)
}
