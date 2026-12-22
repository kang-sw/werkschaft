// Package wsflowmode defines workflow policies independently of config storage,
// workspace detection and their consumers. Keep this package stdlib-only.
package wsflowmode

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

// ResolvedMode keeps the winning preference separate from workspace fallback.
type ResolvedMode struct {
	ConfiguredID   ModeID
	EffectiveID    ModeID
	SourceScope    string
	Fallback       bool
	FallbackReason string
}
