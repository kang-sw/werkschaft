package wsremote

import (
	"encoding/json"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsattach"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

type MeshAttachMail struct {
	MailID      string                `json:"mail_id"`
	FromSession string                `json:"from_session"`
	FromLabel   string                `json:"from_label"`
	ToSession   string                `json:"to_session"`
	Text        string                `json:"text"`
	Hops        int64                 `json:"hops"`
	TransferID  string                `json:"transfer_id"`
	Attachments []wsattach.Descriptor `json:"attachments"`
}

func (m MeshAttachMail) Validate() error {
	if !meshAccountPattern.MatchString(m.MailID) || !wsmailbox.IsValidReplyID(m.FromSession) ||
		!wsmailbox.IsValidReplyID(m.ToSession) || !roomLabel(m.FromLabel) || !utf8.ValidString(m.Text) ||
		m.Hops < 0 || !meshAccountPattern.MatchString(m.TransferID) || wsattach.ValidateList(m.Attachments) != nil {
		return errMeshPayload
	}
	return nil
}

func validOptionalAttachments(list []wsattach.Descriptor) bool {
	return len(list) == 0 || wsattach.ValidateList(list) == nil
}

// Check required zero-valued fields, including size, before typed decoding.
func attachmentListMembers(raw json.RawMessage) bool {
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil || len(list) == 0 {
		return false
	}
	for _, item := range list {
		var obj map[string]json.RawMessage
		if json.Unmarshal(item, &obj) != nil {
			return false
		}
		names := []string{"attach_id", "blob_id", "cek", "nonce", "sha256", "mime", "name", "size", "kind"}
		if _, ok := obj["thumb_b64"]; ok {
			names = append(names, "thumb_b64")
		}
		if !meshRequired(item, names...) {
			return false
		}
	}
	var descriptors []wsattach.Descriptor
	return json.Unmarshal(raw, &descriptors) == nil && wsattach.ValidateList(descriptors) == nil
}

func roomEventWireMembers(raw json.RawMessage) []string {
	names := []string{"origin_event_id", "conv_id", "from_session", "from_label", "text", "hop", "reset_event_id", "manifest"}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return nil
	}
	if attachments, ok := obj["attachments"]; ok {
		if !attachmentListMembers(attachments) {
			return nil
		}
		var recipients []json.RawMessage
		if json.Unmarshal(obj["attachment_recipients"], &recipients) != nil || len(recipients) == 0 {
			return nil
		}
		for _, r := range recipients {
			if !meshRequired(r, "host_id", "session_reply_id") {
				return nil
			}
		}
		names = append(names, "attachments", "attachment_recipients")
	}
	return names
}

func attachMailMembers(raw json.RawMessage) bool {
	var obj map[string]json.RawMessage
	return json.Unmarshal(raw, &obj) == nil && attachmentListMembers(obj["attachments"])
}
