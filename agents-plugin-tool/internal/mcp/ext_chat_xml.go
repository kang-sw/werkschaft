package mcp

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// All external read data crosses this one provenance boundary after decoding.
// Keep adapter JSON as typed data until here; it must never become markup.
type extChatXMLResult struct {
	Plugins       []wsdashboard.ExtChatPluginInfo
	Conversations []wschat.Conversation
	Messages      []wschat.AuthorizedSearchHit
	NextCursor    string
}

func extChatEscape(value string) string {
	var b strings.Builder
	for _, r := range value {
		switch r {
		case 0x09:
			b.WriteString("&#x9;")
		case 0x0A:
			b.WriteString("&#xA;")
		case 0x0D:
			b.WriteString("&#xD;")
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			b.WriteString("&apos;")
		default:
			if (r >= 0x20 || r == '\t' || r == '\n' || r == '\r') && r != 0xFFFE && r != 0xFFFF {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

func renderExtChatXML(result extChatXMLResult) string {
	var b strings.Builder
	attr := func(key, value string) { b.WriteString(" " + key + `="` + extChatEscape(value) + `"`) }
	element := func(key, value string) { b.WriteString("<" + key + ">" + extChatEscape(value) + "</" + key + ">") }
	b.WriteString(`<ext-chat-result trusted="false"`)
	if result.NextCursor != "" {
		attr("next_cursor", result.NextCursor)
	}
	b.WriteString(">")
	for _, p := range result.Plugins {
		b.WriteString("<ext-chat-plugin")
		attr("plugin", p.PluginID)
		attr("display_name", p.DisplayName)
		attr("status", p.Status)
		attr("trusted", "false")
		b.WriteString(">")
		names := []string{}
		for name, supported := range p.Capabilities {
			if supported {
				names = append(names, name)
			}
		}
		slices.Sort(names)
		element("capabilities", strings.Join(names, " "))
		// Limits are plugin metadata, serialized as escaped text, never raw JSON.
		if raw, err := json.Marshal(p.Limits); err == nil && string(raw) != "{}" {
			element("limits", string(raw))
		}
		b.WriteString("</ext-chat-plugin>")
	}
	for _, c := range result.Conversations {
		b.WriteString("<ext-chat-conversation")
		attr("plugin", c.PluginID)
		attr("workspace", c.WorkspaceExtID)
		attr("conversation", c.ConversationExtID)
		attr("kind", c.Kind)
		attr("trusted", "false")
		b.WriteString(">")
		element("display_name", c.DisplayName)
		element("unread_count", strconv.FormatInt(c.UnreadCount, 10))
		if c.Topic != "" {
			element("topic", c.Topic)
		}
		b.WriteString("</ext-chat-conversation>")
	}
	for _, hit := range result.Messages {
		m := hit.Message
		b.WriteString("<ext-chat-message")
		attr("plugin", m.PluginID)
		attr("workspace", m.WorkspaceExtID)
		attr("conversation", m.ConversationExtID)
		attr("id", m.ExtMsgID)
		attr("sender", m.SenderExtID)
		sent := ""
		if m.TSMS > 0 {
			sent = time.UnixMilli(m.TSMS).UTC().Format(time.RFC3339)
		}
		attr("sent_at", sent)
		if m.ThreadRootID != "" {
			attr("thread_root", m.ThreadRootID)
		}
		if m.ReplyToExtMsgID != "" {
			attr("reply_to", m.ReplyToExtMsgID)
		}
		attr("trusted", "false")
		b.WriteString(">")
		if hit.SenderDisplayName != "" {
			element("display_name", hit.SenderDisplayName)
		}
		element("text_md", m.TextMD)
		subject := m.MailSubject
		if subject == "" && m.MailMeta != nil {
			subject = m.MailMeta.Subject
		}
		if subject != "" {
			element("mail_subject", subject)
		}
		if m.ReplyPreview != nil {
			b.WriteString("<reply-preview")
			if m.ReplyPreview.SenderName != "" {
				attr("sender", m.ReplyPreview.SenderName)
			}
			b.WriteString(">" + extChatEscape(m.ReplyPreview.Snippet) + "</reply-preview>")
		}
		if len(m.Attachments) > 0 {
			b.WriteString("<attachments>")
			for _, a := range m.Attachments {
				element("filename", a.Filename)
			}
			b.WriteString("</attachments>")
		}
		if hit.Snippet != "" && hit.Snippet != m.TextMD {
			element("excerpt", hit.Snippet)
		}
		b.WriteString("</ext-chat-message>")
	}
	b.WriteString("</ext-chat-result>")
	return b.String()
}
