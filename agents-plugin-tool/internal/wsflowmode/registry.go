package wsflowmode

import "sort"

// FallbackReasonNonGitWorkspace marks a plain-folder fallback.
const FallbackReasonNonGitWorkspace = "non_git_workspace"

// SourceScopeBuiltin is the scope reported when no configured tier wins.
const SourceScopeBuiltin = "builtin"

// builtinModes is the immutable built-in registry in display order. It is
// never returned directly; every accessor returns defensive copies.
var builtinModes = []ModeSpec{
	{
		ID:           ModeWSFlow,
		DisplayOrder: 1,
		TitleKey:     "js.workflow.mode.wsflow.title",
		SummaryKey:   "js.workflow.mode.wsflow.summary",
		BadgeKey:     "js.workflow.mode.wsflow.badge",

		RequiresGit:  true,
		FallbackMode: ModeVanilla,

		ManualVariant:            "wsflow",
		IncludeSWBanners:         true,
		IncludeManualsSection:    true,
		IncludeNotesSection:      true,
		HideSWWorkflowTools:      false,
		DefaultUntaggedPlaybooks: true,

		HiddenTutorialChapters: []string{},
		NonSWOnboardingCopy:    false,

		BuiltIn:        true,
		CompatTierNote: "T0",
	},
	{
		ID:           ModeVanilla,
		DisplayOrder: 2,
		TitleKey:     "js.workflow.mode.vanilla.title",
		SummaryKey:   "js.workflow.mode.vanilla.summary",
		BadgeKey:     "js.workflow.mode.vanilla.badge",

		RequiresGit:  false,
		FallbackMode: "",

		ManualVariant:            "vanilla",
		IncludeSWBanners:         false,
		IncludeManualsSection:    true,
		IncludeNotesSection:      true,
		HideSWWorkflowTools:      true,
		DefaultUntaggedPlaybooks: false,

		HiddenTutorialChapters: []string{"worktree", "review-gates"},
		NonSWOnboardingCopy:    true,

		BuiltIn:        true,
		CompatTierNote: "T0",
	},
}

// DefaultID returns the builtin default mode.
func DefaultID() ModeID {
	return ModeWSFlow
}

// Get returns a defensive copy of the spec for id.
func Get(id ModeID) (ModeSpec, bool) {
	for _, spec := range builtinModes {
		if spec.ID == id {
			return cloneSpec(spec), true
		}
	}
	return ModeSpec{}, false
}

// IsValid reports whether id names a built-in mode.
func IsValid(id ModeID) bool {
	_, ok := Get(id)
	return ok
}

// List returns defensive copies of every built-in mode in display order.
func List() []ModeSpec {
	out := make([]ModeSpec, 0, len(builtinModes))
	for _, spec := range builtinModes {
		out = append(out, cloneSpec(spec))
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].DisplayOrder < out[j].DisplayOrder
	})
	return out
}

// Resolve applies the plain-folder fallback to a winning configured value.
//
// An empty configured value means no tier won, so it resolves to the
// builtin default with source scope "builtin" regardless of sourceScope.
// A nonempty value is preserved verbatim in ConfiguredID even when it
// names no built-in mode; in that case the default mode's spec drives
// EffectiveID, including plain-folder fallback.
func Resolve(configured string, sourceScope string, isPlainFolder bool) ResolvedMode {
	configuredID := ModeID(configured)
	scope := sourceScope
	if configured == "" {
		configuredID = DefaultID()
		scope = SourceScopeBuiltin
	}

	spec, ok := Get(configuredID)
	if !ok {
		spec, _ = Get(DefaultID())
	}

	resolved := ResolvedMode{
		ConfiguredID: configuredID,
		EffectiveID:  spec.ID,
		SourceScope:  scope,
	}
	if isPlainFolder && spec.RequiresGit && spec.FallbackMode != "" {
		if fallback, ok := Get(spec.FallbackMode); ok {
			resolved.EffectiveID = fallback.ID
			resolved.Fallback = true
			resolved.FallbackReason = FallbackReasonNonGitWorkspace
		}
	}
	return resolved
}

func cloneSpec(spec ModeSpec) ModeSpec {
	if spec.HiddenTutorialChapters != nil {
		chapters := make([]string, len(spec.HiddenTutorialChapters))
		copy(chapters, spec.HiddenTutorialChapters)
		spec.HiddenTutorialChapters = chapters
	}
	return spec
}
