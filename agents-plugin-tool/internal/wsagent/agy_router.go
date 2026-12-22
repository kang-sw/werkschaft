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

// agySilentNativeReadTools are agy's native read-only tool names whose
// permission prompts a silent router worker may complete.
var agySilentNativeReadTools = []string{
	"read", "read_file", "view_file", "view_file_outline", "list_dir",
	"list_directory", "grep", "glob", "grep_search", "find_by_name",
	"search_files",
}

// agySilentRouterAllow is the adapter's SilentRouterAllow: it authorizes one
// prompted operation for a private silent router worker, or refuses it. The
// check is deny-first and fail-closed: native shell, native subagent,
// edit/mutating kinds and native file-write names never pass (whatever
// auto-approval or bypass would otherwise allow); only a ws MCP call in the
// silent role's own tool set, a native read-only operation, or permitted web
// research passes. The ACP kind alone never blocks a ws MCP call (the
// call_mcp_tool wrapper may carry kind "execute").
//
// ws MCP recognition is strict:
//   - the call_mcp_tool wrapper must name server "ws" (the spelling a muxed
//     session arrives under after its exact alias is rewritten) or this
//     session's exact reply alias, with an exact ToolName in the role set —
//     arbitrary ws_<8hex> servers are not trusted;
//   - direct tool names may be the canonical dotted name, the sanitized
//     mcp_ws_<tool> spelling, or this session's exact alias spelling
//     mcp_<alias>_<tool> (a muxed permission keeps its alias-prefixed name;
//     session updates rewrite it, permission requests do not). Any other
//     alias is refused.
func agySilentRouterAllow(replyID string, req ApprovalRequest, wsTools []string) bool {
	tool := strings.TrimSpace(req.Tool)
	lower := strings.ToLower(tool)
	kind := strings.ToLower(strings.TrimSpace(req.Kind))

	if kind == "edit" || slices.Contains(agySilentNativeWriteTools, lower) {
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
	if kind == "read" || kind == "search" || kind == "think" {
		return true
	}
	return acpWebResearchPermissionAllowed(req.Tool, req.Kind, req.Description)
}

// agySilentWrapperAllows decodes a call_mcp_tool permission prompt. The
// prompt's Input is the tool call's args (or rawInput fallback) as the ACP
// mapper captured it; only the top-level server/tool fields decide.
func agySilentWrapperAllows(replyID string, input json.RawMessage, wsTools []string) bool {
	server, toolName, ok := agySilentWrapperFields(input)
	if !ok || toolName == "" || !slices.Contains(wsTools, toolName) {
		return false
	}
	if server == ReservedMCPServer {
		return true
	}
	return replyID != "" && server == acpshard.MCPReplyAlias(replyID)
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
// silent role in a supported spelling: canonical, sanitized prefixed, or
// this session's exact alias-prefixed form. Unlike the update-side matcher,
// an arbitrary 8-hex alias segment does not qualify.
func agySilentDirectMCPAllows(replyID, tool string, wsTools []string) bool {
	alias := ""
	if replyID != "" {
		alias = acpshard.MCPReplyAlias(replyID)
	}
	for _, wsTool := range wsTools {
		if tool == wsTool {
			return true
		}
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
