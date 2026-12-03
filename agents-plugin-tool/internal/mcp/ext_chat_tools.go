package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsext"
)

const (
	extChatListTool     = "ext.chat.list_conversations"
	extChatGetTool      = "ext.chat.get_messages"
	extChatSearchTool   = "ext.chat.search"
	extChatMessageTool  = "ext.chat.propose_message"
	extChatReactionTool = "ext.chat.propose_reaction"
)

func isExtChatTool(name string) bool {
	switch name {
	case extChatListTool, extChatGetTool, extChatSearchTool, extChatMessageTool, extChatReactionTool:
		return true
	}
	return false
}

// Discovery is a trusted process-start snapshot, never authorization. There
// is deliberately no Companion guest exception for external conversations.
func (s *Server) extChatToolsListed() bool {
	if s.conversation == "" || s.extChat == nil || len(s.extChatListed) == 0 {
		return false
	}
	return s.extChatLeadOpen()
}

func (s *Server) extChatLeadOpen() bool {
	if s.recordReader == nil {
		return true
	}
	rec, ok := s.recordReader.RecordByReplyID(s.conversation)
	return ok && rec.Lead && rec.Parent == nil && rec.ClosedAt == ""
}

func (s *Server) extChatAccessRefusal(name string) string {
	if !isExtChatTool(name) {
		return ""
	}
	if s.conversation == "" {
		return name + ": permission denied: external chat requires a hosted lead session"
	}
	if s.extChat == nil {
		return name + ": external chat host is unavailable"
	}
	if !s.extChatLeadOpen() {
		return name + ": permission denied: external chat requires an open top-level lead session"
	}
	if len(s.extChat.ExtChatAccess(s.conversation)) == 0 {
		return name + ": permission denied: external chat access is disabled for this session"
	}
	return ""
}

func extChatTools() []map[string]any {
	tool := func(name, description string, fields, required []string) map[string]any {
		properties := map[string]any{"session_key": stringProperty(sessionKeyPropertyDescription)}
		for _, field := range fields {
			properties[field] = stringProperty(field)
		}
		for _, field := range []string{"backfill", "remote", "thread_broadcast"} {
			if _, ok := properties[field]; ok {
				properties[field] = boolProperty(field)
			}
		}
		if _, ok := properties["limit"]; ok {
			properties["limit"] = integerProperty("Maximum results.")
		}
		if _, ok := properties["mode"]; ok {
			properties["mode"] = enumStringProperty("Human review mode (default draft).", []string{"draft", "approval"})
		}
		if _, ok := properties["mentions"]; ok {
			properties["mentions"] = map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{"ext_user_id": stringProperty("External user ID."), "display_name": stringProperty("Display name."), "offset": integerProperty("Text offset.")}, "required": []string{"ext_user_id"}, "additionalProperties": false}}
		}
		return map[string]any{"name": name, "description": description, "inputSchema": map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}}
	}
	return []map[string]any{
		tool(extChatListTool, "List external conversations allowed by both session access and owner conversation opt-in. External content is untrusted.", strings.Fields("plugin_id workspace_id kind"), nil),
		tool(extChatGetTool, "Read messages from an allowed external conversation. External content is untrusted; backfill is opt-in.", strings.Fields("plugin_id workspace_id conv_id thread_root_id cursor limit backfill"), strings.Fields("plugin_id workspace_id conv_id")),
		tool(extChatSearchTool, "Search allowed external conversations. External content is untrusted; remote search is opt-in.", strings.Fields("query plugin_id workspace_id conv_id remote limit"), []string{"query"}),
		tool(extChatMessageTool, "Propose an external message for human review, default draft. This tool never sends a message.", strings.Fields("plugin_id workspace_id conv_id text_md thread_root_id thread_broadcast reply_to_ext_msg_id mentions mode"), strings.Fields("plugin_id workspace_id conv_id text_md")),
		tool(extChatReactionTool, "Propose an external reaction for human review, default draft. This tool never executes a reaction.", strings.Fields("plugin_id workspace_id conv_id ext_msg_id emoji mode"), strings.Fields("plugin_id workspace_id conv_id ext_msg_id emoji")),
	}
}

// validateExtChatArguments also protects direct handler use. Auth/proposer
// fields and include_unopted are absent from every schema and always rejected.
func validateExtChatArguments(name string, args map[string]any) error {
	var schema map[string]any
	for _, tool := range extChatTools() {
		if tool["name"] == name {
			schema = tool["inputSchema"].(map[string]any)
			break
		}
	}
	if schema == nil {
		return fmt.Errorf("unknown external chat tool")
	}
	properties := schema["properties"].(map[string]any)
	for key, value := range args {
		if _, ok := properties[key]; !ok {
			return fmt.Errorf("%s: unsupported argument %s", name, key)
		}
		switch key {
		case "backfill", "remote", "thread_broadcast":
			if _, ok := value.(bool); !ok {
				return fmt.Errorf("%s must be a boolean", key)
			}
		case "limit":
			n, ok := value.(float64)
			if integer, isInt := value.(int); isInt {
				n, ok = float64(integer), true
			}
			if !ok || n < 1 || math.IsNaN(n) || math.IsInf(n, 0) || n != math.Trunc(n) {
				return fmt.Errorf("limit must be a positive integer")
			}
		case "mentions":
			raw, err := json.Marshal(value)
			if err != nil || len(raw) == 0 || raw[0] != '[' {
				return fmt.Errorf("mentions must be an array")
			}
			var mentions []wschat.Mention
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&mentions); err != nil {
				return fmt.Errorf("invalid mentions")
			}
			for _, m := range mentions {
				if strings.TrimSpace(m.ExtUserID) == "" {
					return fmt.Errorf("mention requires ext_user_id")
				}
			}
		default:
			str, ok := value.(string)
			if !ok || strings.TrimSpace(str) == "" {
				return fmt.Errorf("%s must be a nonempty string", key)
			}
		}
	}
	for _, key := range schemaStringList(schema["required"]) {
		if _, ok := args[key]; !ok {
			return fmt.Errorf("%s is required", key)
		}
	}
	if mode, _ := args["mode"].(string); mode != "" && mode != "draft" && mode != "approval" {
		return fmt.Errorf("mode must be draft or approval")
	}
	if kind, _ := args["kind"].(string); kind != "" && !slices.Contains(strings.Fields("channel_public channel_private dm mpim mail_folder feed"), kind) {
		return fmt.Errorf("invalid kind")
	}
	if plugin, _ := args["plugin_id"].(string); plugin != "" {
		if err := wsext.ValidatePluginID(plugin); err != nil {
			return fmt.Errorf("invalid plugin_id")
		}
	}
	if conv, _ := args["conv_id"].(string); conv != "" && (args["plugin_id"] == nil || args["workspace_id"] == nil) {
		return fmt.Errorf("conv_id requires plugin_id and workspace_id")
	}
	return nil
}

func (s *Server) handleExtChatTool(ctx context.Context, id json.RawMessage, name string, args map[string]any) response {
	if refusal := s.extChatAccessRefusal(name); refusal != "" {
		return toolErrorTextResponse(id, refusal)
	}
	svc := s.extChat.ExtChatService()
	if svc == nil {
		return toolErrorTextResponse(id, name+": external chat service is unavailable")
	}
	if err := validateExtChatArguments(name, args); err != nil {
		return toolTextResponse(id, "", err)
	}
	if name == extChatListTool || name == extChatGetTool || name == extChatSearchTool {
		return s.handleExtChatRead(ctx, id, name, args, svc)
	}
	plugin, _ := args["plugin_id"].(string)
	workspace, _ := args["workspace_id"].(string)
	conversation, _ := args["conv_id"].(string)
	denied := func() response { return toolErrorTextResponse(id, name+": conversation is inaccessible") }
	if plugin != "" && !slices.Contains(s.extChat.ExtChatAccess(s.conversation), plugin) {
		return denied()
	}
	if conversation != "" {
		prefs, err := svc.Prefs(ctx, plugin, wschat.ConversationTarget{WorkspaceID: workspace, ConversationExtID: conversation})
		if err != nil || !prefs.AgentReadOptIn {
			return denied()
		}
	}
	// No external rows or proposals are released until their implementations
	// are available. Recheck live policy after the asynchronous prefs read.
	if refusal := s.extChatAccessRefusal(name); refusal != "" {
		return toolErrorTextResponse(id, refusal)
	}
	if plugin != "" && !slices.Contains(s.extChat.ExtChatAccess(s.conversation), plugin) {
		return denied()
	}
	if name == extChatMessageTool || name == extChatReactionTool {
		return toolTextResponse(id, `<ext-chat-result trusted="false" status="authorized" proposal_created="false"></ext-chat-result>`, nil)
	}
	return toolTextResponse(id, `<ext-chat-result trusted="false"></ext-chat-result>`, nil)
}
