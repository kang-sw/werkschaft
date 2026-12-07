package wsremote

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func approvalPushFixture(t *testing.T) (*bridgeTestFixture, PairedDevice) {
	t.Helper()
	f := newBridgeTestFixture(t, false)
	d, _ := f.seed("approval-push")
	d = enablePayloadPush(t, f, d)
	f.opts.PushCooldown = 20 * time.Second
	var err error
	f.bridge, err = NewBridge(f.opts)
	if err != nil {
		t.Fatal(err)
	}
	return f, d
}

func approvalPushRow(seq int64, now time.Time) RoomSyncRow {
	raw, _ := json.Marshal(TransferApprovalRequest{ConvID: "envelope-conv", RoomTitle: "Untrusted envelope title",
		SenderLabel: "Sender", SenderHostLabel: "Sender PC", TextPreview: "Private message <ws:attach path='/secret/body'/>",
		Attachments: []TransferApprovalAttachment{{Name: "/private/files/report.pdf"}, {Name: `C:\private\photo.png`},
			{Name: `<ws:attach path="/secret/hidden"/>`}}})
	return RoomSyncRow{Seq: seq, Kind: "transfer_approval_request", ConvID: "conv", PayloadJSON: raw, CreatedAt: now}
}

func queuedApprovalPayload(t *testing.T, f *bridgeTestFixture, d PairedDevice, row RoomSyncRow) WebPushPayload {
	t.Helper()
	before := len(f.bridge.pushPending)
	f.bridge.queueRoomPush(d, row)
	if len(f.bridge.pushPending) != before+1 {
		t.Fatalf("push count=%d want=%d", len(f.bridge.pushPending), before+1)
	}
	var payload WebPushPayload
	if err := json.Unmarshal(marshalWebPushPayload(f.bridge.pushPending[before].payload), &payload); err != nil {
		t.Fatal(err)
	}
	return payload
}

func TestApprovalPushUrgentInsideCooldownAndStatusQuiet(t *testing.T) {
	f, d := approvalPushFixture(t)
	b := f.bridge
	b.queuePush(d, payloadReply(1, "conv", "first", f.now()))
	if len(b.pushPending) != 1 || b.pushPending[0].payload.Quiet {
		t.Fatal("first reply did not alert")
	}
	f.clock.Add(int64(10 * time.Second))
	b.queuePush(d, payloadReply(2, "conv", "burst", f.now()))
	if !b.pushPending[1].payload.Quiet {
		t.Fatal("non-urgent reply bypassed cooldown")
	}
	approval := queuedApprovalPayload(t, f, d, approvalPushRow(1, f.now()))
	if approval.Quiet || approval.Kind != WebPushKindTransferApprovalRequest {
		t.Fatalf("urgent approval=%+v", approval)
	}
	// The urgent alert stamps the existing cooldown key. Past the original
	// reply window, a status and room event still quietly replace that alert.
	f.clock.Add(int64(11 * time.Second))
	status := RoomSyncRow{Seq: 2, Kind: "transfer_approval_status", ConvID: "conv", CreatedAt: f.now()}
	got := queuedApprovalPayload(t, f, d, status)
	if got.Kind != WebPushKindRemoteActivity || got.ConvID != "conv" || !got.Quiet || got.Preview != "" {
		t.Fatalf("status=%+v", got)
	}
	raw, _ := json.Marshal(RoomSyncEventEnvelope{ConvID: "conv", Role: "agent", Text: "room burst"})
	room := queuedApprovalPayload(t, f, d, RoomSyncRow{Seq: 3, Kind: "room_sync_event", PayloadJSON: raw})
	if !room.Quiet || room.Kind != WebPushKindRoomSyncEvent {
		t.Fatalf("room=%+v", room)
	}
}

func TestApprovalPushPrivacyModes(t *testing.T) {
	for _, mode := range []PushPreviewMode{PushPreviewFull, PushPreviewSenderOnly, PushPreviewGeneric} {
		t.Run(string(mode), func(t *testing.T) {
			f, d := approvalPushFixture(t)
			setPayloadPrefs(t, f, d, mode)
			f.mailbox.mu.Lock()
			f.mailbox.rooms.bound = true
			f.mailbox.rooms.binding = f.store.meshBinding()
			f.mailbox.rooms.manifests["conv"] = roomState{Manifest: RoomManifest{Title: "Cached room"}}
			f.mailbox.mu.Unlock()
			p := queuedApprovalPayload(t, f, d, approvalPushRow(1, f.now()))
			if p.Kind != WebPushKindTransferApprovalRequest || p.ConvID != "conv" || p.Quiet || p.TS != f.now().Format(time.RFC3339) {
				t.Fatalf("approval=%+v", p)
			}
			if mode == PushPreviewGeneric {
				want := WebPushPayload{V: 1, Kind: WebPushKindTransferApprovalRequest, ConvID: "conv", TS: p.TS}
				if !reflect.DeepEqual(p, want) {
					t.Fatalf("generic=%+v want=%+v", p, want)
				}
				return
			}
			if p.RoomTitle != "Cached room" || p.SenderLabel != "Sender" || p.HostLabel != "Sender PC" {
				t.Fatalf("metadata=%+v", p)
			}
			if mode == PushPreviewSenderOnly && p.Preview != "" {
				t.Fatalf("sender-only=%+v", p)
			}
			if mode == PushPreviewFull && p.Preview != "report.pdf, photo.png, [attachment]" {
				t.Fatalf("filename preview=%q", p.Preview)
			}
			wire := string(marshalWebPushPayload(p))
			for _, secret := range []string{"ws:attach", "/private", `C:\`, "Private message", "secret", "Untrusted"} {
				if strings.Contains(wire, secret) {
					t.Fatalf("payload leaked %q: %s", secret, wire)
				}
			}
		})
	}
}

func TestApprovalPushMuteHandledWithoutReplay(t *testing.T) {
	f, d := approvalPushFixture(t)
	setPayloadPrefs(t, f, d, PushPreviewFull, "conv")
	row := approvalPushRow(1, f.now())
	f.bridge.queueRoomPush(d, row)
	if len(f.bridge.pushPending) != 0 || !f.bridge.roomSync.pushed[row.Seq] {
		t.Fatal("muted urgent approval was queued or not marked handled")
	}
	if len(f.bridge.pushAlerts) != 0 {
		t.Fatal("muted approval consumed cooldown")
	}
	setPayloadPrefs(t, f, d, PushPreviewFull)
	f.bridge.queueRoomPush(d, row)
	if len(f.bridge.pushPending) != 0 {
		t.Fatal("unmute replayed urgent approval")
	}
	row.Seq++
	queuedApprovalPayload(t, f, d, row)
}

func TestApprovalPushCachedTitleAndMalformedFallbackWithoutIO(t *testing.T) {
	f, d := approvalPushFixture(t)
	current := f.store.meshBinding()
	f.mailbox.mu.Lock()
	f.mailbox.rooms.bound = true
	f.mailbox.rooms.binding = current
	f.mailbox.rooms.manifests["conv"] = roomState{Manifest: RoomManifest{Title: "Cached room"}}
	f.mailbox.mu.Unlock()
	// As in TestPushTitlesUseOnlyCurrentRAM, stale/cold binding must not
	// reconcile. Close the mailbox SQL connection too, so fallback reads fail.
	if err := f.mailbox.conn.Close(); err != nil {
		t.Fatal(err)
	}
	before := f.store.Counters()
	if p := queuedApprovalPayload(t, f, d, approvalPushRow(1, f.now())); p.RoomTitle != "Cached room" {
		t.Fatalf("cached=%+v", p)
	}
	f.mailbox.mu.Lock()
	next := current
	next.Epoch++
	f.mailbox.rooms.context.Binding = func() meshBinding { return next }
	f.mailbox.mu.Unlock()
	if p := queuedApprovalPayload(t, f, d, approvalPushRow(2, f.now())); p.RoomTitle != "" {
		t.Fatalf("stale=%+v", p)
	}
	f.mailbox.mu.Lock()
	f.mailbox.rooms.context.Binding = func() meshBinding { return current }
	f.mailbox.rooms.bound = false
	f.mailbox.mu.Unlock()
	if p := queuedApprovalPayload(t, f, d, approvalPushRow(3, f.now())); p.RoomTitle != "" {
		t.Fatalf("cold=%+v", p)
	}
	row := approvalPushRow(4, f.now())
	row.ConvID = ""
	var env TransferApprovalRequest
	_ = json.Unmarshal(row.PayloadJSON, &env)
	env.SenderHostLabel = ""
	row.PayloadJSON, _ = json.Marshal(env)
	p := queuedApprovalPayload(t, f, d, row)
	if p.ConvID != env.ConvID || p.HostLabel != f.store.HostIdentity().HostName {
		t.Fatalf("envelope conv / host fallback=%+v", p)
	}
	row = approvalPushRow(5, f.now())
	row.PayloadJSON = json.RawMessage(`{"sender_label":"partial", "attachments":false}`)
	p = queuedApprovalPayload(t, f, d, row)
	if p.Kind != WebPushKindTransferApprovalRequest || p.ConvID != "conv" || p.Quiet || p.Preview != "" || p.SenderLabel != "" {
		t.Fatalf("malformed fallback=%+v", p)
	}
	if after := f.store.Counters(); after != before {
		t.Fatalf("approval push touched storage: %+v -> %+v", before, after)
	}
	if f.mailbox.rooms.bound || f.mailbox.rooms.binding != current {
		t.Fatal("approval push reconciled account binding")
	}
}
