package wsremote

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsattach"
)

type PushPrefsUpsertEnvelope struct {
	V            int             `json:"v"`
	Type         string          `json:"type"`
	PreviewMode  PushPreviewMode `json:"preview_mode"`
	MutedConvIDs []string        `json:"muted_conv_ids"`
	TS           string          `json:"ts"`
}

func (b *Bridge) admitPushPrefs(d PairedDevice, raw []byte) bool {
	var env PushPrefsUpsertEnvelope
	if json.Unmarshal(raw, &env) != nil || env.V != 1 || env.Type != "push_prefs_upsert" {
		return true
	}
	prefs := DevicePushPrefs{PreviewMode: env.PreviewMode, MutedConvIDs: env.MutedConvIDs}
	if _, err := normalizePushPrefs(prefs); err != nil {
		return true
	}
	return b.opts.Store.SetPushPrefs(d.SlotID, prefs) == nil
}

type webPushRequest struct {
	Kind, ConvID, RoomTitle, SenderLabel, HostLabel, Preview string
	Urgent                                                   bool
	TS                                                       time.Time
}

type pushCooldownKey struct{ slotID, convID string }

func (b *Bridge) dropPushCooldown(slotID string) {
	for key := range b.pushAlerts {
		if key.slotID == slotID {
			delete(b.pushAlerts, key)
		}
	}
}

// All callers run on the bridge actor and mark their own sequence space handled
// before enqueueing, including muted rows, so unmute cannot replay stale alerts.
func (b *Bridge) enqueueWebPush(d PairedDevice, seq int64, req webPushRequest) {
	mode, muted, exists := b.opts.Store.pushPreference(d.SlotID, req.ConvID)
	if muted {
		return
	}
	if !exists {
		mode = PushPreviewFull
	}
	now := b.opts.Now()
	for key, last := range b.pushAlerts {
		if now.Sub(last) >= b.opts.PushCooldown {
			delete(b.pushAlerts, key)
		}
	}
	quiet := false
	if req.ConvID != "" {
		key := pushCooldownKey{d.SlotID, req.ConvID}
		last, seen := b.pushAlerts[key]
		quiet = !req.Urgent && seen && now.Sub(last) < b.opts.PushCooldown
		if !quiet {
			if b.pushAlerts == nil {
				b.pushAlerts = map[pushCooldownKey]time.Time{}
			}
			b.pushAlerts[key] = now
		}
	}
	ts := req.TS
	if ts.IsZero() {
		ts = now
	}
	payload := WebPushPayload{Kind: req.Kind, ConvID: req.ConvID, RoomTitle: req.RoomTitle,
		SenderLabel: req.SenderLabel, HostLabel: req.HostLabel, Preview: req.Preview,
		Quiet: quiet, TS: ts.UTC().Format(time.RFC3339)}.Redacted(mode)
	b.pushPending = append(b.pushPending, bridgePush{device: d, seq: seq, payload: payload})
}

func (b *Bridge) outboxPushRequest(row OutboxRow) webPushRequest {
	var p struct {
		SessionReplyID string `json:"session_reply_id"`
		Content        string `json:"content"`
	}
	_ = json.Unmarshal(row.PayloadJSON, &p)
	req := webPushRequest{Kind: WebPushKindReply, ConvID: row.ConvID,
		RoomTitle: b.cachedPushRoomTitle(row.ConvID), HostLabel: b.opts.Store.HostIdentity().HostName, TS: row.CreatedAt}
	for _, entry := range b.lastDirectory {
		if entry.SessionReplyID == p.SessionReplyID {
			req.SenderLabel = entry.SessionLabel
			break
		}
	}
	if row.Kind == "reply" {
		req.Preview = p.Content
	} else {
		req.Kind = WebPushKindTurnEndedNoReply
	}
	return req
}

func (b *Bridge) roomPushRequest(row RoomSyncRow, env RoomSyncEventEnvelope) webPushRequest {
	host := b.opts.Store.HostIdentity().HostName
	if b.mesh != nil {
		host = b.mesh.roomHostLabel(env.OriginHostID)
	}
	return webPushRequest{Kind: WebPushKindRoomSyncEvent, ConvID: env.ConvID,
		RoomTitle: b.cachedPushRoomTitle(env.ConvID), SenderLabel: env.SenderLabel,
		HostLabel: host, Preview: env.Text, TS: row.CreatedAt}
}

func (b *Bridge) approvalPushRequest(row RoomSyncRow) webPushRequest {
	var env TransferApprovalRequest
	if json.Unmarshal(row.PayloadJSON, &env) != nil {
		// A malformed retained row must still alert, without partially decoded metadata.
		env = TransferApprovalRequest{}
	}
	convID := row.ConvID
	if convID == "" {
		convID = env.ConvID
	}
	host := env.SenderHostLabel
	if host == "" {
		host = b.opts.Store.HostIdentity().HostName
	}
	names := make([]string, 0, len(env.Attachments))
	for _, attachment := range env.Attachments {
		// Strip markup before taking the display basename, including private tag paths.
		name := sanitizePushText(attachment.Name, 255)
		names = append(names, wsattach.SanitizeName(name))
	}
	return webPushRequest{Kind: WebPushKindTransferApprovalRequest, Urgent: true, ConvID: convID,
		RoomTitle: b.cachedPushRoomTitle(convID), SenderLabel: env.SenderLabel,
		HostLabel: host, Preview: strings.Join(names, ", "), TS: row.CreatedAt}
}

// Reply and room-event metadata must not reconcile a changed account binding on
// the push path. Omit a cold or stale title and let normal room access reconcile it.
func (s *Store) cachedPushRoomTitle(convID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ""
	}
	if binding := s.rooms.context.Binding; binding != nil &&
		(!s.rooms.bound || s.rooms.binding != binding()) {
		return ""
	}
	return s.rooms.manifests[convID].Manifest.Title
}

func (b *Bridge) cachedPushRoomTitle(convID string) string {
	if m, ok := b.opts.Mailbox.(interface{ cachedPushRoomTitle(string) string }); ok {
		return m.cachedPushRoomTitle(convID)
	}
	return ""
}
