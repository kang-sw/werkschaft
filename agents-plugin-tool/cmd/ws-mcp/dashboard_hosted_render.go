package main

import (
	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// hostedRender is what reg says about text the daemon renders for its
// hosted lead.
func hostedRender(reg wsagent.BackendRegistration, boards *mcp.WhiteboardStores, records mcp.AgentRecordReader) mcp.HostedRender {
	return mcp.HostedRender{Version: version, Harness: reg.ManualHarness, PlaybookCommands: reg.PlaybookCommands, PreferNativeSubagent: reg.PreferNativeSubagent, ResolveLeadSubagent: reg.ResolveLeadSubagent, ToolNameScheme: reg.ToolNameScheme, CallFallback: reg.CallFallback, DirectTools: reg.DirectTools, Boards: boards, Records: records}
}

// withConversation binds render to key's hosted conversation, the reply-id
// its connection's token names, unless render already names one. Catalog
// renders need it so transcript.* lists as on the live connection and the
// launch catalog's hash matches the live one.
func withConversation(render mcp.HostedRender, key string) mcp.HostedRender {
	if render.Conversation == "" && key != "" {
		render.Conversation = wsmailbox.ReplyID(key)
	}
	return render
}
