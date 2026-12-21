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

	extChatMailListTool = "ext.chat.list_linked_mail_drafts"
	extChatMailGetTool  = "ext.chat.get_linked_mail_draft"
	extChatMailEditTool = "ext.chat.propose_mail_draft_edit"
)

func isExtChatTool(name string) bool {
	switch name {
	case extChatListTool, extChatGetTool, extChatSearchTool, extChatMessageTool, extChatReactionTool,
		extChatMailListTool, extChatMailGetTool, extChatMailEditTool:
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
	return generatedToolDefsByNames("ext.chat.list_conversations", "ext.chat.get_messages", "ext.chat.search", "ext.chat.propose_message", "ext.chat.propose_reaction", "ext.chat.list_linked_mail_drafts", "ext.chat.get_linked_mail_draft", "ext.chat.propose_mail_draft_edit")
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
		case "limit", "expected_revision":
			n, ok := value.(float64)
			if integer, isInt := value.(int); isInt {
				n, ok = float64(integer), true
			}
			if !ok || n < 1 || math.IsNaN(n) || math.IsInf(n, 0) || n != math.Trunc(n) {
				return fmt.Errorf("%s must be a positive integer", key)
			}
			if key == "expected_revision" && n > float64(extChatMaxSafeRevision) {
				return fmt.Errorf("%s must be a positive safe integer", key)
			}
		case "summary", "subject", "body":
			// Present edit fields must be strings (empty clears); body
			// presence itself is enforced by the schema-required check.
			if _, ok := value.(string); !ok {
				return fmt.Errorf("%s must be a string", key)
			}
		case "to", "cc", "bcc":
			if _, ok := extChatStringSlice(value); !ok {
				return fmt.Errorf("%s must be an array of strings", key)
			}
		case "mail_meta":
			if _, err := extChatMailMetaArg(value); err != nil {
				return err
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
	if focus, _ := args["focus_mode"].(string); focus != "" && focus != "requested" && focus != "background" {
		return fmt.Errorf("focus_mode must be requested or background")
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
	if name == extChatMailListTool || name == extChatMailGetTool || name == extChatMailEditTool {
		return s.handleExtChatMail(ctx, id, name, args, svc)
	}
	return s.handleExtChatProposal(ctx, id, name, args, svc)
}
