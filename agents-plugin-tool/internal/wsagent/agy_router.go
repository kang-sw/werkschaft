package wsagent

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/acpshard"
)

// agySilentNativeWriteTools are agy's native file-write tool names. A silent
// router worker may never write through a native tool; board writes flow
// through the ws MCP tools instead.
var agySilentNativeWriteTools = []string{
	"edit", "write", "multiedit", "multi_edit", "edit_file", "write_file",
	"write_to_file", "replace_file_content", "multi_replace_file_content",
	"item/filechange/requestapproval", "filechange",
}

// agySilentMutatingKinds are the ACP tool-call kinds that mutate state.
// They are refused ahead of every name check: a mutating kind must never
// pass because a read, web, wrapper, or direct-MCP spelling happens to
// look permitted. (Kind "execute" is deliberately absent: the
// call_mcp_tool wrapper legitimately carries it for ws MCP calls.)
var agySilentMutatingKinds = []string{"edit", "delete", "move"}

// agySilentNativeReadTools are agy's native read-only tool names whose
// permission prompts a silent router worker may complete.
var agySilentNativeReadTools = []string{
	"read", "read_file", "view_file", "view_file_outline", "list_dir",
	"list_directory", "grep", "glob", "grep_search", "find_by_name",
	"search_files",
}

// agySilentRouterAllow is the adapter's SilentRouterAllow: it authorizes one
// prompted operation for a private silent router worker, or refuses it. The
// check is deny-first and fail-closed: mutating ACP kinds, native shell,
// native subagent and native file-write names never pass (whatever
// auto-approval or bypass would otherwise allow); only a ws MCP call in the
// silent role's own (actual, post-filter) tool set, a known native
// read-only name, or permitted web research passes. The ACP kind alone
// never grants anything — no read/search/think kind fallback — and the
// call_mcp_tool wrapper may carry kind "execute" for legitimate ws MCP.
//
// ws MCP recognition is strict:
//   - the call_mcp_tool wrapper must name server "ws" (the spelling a muxed
//     session arrives under after its exact alias is rewritten) or this
//     session's exact reply alias, with a ToolName exactly equal to a role
//     tool's canonical name or its exact sanitized alias (the advertised
//     spelling: testdata's wrapper ToolName is the sanitized "probe_echo";
//     canonical stays accepted as the advertised fallback when aliasing
//     is disabled) — arbitrary ws_<8hex> servers are not trusted;
//   - direct tool names must carry the mcp_<server>_ prefix in a proved
//     spelling — sanitized (mcp_ws_probe_echo) or dotted
//     (mcp_ws_git.status, kind "other") — for server "ws" or this
//     session's exact alias (a muxed permission keeps its alias-prefixed
//     name; session updates rewrite it, permission requests do not). A
//     bare canonical or bare sanitized name without the prefix is refused:
//     no source shows agy prompting under an unqualified name. Any other
//     alias is refused.
func agySilentRouterAllow(replyID string, req ApprovalRequest, wsTools []string) bool {
	tool := strings.TrimSpace(req.Tool)
	lower := strings.ToLower(tool)
	kind := strings.ToLower(strings.TrimSpace(req.Kind))

	if slices.Contains(agySilentMutatingKinds, kind) || slices.Contains(agySilentNativeWriteTools, lower) {
		return false
	}
	if lower == agyInvokeSubagentTool || slices.Contains(companionShellTools, lower) {
		return false
	}
	if tool == "call_mcp_tool" {
		return agySilentWrapperAllows(replyID, req.Input, wsTools)
	}
	if agySilentDirectMCPAllows(replyID, tool, wsTools) {
		return true
	}
	if slices.Contains(agySilentNativeReadTools, lower) {
		return true
	}
	return acpWebResearchPermissionAllowed(req.Tool, req.Kind, req.Description)
}

// agySilentWrapperAllows decodes a call_mcp_tool permission prompt. The
// prompt's Input is the tool call's args (or rawInput fallback) as the ACP
// mapper captured it; only the top-level server/tool fields decide.
func agySilentWrapperAllows(replyID string, input json.RawMessage, wsTools []string) bool {
	server, toolName, ok := agySilentWrapperFields(input)
	if !ok || toolName == "" || !agySilentWrapperToolAllows(toolName, wsTools) {
		return false
	}
	if server == ReservedMCPServer {
		return true
	}
	return replyID != "" && server == acpshard.MCPReplyAlias(replyID)
}

// agySilentWrapperToolAllows reports whether a wrapper ToolName is exactly
// a role tool's canonical name or its exact sanitized alias. No arbitrary
// substitution (e.g. treating any underscore spelling as a dotted name)
// qualifies.
func agySilentWrapperToolAllows(toolName string, wsTools []string) bool {
	for _, wsTool := range wsTools {
		if toolName == wsTool {
			return true
		}
		if sanitized, _ := ApplyToolNameScheme(ToolNameSchemeSanitize, wsTool); toolName == sanitized {
			return true
		}
	}
	return false
}

func agySilentWrapperFields(input json.RawMessage) (server, toolName string, ok bool) {
	if len(input) == 0 {
		return "", "", false
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(input, &obj) != nil || obj == nil {
		return "", "", false
	}
	field := func(names ...string) string {
		for _, name := range names {
			if raw, present := obj[name]; present {
				var s string
				if json.Unmarshal(raw, &s) == nil {
					return s
				}
				return ""
			}
		}
		return ""
	}
	return field("ServerName", "serverName"), field("ToolName", "toolName"), true
}

// agySilentDirectMCPAllows reports whether tool names a ws MCP tool of the
// silent role in a proved prefixed spelling: mcp_ws_<sanitized>,
// mcp_ws_<canonical>, or this session's exact alias in either suffix
// spelling. Bare canonical/sanitized names carry no server qualification
// and are refused. Unlike the update-side matcher, an arbitrary 8-hex
// alias segment does not qualify.
func agySilentDirectMCPAllows(replyID, tool string, wsTools []string) bool {
	alias := ""
	if replyID != "" {
		alias = acpshard.MCPReplyAlias(replyID)
	}
	for _, wsTool := range wsTools {
		sanitized, _ := ApplyToolNameScheme(ToolNameSchemeSanitize, wsTool)
		if tool == "mcp_"+ReservedMCPServer+"_"+sanitized || tool == "mcp_"+ReservedMCPServer+"_"+wsTool {
			return true
		}
		if alias != "" && (tool == "mcp_"+alias+"_"+sanitized || tool == "mcp_"+alias+"_"+wsTool) {
			return true
		}
	}
	return false
}
