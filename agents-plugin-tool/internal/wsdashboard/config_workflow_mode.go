package wsdashboard

import (
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// globalWorkflowMode is the explicit global workflow.mode choice (or the
// builtin floor), independent of any workspace plain-folder fallback. It is
// the confirmed two-field snapshot object.
type globalWorkflowMode struct {
	ConfiguredMode string `json:"configured_mode"`
	SourceScope    string `json:"source_scope"`
}

// workspaceWorkflowMode is the resolved workflow mode for the inspected
// workspace/session: the winning configured value, the effective mode after
// plain-folder fallback, and the fallback metadata. It is the confirmed
// five-field snapshot object; fallback_reason is always present, empty when
// no fallback applied.
type workspaceWorkflowMode struct {
	ConfiguredMode string `json:"configured_mode"`
	EffectiveMode  string `json:"effective_mode"`
	SourceScope    string `json:"source_scope"`
	Fallback       bool   `json:"fallback"`
	FallbackReason string `json:"fallback_reason"`
}

// workflowModeMeta projects one registry ModeSpec's UI metadata (slots 1
// and 6) into the snapshot's top-level modes list.
type workflowModeMeta struct {
	ID                     string   `json:"id"`
	DisplayOrder           int      `json:"display_order"`
	TitleKey               string   `json:"title_key"`
	SummaryKey             string   `json:"summary_key"`
	BadgeKey               string   `json:"badge_key"`
	HiddenTutorialChapters []string `json:"hidden_tutorial_chapters"`
	NonSWOnboardingCopy    bool     `json:"non_sw_onboarding_copy"`
}

// workflowModeConfigured returns the winning workflow.mode value and its
// scope from the already-loaded layers, walking the resolver precedence
// session (the session layer's effective view, parent chain included) >
// project > repo > global. No layer is present yields ("", ""), which
// wsflowmode.Resolve reads as the builtin floor. Presence, not non-emptiness,
// wins a layer, mirroring wsconfig.Resolver.Get.
func workflowModeConfigured(layers wsconfigservice.Layers) (string, string) {
	if value, ok := layers.Session.Effective[wsconfig.ItemWorkflowMode]; ok {
		return value, string(wsconfig.ScopeSession)
	}
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeProject, wsconfig.ScopeRepo, wsconfig.ScopeGlobal} {
		if value, ok := layers.Files[scope].Overrides[wsconfig.ItemWorkflowMode]; ok {
			return value, string(scope)
		}
	}
	return "", ""
}

// workflowModeSpec mirrors wsflowmode.Resolve's spec choice for a configured
// value: an empty value names the builtin default, and an unknown value
// resolves through the default mode's spec.
func workflowModeSpec(configured string) (wsflowmode.ModeSpec, bool) {
	configuredID := wsflowmode.ModeID(configured)
	if configured == "" {
		configuredID = wsflowmode.DefaultID()
	}
	if spec, ok := wsflowmode.Get(configuredID); ok {
		return spec, true
	}
	return wsflowmode.Get(wsflowmode.DefaultID())
}

// workflowModeSnapshot projects the snapshot's workflow-mode fields from the
// already-loaded config layers and the verified inspection anchor in
// resolved; it reads no config file again and takes no path from the
// request. The global object answers only the explicit global choice. The
// workspace object applies the plain-folder fallback only when the winning
// spec requires Git, the selection carries a verified inspection context,
// and the rail does not already know the root is Git: then
// wsstate.IsPlainFolder's cached resolution confirms the candidate (so a
// folder promoted by `git init` stops falling back). Known-Git roots skip
// the probe entirely — linked worktrees with racy gitfiles included — an
// explicit vanilla skips fallback work, and an unverified context fails
// closed as not plain.
func workflowModeSnapshot(resolved configResolved, layers wsconfigservice.Layers) (globalWorkflowMode, workspaceWorkflowMode, []workflowModeMeta) {
	globalRaw, globalPresent := layers.Files[wsconfig.ScopeGlobal].Overrides[wsconfig.ItemWorkflowMode]
	globalScope := ""
	if globalPresent {
		globalScope = string(wsconfig.ScopeGlobal)
	}
	globalResolved := wsflowmode.Resolve(globalRaw, globalScope, false)
	global := globalWorkflowMode{
		ConfiguredMode: string(globalResolved.ConfiguredID),
		SourceScope:    globalResolved.SourceScope,
	}

	configured, sourceScope := workflowModeConfigured(layers)
	plain := false
	if spec, ok := workflowModeSpec(configured); ok && spec.RequiresGit &&
		resolved.inspectionOK && !resolved.inspectionGit && resolved.inspectionRoot != "" {
		plain = wsstate.IsPlainFolder(resolved.opts.Env, resolved.inspectionRoot)
	}
	resolvedMode := wsflowmode.Resolve(configured, sourceScope, plain)
	workspace := workspaceWorkflowMode{
		ConfiguredMode: string(resolvedMode.ConfiguredID),
		EffectiveMode:  string(resolvedMode.EffectiveID),
		SourceScope:    resolvedMode.SourceScope,
		Fallback:       resolvedMode.Fallback,
		FallbackReason: resolvedMode.FallbackReason,
	}
	return global, workspace, workflowModesMeta()
}

// workflowModesMeta projects every registry mode in display order. A mode
// hiding no tutorial chapters marshals an empty array, never null.
func workflowModesMeta() []workflowModeMeta {
	specs := wsflowmode.List()
	modes := make([]workflowModeMeta, 0, len(specs))
	for _, spec := range specs {
		chapters := append([]string{}, spec.HiddenTutorialChapters...)
		modes = append(modes, workflowModeMeta{
			ID:                     string(spec.ID),
			DisplayOrder:           spec.DisplayOrder,
			TitleKey:               spec.TitleKey,
			SummaryKey:             spec.SummaryKey,
			BadgeKey:               spec.BadgeKey,
			HiddenTutorialChapters: chapters,
			NonSWOnboardingCopy:    spec.NonSWOnboardingCopy,
		})
	}
	return modes
}
