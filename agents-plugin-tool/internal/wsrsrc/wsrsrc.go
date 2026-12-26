// Package wsrsrc loads playbooks, includes and manifests through fs.FS,
// preserving schema, hash, variant and variable validation. Daemon callers use
// build-owned workflow packages; filesystem adapters support resource authoring.
package wsrsrc

import (
	"fmt"

	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// SupportedSchemaVersion is the manifest schema version this binary supports.
// Increment only when the schema SHAPE changes — not on content-only edits.
// Production text changes require a rebuilt daemon, not a schema bump.
const SupportedSchemaVersion = 1

// KindInternal marks a resource the daemon reads for itself (such as a
// worker supervisor stage's prompt and schema): it declares a tier-routing
// role like a playbook, but playbook.read and playbook.render refuse it.
const KindInternal = "internal"

// PlaybookMeta holds the parsed frontmatter fields of a playbook file.
type PlaybookMeta struct {
	// Description is the English summary for dashboard display.
	Description string
	// Kind is "print", "render", or KindInternal.
	Kind string
	// Delegates indicates whether this playbook delegates to a sub-agent.
	Delegates bool
	// DelegateScope is the bounded one-depth sub-delegation scope declared
	// by the additive delegate-min-tier and delegate-target frontmatter keys;
	// nil unless both are well-formed. It never sets Delegates: a scoped
	// playbook keeps `delegates: false`, which older binaries read as
	// leaf-only (T0). The renderer and the runner's admission decide when a
	// render actually delegates.
	DelegateScope *DelegateScope
	// Mailbox allows mailbox tools; omitted frontmatter defaults to true.
	Mailbox bool
	// NoRepoContext suppresses ambient repository context (worker notes and
	// checkout manuals index) in hosted child instructions; omitted frontmatter
	// defaults to false.
	NoRepoContext bool
	// Role is the delegation role of this playbook.
	// Values: lead | worker | delegate | leaf | implementer | reviewer.
	// Empty when absent from frontmatter.
	Role string
	// Tier is the first-class delegation tier this playbook declares.
	// Values: small | medium | large | xlarge (capability axis).
	// Recognized here (parse-only) and surfaced as playbook.render's
	// recommended tier. Empty when absent from frontmatter.
	Tier string
	// TierRole is the playbook's own tier-routing role node (frontmatter
	// tier-role), so a daemon-agent render recommends <TierRole>:<Tier>.
	// Empty when absent: the render recommends the bare Tier.
	TierRole string
	// TierParent is the role node's packaged default pointer (frontmatter
	// tier-parent), such as implement:*. Meaningful only with TierRole.
	TierParent string
	// TierHidden (frontmatter tier-hidden: true) keeps the TierRole node in
	// the routing graph for resolution, validation and render routing while
	// tier discovery listings omit it, as for a deprecated redirect playbook.
	// Meaningful only with TierRole; omitted frontmatter defaults to false.
	TierHidden bool
	// Includes is the ordered list of bare text-dep names to auto-include.
	Includes []string
	// Modes is the declared workflow-mode visibility from a YAML block-list
	// `modes:` frontmatter field. Empty means untagged: EffectiveModes
	// defaults it to ["wsflow"]. The raw frontmatter value is also retained
	// in Extra for legacy (T0) readers that do not know the typed field.
	Modes []string
	// Variables is the ordered list of declared substitution variable names.
	Variables []string
	// Extra holds any additional frontmatter fields not covered above, plus
	// the raw `modes` value (see Modes) for legacy readers.
	Extra map[string]any
}

// DelegateScope bounds a leaf playbook's sub-delegation: a render whose
// resolved size is at least MinTier may spawn only Target children.
type DelegateScope struct {
	// MinTier is the smallest resolved size (small|medium|large|xlarge)
	// whose render may delegate.
	MinTier string
	// Target is the only child spec, <stem>:<size> (e.g. explore:small).
	Target string
}

// EffectiveModes returns a clone of the declared Modes, or the default
// ["wsflow"] when none is declared. Mutating the result never affects the
// receiver, and later mutation of the receiver never affects the result.
func (m PlaybookMeta) EffectiveModes() []string {
	if len(m.Modes) == 0 {
		return []string{string(wsflowmode.ModeWSFlow)}
	}
	out := make([]string, len(m.Modes))
	copy(out, m.Modes)
	return out
}

// LoadedPlaybook is the result of loading a playbook variant.
type LoadedPlaybook struct {
	// Name is the playbook bare stem.
	Name string
	// Harness is the harness variant that was loaded ("" means none was).
	Harness string
	// Profile is the profile variant that was loaded ("" means none was).
	Profile string
	// Meta holds the parsed frontmatter.
	Meta PlaybookMeta
	// Body is the fully rendered content: post-substitution, with auto-includes appended.
	Body string
}

// ImplicitVariableNames are resource-format variables that may appear in
// playbook bodies and includes without being declared in frontmatter. The MCP
// playbook layer owns their runtime values.
//
// Fixed-tier model and reasoning-effort vars are config-resolved (see
// resolveTierModelVars in the MCP playbook layer). Unlike RoleModel, which
// refers to the playbook's own declared tier, these are available unconditionally.
// GuideTopics and GuideIndex are computed from the resolved rsrc root's
// guide_summary: frontmatter by the MCP playbook layer.
var ImplicitVariableNames = []string{
	"McpNamespace", "SkillNamespace", GuideTopicsVar, GuideIndexVar,
	"SmallTierModel", "MediumTierModel", "LargeTierModel", "XLargeTierModel",
	"SmallTierReasoningEffort", "MediumTierReasoningEffort", "LargeTierReasoningEffort", "XLargeTierReasoningEffort",
}

// Manifest is the on-disk manifest.json structure.
type Manifest struct {
	SchemaVersion int               `json:"schema_version"`
	Files         map[string]string `json:"files"`
}

// --- typed errors ---

// ErrManifestMissing is returned when manifest.json does not exist at root.
type ErrManifestMissing struct{ Root string }

func (e ErrManifestMissing) Error() string {
	return fmt.Sprintf("rsrc manifest missing at %s/manifest.json", e.Root)
}

// ErrSchemaMismatch is returned when the manifest schema version is not supported.
type ErrSchemaMismatch struct{ Got, Want int }

func (e ErrSchemaMismatch) Error() string {
	return fmt.Sprintf("rsrc manifest schema version %d not supported (want %d)", e.Got, e.Want)
}

// ErrHashMismatch is returned when a loaded file's hash does not match the manifest.
type ErrHashMismatch struct{ RelPath, Got, Want string }

func (e ErrHashMismatch) Error() string {
	return fmt.Sprintf("rsrc file %q hash mismatch: got %s, want %s; bundled resource manifest is out of sync with its resource file; rebuild the daemon/package or regenerate the manifest", e.RelPath, e.Got, e.Want)
}

// ErrFileMissing is returned when a manifest-listed file does not exist on disk.
type ErrFileMissing struct{ RelPath string }

func (e ErrFileMissing) Error() string {
	return fmt.Sprintf("rsrc manifest-listed file missing: %q", e.RelPath)
}

// ErrPlaybookNotFound is returned when a requested playbook stem does not
// resolve to a file in the rsrc tree or manifest.
type ErrPlaybookNotFound struct{ Name string }

func (e ErrPlaybookNotFound) Error() string {
	return fmt.Sprintf("no such rsrc playbook: %q", e.Name)
}

// ErrUndeclaredVar is returned by substituteVars when a variable is referenced
// (either supplied in vars or found as {{.Name}} in the body) but is absent
// from the playbook's declared variables list.
type ErrUndeclaredVar struct {
	Name string
	// Hint, when set, is appended to the message: the caller-context check
	// uses it to list the declared variables and say where per-run data goes.
	Hint string
}

func (e ErrUndeclaredVar) Error() string {
	msg := fmt.Sprintf("variable %q is not declared in playbook", e.Name)
	if e.Hint != "" {
		msg += "; " + e.Hint
	}
	return msg
}

// ErrUnprovidedVar is returned by substituteVars when a declared variable's
// placeholder {{.Name}} appears in the body but no value was supplied in vars.
type ErrUnprovidedVar struct{ Name string }

func (e ErrUnprovidedVar) Error() string {
	return fmt.Sprintf("declared variable %q appears in body but was not provided", e.Name)
}
