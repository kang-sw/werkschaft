package wsremote

import (
	"encoding/hex"
	"encoding/json"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsattach"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// Approval metadata deliberately has no blob id, nonce, CEK or local path.
type TransferRecipient struct {
	HostID         string `json:"host_id"`
	HostLabel      string `json:"host_label"`
	SessionReplyID string `json:"session_reply_id"`
	SessionLabel   string `json:"session_label"`
}
type TransferDecisionRecipient struct {
	HostID         string `json:"host_id"`
	SessionReplyID string `json:"session_reply_id"`
}
type TransferSkipped struct {
	HostID         string `json:"host_id"`
	HostLabel      string `json:"host_label"`
	SessionReplyID string `json:"session_reply_id"`
}
type TransferApprovalAttachment struct {
	AttachID string `json:"attach_id"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Mime     string `json:"mime"`
	Kind     string `json:"kind"`
	SHA256   string `json:"sha256"`
	ThumbB64 string `json:"thumb_b64,omitempty"`
}
type TransferApprovalRequest struct {
	V                    int                          `json:"v"`
	Type                 string                       `json:"type"`
	EventID              string                       `json:"event_id"`
	TransferID           string                       `json:"transfer_id"`
	SenderHostID         string                       `json:"sender_host_id"`
	SenderHostLabel      string                       `json:"sender_host_label"`
	SenderSessionReplyID string                       `json:"sender_session_reply_id"`
	SenderLabel          string                       `json:"sender_label"`
	ConvID               string                       `json:"conv_id"`
	RoomTitle            string                       `json:"room_title"`
	Recipients           []TransferRecipient          `json:"recipients"`
	TextPreview          string                       `json:"text_preview"`
	Attachments          []TransferApprovalAttachment `json:"attachments"`
	CreatedAt            string                       `json:"created_at"`
	ExpiresAt            string                       `json:"expires_at"`
	TS                   string                       `json:"ts"`
}
type TransferApprovalDecision struct {
	V          int                         `json:"v"`
	Type       string                      `json:"type"`
	TransferID string                      `json:"transfer_id"`
	Decision   string                      `json:"decision"`
	SHA256     []string                    `json:"sha256"`
	Recipients []TransferDecisionRecipient `json:"recipients"`
	TS         string                      `json:"ts"`
}
type TransferApprovalStatus struct {
	V          int               `json:"v"`
	Type       string            `json:"type"`
	EventID    string            `json:"event_id"`
	TransferID string            `json:"transfer_id"`
	Status     string            `json:"status"`
	DecidedBy  string            `json:"decided_by"`
	Reason     string            `json:"reason"`
	Skipped    []TransferSkipped `json:"skipped"`
	TS         string            `json:"ts"`
}

func transferWireError() error { return refusal(InvalidRequest, "invalid transfer envelope") }
func transferStatusValid(s string) bool {
	switch s {
	case "pending_approval", "approved", "denied", "expired", "delivered", "failed":
		return true
	}
	return false
}
func transferHash(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && hex.EncodeToString(b) == s
}
func transferRecipientsValid(rs []TransferDecisionRecipient) bool {
	if len(rs) < 1 || len(rs) > 64 {
		return false
	}
	seen := map[string]bool{}
	for _, r := range rs {
		k := tuple(r.HostID, r.SessionReplyID)
		if !meshHostPattern.MatchString(r.HostID) || !wsmailbox.IsValidReplyID(r.SessionReplyID) || seen[k] {
			return false
		}
		seen[k] = true
	}
	return true
}
func transferMembers(raw []byte, key string, names ...string) bool {
	var obj map[string]json.RawMessage
	var items []json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || json.Unmarshal(obj[key], &items) != nil || items == nil {
		return false
	}
	for _, item := range items {
		if !meshRequired(item, names...) {
			return false
		}
	}
	return true
}
func ParseTransferApprovalDecision(raw []byte) (TransferApprovalDecision, error) {
	var e TransferApprovalDecision
	if !parseRoomEnvelope(raw, &e, []string{"v", "type", "transfer_id", "decision", "sha256", "recipients", "ts"}) || e.V != 1 || e.Type != "transfer_approval_decision" || !meshAccountPattern.MatchString(e.TransferID) || (e.Decision != "approve" && e.Decision != "deny") || !meshUTC(e.TS) || len(e.SHA256) < 1 || len(e.SHA256) > wsattach.MaxAttachments || !transferRecipientsValid(e.Recipients) || !transferMembers(raw, "recipients", "host_id", "session_reply_id") {
		return e, transferWireError()
	}
	for _, h := range e.SHA256 {
		if !transferHash(h) {
			return e, transferWireError()
		}
	}
	return e, nil
}
func ParseTransferApprovalRequest(raw []byte) (TransferApprovalRequest, error) {
	var e TransferApprovalRequest
	if !parseRoomEnvelope(raw, &e, []string{"v", "type", "event_id", "transfer_id", "sender_host_id", "sender_host_label", "sender_session_reply_id", "sender_label", "conv_id", "room_title", "recipients", "text_preview", "attachments", "created_at", "expires_at", "ts"}) || e.V != 1 || e.Type != "transfer_approval_request" || !meshAccountPattern.MatchString(e.TransferID) || !roomIDPattern.MatchString(e.EventID) || !meshHostPattern.MatchString(e.SenderHostID) || !roomLabel(e.SenderHostLabel) || !wsmailbox.IsValidReplyID(e.SenderSessionReplyID) || !roomLabel(e.SenderLabel) || !utf8.ValidString(e.TextPreview) || utf8.RuneCountInString(e.TextPreview) > 280 || !utf8.ValidString(e.RoomTitle) || len(e.RoomTitle) > 256 || !meshUTC(e.CreatedAt) || !meshUTC(e.ExpiresAt) || !meshUTC(e.TS) || !transferMembers(raw, "recipients", "host_id", "host_label", "session_reply_id", "session_label") {
		return e, transferWireError()
	}
	rs := make([]TransferDecisionRecipient, 0, len(e.Recipients))
	for _, r := range e.Recipients {
		if !roomLabel(r.HostLabel) || !roomLabel(r.SessionLabel) {
			return e, transferWireError()
		}
		rs = append(rs, TransferDecisionRecipient{r.HostID, r.SessionReplyID})
	}
	if !transferRecipientsValid(rs) || len(e.Attachments) < 1 || len(e.Attachments) > wsattach.MaxAttachments {
		return e, transferWireError()
	}
	var obj map[string]json.RawMessage
	_ = json.Unmarshal(raw, &obj)
	var items []json.RawMessage
	_ = json.Unmarshal(obj["attachments"], &items)
	seen := map[string]bool{}
	for i, a := range e.Attachments {
		names := []string{"attach_id", "name", "size", "mime", "kind", "sha256"}
		if a.ThumbB64 != "" {
			names = append(names, "thumb_b64")
		}
		// Descriptor validation also validates thumbnail framing and display names.
		d := wsattach.Descriptor{AttachID: a.AttachID, BlobID: "00000000000000000000000000000000", CEK: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", Nonce: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", Name: a.Name, Size: a.Size, Mime: a.Mime, Kind: a.Kind, SHA256: a.SHA256, ThumbB64: a.ThumbB64}
		if !meshRequired(items[i], names...) || wsattach.ValidateList([]wsattach.Descriptor{d}) != nil || seen[a.AttachID] {
			return e, transferWireError()
		}
		seen[a.AttachID] = true
	}
	return e, nil
}
func ParseTransferApprovalStatus(raw []byte) (TransferApprovalStatus, error) {
	var e TransferApprovalStatus
	if !parseRoomEnvelope(raw, &e, []string{"v", "type", "event_id", "transfer_id", "status", "decided_by", "reason", "skipped", "ts"}) || e.V != 1 || e.Type != "transfer_approval_status" || !roomIDPattern.MatchString(e.EventID) || !meshAccountPattern.MatchString(e.TransferID) || !transferStatusValid(e.Status) || (e.DecidedBy != "" && !relayIDPattern.MatchString(e.DecidedBy)) || !utf8.ValidString(e.Reason) || !meshUTC(e.TS) || !transferMembers(raw, "skipped", "host_id", "host_label", "session_reply_id") {
		return e, transferWireError()
	}
	for _, r := range e.Skipped {
		if !meshHostPattern.MatchString(r.HostID) || !roomLabel(r.HostLabel) || !wsmailbox.IsValidReplyID(r.SessionReplyID) {
			return e, transferWireError()
		}
	}
	return e, nil
}
