package wsagent

import (
	"fmt"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// callerWorkflowMode resolves the effective workflow.mode for caller's
// agent.tiers discovery view. It walks the layered config exactly like a
// config.get for this caller — session (through the runner's key store
// when it reads session overrides, the rejectBareSpawnTier pattern) >
// project > repo > global — and then applies the mode registry's rules:
// an unknown stored value falls back to the builtin default's policy
// (config writes already reject unknown values; a hand-edited file must
// not wedge discovery), and a wsflow-effective workspace that is a plain
// folder falls back to vanilla. On a read error or with no session
// reader available, resolution simply continues without that layer
// instead of failing the listing.
//
// A caller carrying a captured workflow-mode pin keeps that mode for
// discovery: the MCP layer stamps every agent caller with its
// connection's immutable captured mode (`ParentWorkflowMode`), and later
// config edits must not change a live session's tier view while its
// manual, tools, and worker policy stay pinned. Any registered mode
// counts here, wsflow included — a pin is a capture, not a restriction
// (deny-only normalization stays in effectiveParentWorkflowMode). A
// hiding restriction recorded on the caller's holder record likewise
// wins over live resolution. Only a caller with neither (an older
// worker, a direct Runner call) falls through to the live walk below,
// which keeps the session-reader fallback chain Child 3 shipped.
//
// The plain-folder probe runs only when the preliminary mode could fall
// back (its spec requires Git), and only through wsstate.IsPlainFolder:
// a read-only, cached resolution (one .git Lstat on a warm plain hit, no
// subprocess, no writes — never Manager.Ensure). The probed path is the
// workspace the caller's config is anchored at (ProjectRoot, else
// RepoRoot: the same precedence wsconfig.Path uses, and the anchor both
// the lead route via sessionConfigOptions and the token route via
// holderCaller set to the session's root, plain folders included). An
// empty anchor means no workspace scope exists for this caller, which is
// not evidence of plainness, so no probe runs.
func (r *Runner) callerWorkflowMode(caller AgentCaller) string {
	if _, ok := wsflowmode.Get(caller.ParentWorkflowMode); ok {
		return string(caller.ParentWorkflowMode)
	}
	if id := effectiveParentWorkflowMode(caller); id != "" {
		return string(id)
	}
	return string(r.scopedWorkflowMode(caller.Config, caller.PolicyKey).EffectiveID)
}

func (r *Runner) sessionConfigReader() wsconfig.SessionReader {
	if r == nil {
		return nil
	}
	if reader, ok := r.opts.LeadKeys.(wsconfig.SessionReader); ok {
		return reader
	}
	if reader, ok := r.opts.Keys.(wsconfig.SessionReader); ok {
		return reader
	}
	return nil
}

func (r *Runner) sessionConfigWriter() wsconfig.SessionWriter {
	if r == nil {
		return nil
	}
	if writer, ok := r.opts.LeadKeys.(wsconfig.SessionWriter); ok {
		return writer
	}
	if writer, ok := r.opts.Keys.(wsconfig.SessionWriter); ok {
		return writer
	}
	return nil
}

// sessionOverrideStore is a key store whose session overrides can be written
// and then restored exactly. OwnOverride reads the session's own record only,
// unlike GetOverride, which also answers with a parent session's value.
type sessionOverrideStore interface {
	wsconfig.SessionReader
	wsconfig.SessionWriter
	OwnOverride(sessionKey, itemKey string) (string, bool)
}

// sessionOverrides returns the one store that both sessionConfigReader and
// sessionConfigWriter select, or nil when they would select different stores
// or that store cannot tell an own override from an inherited one.
func (r *Runner) sessionOverrides() sessionOverrideStore {
	if r == nil {
		return nil
	}
	for _, keys := range []any{r.opts.LeadKeys, r.opts.Keys} {
		_, reads := keys.(wsconfig.SessionReader)
		_, writes := keys.(wsconfig.SessionWriter)
		if reads || writes {
			store, _ := keys.(sessionOverrideStore)
			return store
		}
	}
	return nil
}

const (
	delegationPostureOn  = "on"
	delegationPostureOff = "off"
)

// effectiveDelegationPosture resolves workflow.prefer_subagent to "on" or
// "off" through session > project > repo > global > builtin on for cfg's
// anchors; an empty sessionKey skips the session layer. Any value other than
// on reads as off, as the MCP readers do. On a read error the builtin on
// accompanies the error.
func (r *Runner) effectiveDelegationPosture(cfg wsconfig.Options, sessionKey string) (string, error) {
	resolver := wsconfig.NewResolver(cfg, map[string]string{wsconfig.ItemWorkflowPreferSubagent: delegationPostureOn}, r.sessionConfigReader(), nil)
	value, err := resolver.Get(sessionKey, wsconfig.ItemWorkflowPreferSubagent)
	if err != nil {
		return delegationPostureOn, fmt.Errorf("resolve %s: %w", wsconfig.ItemWorkflowPreferSubagent, err)
	}
	if strings.EqualFold(strings.TrimSpace(value.Value), delegationPostureOn) {
		return delegationPostureOn, nil
	}
	return delegationPostureOff, nil
}

// scopedWorkflowMode is the fresh layered walk both discovery and a
// fresh launch capture share: session > project > repo > global >
// builtin for cfg's anchors and sessionKey, then the registry
// plain-folder fallback. A read error continues without that layer
// (builtin floor) instead of failing the caller.
func (r *Runner) scopedWorkflowMode(cfg wsconfig.Options, sessionKey string) wsflowmode.ResolvedMode {
	sessionReader := r.sessionConfigReader()
	resolver := wsconfig.NewResolver(cfg, nil, sessionReader, nil)
	configured, scope := "", string(wsconfig.ScopeBuiltin)
	if value, err := resolver.Get(sessionKey, wsconfig.ItemWorkflowMode); err == nil {
		configured, scope = strings.TrimSpace(value.Value), string(value.Scope)
	}
	resolved := wsflowmode.Resolve(configured, scope, false)
	spec, ok := wsflowmode.Get(resolved.EffectiveID)
	if !ok || !spec.RequiresGit || spec.FallbackMode == "" {
		return resolved
	}
	candidate := workflowModeWorkspaceRoot(cfg)
	if candidate == "" || !wsstate.IsPlainFolder(cfg.Env, candidate) {
		return resolved
	}
	return wsflowmode.Resolve(configured, scope, true)
}

// workflowModeWorkspaceRoot is the workspace caller's config scopes are
// anchored at: the project anchor when set, else the repo anchor.
func workflowModeWorkspaceRoot(cfg wsconfig.Options) string {
	for _, root := range []string{cfg.ProjectRoot, cfg.RepoRoot} {
		if root = strings.TrimSpace(root); root != "" {
			return root
		}
	}
	return ""
}

// routeVisibleInMode reports whether a packaged role offering token is
// discoverable in mode. A nil mode set (non-role token) is unrestricted.
// Filtering applies to discovery only; resolution never consults it.
func routeVisibleInMode(modes []string, mode string) bool {
	return len(modes) == 0 || slices.Contains(modes, mode)
}
