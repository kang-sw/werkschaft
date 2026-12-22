package wsagent

import (
	"strings"

	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// workflow_mode.go carries the deny-only parent workflow restriction from a
// trusted MCP caller (its captured s.workflowMode().ID) through AgentCaller
// and SpawnSpec onto the child Record, and applies it subtractively at every
// worker launch. The restriction only ever hides software-workflow tools
// (wsflowmode.ModeSpec.HidesTool); it never grants anything. An empty,
// wsflow, or unknown restriction is exactly the legacy behavior.
//
// The restriction is never read from tool arguments: only server-side code
// that already captured a mode (an MCP connection's workflowMode, or a
// holder Record minted by such a spawn) may set it.

// EnvWorkflowMode carries the parent workflow restriction to a worker's
// ws-mcp process at launch, beside EnvAllowedTools and
// EnvPermissionLevel. The runner sets it only when the restriction hides
// software-workflow tools; ws-mcp honors it only on a worker connection
// (EnvAgentSessionKey present) and only as a denial, so a stray or forged
// wsflow value can never widen a launch.
const EnvWorkflowMode = "WS_MCP_WORKFLOW_MODE"

// DeniedWSToolsSentinel is the sole WS_MCP_ALLOWED_TOOLS entry a launch
// carries when workflow filtering empties the profile's tool list. ws-mcp
// treats an empty allowlist as unrestricted, so a profile that honestly
// allows nothing must still name something that matches no tool: listing
// stays empty, every call is refused, and EnvWorkflowMode turns software-
// workflow refusals into the actionable vanilla-mode message.
const DeniedWSToolsSentinel = "workflowmode.denied"

// parentWorkflowModeSpec normalizes a trusted restriction ID: only a mode
// that hides software-workflow tools restricts anything.
func parentWorkflowModeSpec(id wsflowmode.ModeID) (wsflowmode.ModeSpec, bool) {
	spec, ok := wsflowmode.Get(id)
	if !ok || !spec.HideSWWorkflowTools {
		return wsflowmode.ModeSpec{}, false
	}
	return spec, true
}

// recordParentWorkflowMode reads a holder record's restriction. The T0
// record field is authoritative; the persisted launch environment
// (Record.MCPEnv) is the fallback for records a holder association saved
// before the field existed.
func recordParentWorkflowMode(rec Record) wsflowmode.ModeID {
	if _, ok := parentWorkflowModeSpec(rec.ParentWorkflowMode); ok {
		return rec.ParentWorkflowMode
	}
	if id := wsflowmode.ModeID(strings.TrimSpace(rec.MCPEnv[EnvWorkflowMode])); id != "" {
		if _, ok := parentWorkflowModeSpec(id); ok {
			return id
		}
	}
	return ""
}

// effectiveParentWorkflowMode merges a caller's own restriction with its
// holder record's, deny-only: a hiding mode on either side restricts the
// child even when the immediate caller arrived through a path that carried
// no mode (for example a token forward from an older worker process).
func effectiveParentWorkflowMode(caller AgentCaller) wsflowmode.ModeID {
	if _, ok := parentWorkflowModeSpec(caller.ParentWorkflowMode); ok {
		return caller.ParentWorkflowMode
	}
	if caller.holder != nil {
		return recordParentWorkflowMode(*caller.holder)
	}
	return ""
}

// filterWSToolsForParentMode subtractively removes every tool the parent
// restriction hides, including future additions to the hidden namespaces.
// The result is a fresh slice whenever the restriction hides anything, so
// no shared registry or profile slice is ever mutated. Without a hiding
// restriction the input is returned unchanged (legacy behavior).
func filterWSToolsForParentMode(tools []string, id wsflowmode.ModeID) []string {
	spec, ok := parentWorkflowModeSpec(id)
	if !ok {
		return tools
	}
	out := make([]string, 0, len(tools))
	for _, name := range tools {
		if !spec.HidesTool(name) {
			out = append(out, name)
		}
	}
	return out
}

// childSafeWSToolsForMode is childSafeWSToolsFor under a parent
// restriction: the read-only harness approvals (including the empty
// profile's ChildSafeWSTools fallback) can never re-approve a tool the
// restriction hides.
func childSafeWSToolsForMode(p Profile, id wsflowmode.ModeID) []string {
	return filterWSToolsForParentMode(childSafeWSToolsFor(p), id)
}

// workerAllowedToolsEnv renders a worker launch's WS_MCP_ALLOWED_TOOLS
// value from its already-filtered tool list. An empty list under a hiding
// restriction becomes the deny sentinel instead of an empty (unrestricted)
// allowlist.
func workerAllowedToolsEnv(tools []string, id wsflowmode.ModeID) string {
	if len(tools) > 0 {
		return strings.Join(tools, ",")
	}
	if _, ok := parentWorkflowModeSpec(id); ok {
		return DeniedWSToolsSentinel
	}
	return ""
}
