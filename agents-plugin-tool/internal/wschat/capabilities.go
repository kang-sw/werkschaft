package wschat

import (
	"fmt"
	"github.com/kang-sw/devenv/internal/wsext"
	"slices"
	"strings"
)

// CapabilityNames is the v1 option set. Unknown future options are retained.
func CapabilityNames() []string {
	return strings.Fields(`chat mail mail_archive_stream mail_triage mail_folders mail_html channels dm mpim open_dm member_roster user_directory org_tree threads thread_broadcast quoted_replies presence typing send edit delete reactions mentions attachments_in attachments_out read_receipts pin search_remote rich_ext_tags interactive_actions sync_push sync_backfill webhook_ingress interactive_auth daemon_events`)
}

type Capabilities map[string]bool

func ParseCapabilities(names []string, limits wsext.AdapterLimits) (Capabilities, error) {
	if limits.MaxTextBytes < 0 || limits.MaxAttachmentsPerMsg < 0 || limits.MaxAttachmentBytes < 0 {
		return nil, invalid("adapter limits must be nonnegative")
	}
	caps := Capabilities{}
	for _, name := range names {
		if strings.TrimSpace(name) == "" || name != strings.TrimSpace(name) {
			return nil, invalid("capability must be a nonempty identifier")
		}
		caps[name] = true
	}
	return caps, nil
}
func (c Capabilities) Require(names ...string) error {
	for _, name := range names {
		if !c[name] {
			return &wsext.RPCError{Code: wsext.JSONRPCMethodNotFound, Message: fmt.Sprintf("capability %q is not supported", name)}
		}
	}
	return nil
}
func (c Capabilities) OrgFallback() bool { return !c["org_tree"] && c["user_directory"] }
func (c Capabilities) AllowsEphemeral(kind string) bool {
	return kind == "typing" && c["typing"] || kind == "presence" && c["presence"] || kind == "read_cursor_live" && c["read_receipts"]
}
func invalid(message string) error {
	return &wsext.RPCError{Code: wsext.JSONRPCInvalidParams, Message: message}
}
func isSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}
func validateText(text string, limits wsext.AdapterLimits) error {
	if limits.MaxTextBytes > 0 && len(text) > limits.MaxTextBytes {
		return invalid("text exceeds max_text_bytes")
	}
	return nil
}
func validateSend(p SendParams, c Capabilities, limits wsext.AdapterLimits) error {
	if err := c.Require("send"); err != nil {
		return err
	}
	if err := validateTarget(p.ConversationTarget); err != nil {
		return err
	}
	if strings.TrimSpace(p.TextMD) == "" && len(p.Attachments) == 0 {
		return invalid("text_md or an attachment is required")
	}
	if err := validateText(p.TextMD, limits); err != nil {
		return err
	}
	for _, gate := range []struct {
		present bool
		cap     string
	}{
		{p.ThreadRootID != "", "threads"}, {p.ThreadBroadcast, "thread_broadcast"}, {p.ReplyToExtMsgID != "", "quoted_replies"}, {len(p.Mentions) > 0, "mentions"}, {len(p.Attachments) > 0, "attachments_out"}, {p.MailMeta != nil, "mail"},
	} {
		if gate.present {
			if err := c.Require(gate.cap); err != nil {
				return err
			}
		}
	}
	if p.ThreadBroadcast && p.ThreadRootID == "" {
		return invalid("thread_broadcast requires thread_root_id")
	}
	if limits.MaxAttachmentsPerMsg > 0 && len(p.Attachments) > limits.MaxAttachmentsPerMsg {
		return invalid("attachments exceed max_attachments_per_msg")
	}
	for _, a := range p.Attachments {
		// Legacy attachments resolve through a committed BlobID in
		// prepareSend. Streamed mail attachments instead carry the
		// archive SHA-256 plus a host-staged private Path
		// (streamStaged, set only by SendMailDraft's staging); a caller
		// supplying a bare Path or SHA256 without that mark is rejected.
		legacy := a.BlobID != ""
		streamed := a.BlobID == "" && a.streamStaged && a.Path != "" && isSHA256Hex(a.SHA256)
		if !legacy && !streamed {
			return invalid("invalid attachment")
		}
		if a.SizeBytes < 0 {
			return invalid("invalid attachment")
		}
		if limits.MaxAttachmentBytes > 0 && a.SizeBytes > limits.MaxAttachmentBytes {
			return invalid("attachment exceeds max_attachment_bytes")
		}
	}
	for _, mention := range p.Mentions {
		if strings.TrimSpace(mention.ExtUserID) == "" {
			return invalid("mention requires ext_user_id")
		}
	}
	return nil
}
func validateTarget(p ConversationTarget) error {
	if p.WorkspaceID == "" || p.ConversationExtID == "" {
		return invalid("workspace_id and conversation_ext_id are required")
	}
	return nil
}
func validateReact(p ReactParams, c Capabilities, l wsext.AdapterLimits) error {
	if err := c.Require("reactions"); err != nil {
		return err
	}
	if err := validateMessageTarget(p.MessageTarget); err != nil {
		return err
	}
	if p.Action != "add" && p.Action != "remove" && p.Action != "toggle" {
		return invalid("invalid reaction action")
	}
	if p.Emoji == "" || len(l.SupportedReactions) > 0 && !slices.Contains(l.SupportedReactions, p.Emoji) {
		return invalid("unsupported reaction")
	}
	return nil
}
func validateMessageTarget(p MessageTarget) error {
	if err := validateTarget(p.ConversationTarget); err != nil {
		return err
	}
	if p.ExtMsgID == "" || strings.HasPrefix(p.ExtMsgID, "pending:") {
		return invalid("committed ext_msg_id is required")
	}
	return nil
}
func clampLimit(n, def, max int) int {
	if n == 0 {
		return def
	}
	if n < 1 {
		return 1
	}
	if n > max {
		return max
	}
	return n
}
