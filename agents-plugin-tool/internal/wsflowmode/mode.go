// Package wsflowmode defines workflow policies independently of config storage,
// workspace detection and their consumers. Keep this package stdlib-only.
package wsflowmode

import "strings"

// ModeID is the string stored in the workflow.mode override.
type ModeID string

const (
	ModeWSFlow  ModeID = "wsflow"
	ModeVanilla ModeID = "vanilla"
)

// ModeSpec groups the seven policies shared by all consumers of a mode.
type ModeSpec struct {
	// Display metadata.
	ID           ModeID
	DisplayOrder int
	TitleKey     string
	SummaryKey   string
	BadgeKey     string

	// Workspace requirements.
	RequiresGit  bool
	FallbackMode ModeID

	// Lead manual and initial context.
	ManualVariant         string
	IncludeSWBanners      bool
	IncludeManualsSection bool
	IncludeNotesSection   bool

	// Tool visibility and dispatch.
	HideSWWorkflowTools bool

	// Playbook selection.
	DefaultUntaggedPlaybooks bool

	// Tutorial Hub and onboarding.
	HiddenTutorialChapters []string
	NonSWOnboardingCopy    bool

	// Compatibility.
	BuiltIn        bool
	CompatTierNote string
}

// HidesTool only narrows the caller's existing authority. Pass the canonical
// dotted name after resolving any harness alias. New tools in the software
// workflow namespaces inherit the same policy on every discovery and call path.
func (spec ModeSpec) HidesTool(name string) bool {
	if !spec.HideSWWorkflowTools {
		return false
	}
	namespace, _, dotted := strings.Cut(name, ".")
	switch namespace {
	case "git", "worktree", "tickets", "review":
		return dotted
	}
	return name == "rationale.query" || name == "route.resolve_implement"
}

// ResolvedMode keeps the winning preference separate from workspace fallback.
type ResolvedMode struct {
	ConfiguredID   ModeID
	EffectiveID    ModeID
	SourceScope    string
	Fallback       bool
	FallbackReason string
}
