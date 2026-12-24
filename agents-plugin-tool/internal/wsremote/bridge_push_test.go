package wsremote

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type payloadPushCapture struct{ sent chan WebPushPayload }

func (p *payloadPushCapture) Send(_ context.Context, _ DevicePushRecord, payload WebPushPayload) (bool, error) {
	p.sent <- payload
	return false, nil
}

func receivePushPayload(t *testing.T, p *payloadPushCapture) WebPushPayload {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case payload := <-p.sent:
		// Observe the serialized plaintext that the real sender encrypts.
		var wire WebPushPayload
		if err := json.Unmarshal(marshalWebPushPayload(payload), &wire); err != nil {
			t.Fatal(err)
		}
		return wire
	case <-timer.C:
		t.Fatal("missing push payload")
		return WebPushPayload{}
	}
}

func enablePayloadPush(t *testing.T, f *bridgeTestFixture, d PairedDevice) PairedDevice {
	t.Helper()
	d.Push = &DevicePushRecord{Endpoint: "https://push.invalid/sub"}
	if err := f.store.UpsertDevice(d); err != nil {
		t.Fatal(err)
	}
	return d
}

func setPayloadPrefs(t *testing.T, f *bridgeTestFixture, d PairedDevice, mode PushPreviewMode, muted ...string) {
	t.Helper()
	if err := f.store.SetPushPrefs(d.SlotID, DevicePushPrefs{mode, muted}); err != nil {
		t.Fatal(err)
	}
}

func payloadReply(seq int64, conv, preview string, ts time.Time) OutboxRow {
	raw, _ := json.Marshal(map[string]string{"session_reply_id": "session", "content": preview})
	return OutboxRow{Seq: seq, Kind: "reply", ConvID: conv, CreatedAt: ts, PayloadJSON: raw}
}

func TestPushPrefsStoreRecoveryDeletionAndMemoryReads(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	d, _ := f.seed("prefs-device")
	prefs := DevicePushPrefs{PushPreviewSenderOnly, []string{"z", "a", "z"}}
	if err := f.store.SetPushPrefs(d.SlotID, prefs); err != nil {
		t.Fatal(err)
	}
	prefs.MutedConvIDs[0] = "changed"
	before := f.store.Counters()
	got, ok := f.store.PushPrefs(d.SlotID)
	if !ok || !reflect.DeepEqual(got.MutedConvIDs, []string{"a", "z"}) {
		t.Fatalf("prefs=%+v, %v", got, ok)
	}
	got.MutedConvIDs[0] = "mutated"
	if again, _ := f.store.PushPrefs(d.SlotID); again.MutedConvIDs[0] != "a" {
		t.Fatal("read leaked mutable slice")
	}
	mode, muted, exists := f.store.pushPreference(d.SlotID, "z")
	if mode != PushPreviewSenderOnly || !muted || !exists {
		t.Fatal("cached mute lookup failed")
	}
	if err := f.store.SetPushPrefs(d.SlotID, DevicePushPrefs{PushPreviewSenderOnly, []string{"z", "a", "a"}}); err != nil {
		t.Fatal(err)
	}
	if after := f.store.Counters(); after != before {
		t.Fatalf("RAM reads/unchanged update touched storage: before=%+v after=%+v", before, after)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := openFixtureBridgeStore(t, filepath.Join(f.dir, BridgeDBName), BridgeStoreOptions{Now: f.now})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	restored, ok := reopened.PushPrefs(d.SlotID)
	if !ok || restored.PreviewMode != PushPreviewSenderOnly || !reflect.DeepEqual(restored.MutedConvIDs, []string{"a", "z"}) {
		t.Fatalf("restored=%+v %v", restored, ok)
	}
	if err := reopened.DeleteDevice(d.DeviceID); err != nil {
		t.Fatal(err)
	}
	if _, ok := reopened.PushPrefs(d.SlotID); ok {
		t.Fatal("deleted device kept RAM prefs")
	}
	var count int
	if err := reopened.conn.QueryRowContext(context.Background(), "SELECT count(*) FROM remote_push_prefs WHERE slot_id=?", d.SlotID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("deleted prefs rows=%d err=%v", count, err)
	}
	// An orphan preference row can also be removed by slot id.
	if err := reopened.SetPushPrefs("orphan", DevicePushPrefs{PreviewMode: PushPreviewGeneric}); err != nil {
		t.Fatal(err)
	}
	if err := reopened.DeleteDevice("orphan"); err != nil {
		t.Fatal(err)
	}
	if _, ok := reopened.PushPrefs("orphan"); ok {
		t.Fatal("orphan prefs survived delete")
	}
}

func TestPushPrefsEnvelopeValidationAndRetry(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	d, key := f.seed("prefs-envelope")
	f.start()
	valid := PushPrefsUpsertEnvelope{V: 1, Type: "push_prefs_upsert", PreviewMode: PushPreviewFull, MutedConvIDs: []string{"z", "a", "z"}}
	f.inbound(d, key, 1, "prefs-valid", valid)
	want, ok := f.store.PushPrefs(d.SlotID)
	if !ok || !reflect.DeepEqual(want.MutedConvIDs, []string{"a", "z"}) {
		t.Fatalf("admitted prefs=%+v %v", want, ok)
	}
	f.mock.take()
	tooMany := make([]string, 1025)
	for i := range tooMany {
		tooMany[i] = "c"
	}
	invalid := []PushPrefsUpsertEnvelope{
		{V: 2, Type: "push_prefs_upsert", PreviewMode: PushPreviewFull},
		{V: 1, Type: "push_prefs_upsert", PreviewMode: "unknown"},
		{V: 1, Type: "push_prefs_upsert", PreviewMode: PushPreviewFull, MutedConvIDs: tooMany},
		{V: 1, Type: "push_prefs_upsert", PreviewMode: PushPreviewFull, MutedConvIDs: []string{""}},
		{V: 1, Type: "push_prefs_upsert", PreviewMode: PushPreviewFull, MutedConvIDs: []string{strings.Repeat("한", 86)}},
	}
	seq := uint64(2)
	for _, env := range invalid {
		writes := f.store.Counters().SQLWrites
		f.inbound(d, key, seq, fmt.Sprintf("invalid-%d", seq), env)
		if f.cursor() != seq {
			t.Fatalf("invalid envelope not ACKed: %d", seq)
		}
		got, _ := f.store.PushPrefs(d.SlotID)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("invalid envelope changed prefs: %+v", got)
		}
		// Only the relay watermark advances; no prefs delta was committed.
		if f.store.Counters().SQLWrites != writes+1 {
			t.Fatal("invalid prefs committed storage")
		}
		var ack uint64
		for _, sent := range f.mock.take() {
			if sent.Kind == TransportSendAck {
				ack = sent.UpToSeq
			}
		}
		if ack != seq {
			t.Fatalf("ACK=%d want=%d", ack, seq)
		}
		seq++
	}
	// Storage failure retains the relay cursor and the last committed RAM view.
	f.store.mu.Lock()
	_, err := f.store.conn.ExecContext(context.Background(), "CREATE TRIGGER prefs_fail BEFORE UPDATE ON remote_push_prefs BEGIN SELECT RAISE(ABORT, 'prefs write failure'); END")
	f.store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	valid.PreviewMode = PushPreviewGeneric
	f.inbound(d, key, seq, "prefs-retry", valid)
	if f.cursor() != seq-1 {
		t.Fatal("failed prefs write advanced cursor")
	}
	if got, _ := f.store.PushPrefs(d.SlotID); !reflect.DeepEqual(got, want) {
		t.Fatal("failed commit published RAM")
	}
	f.store.mu.Lock()
	_, err = f.store.conn.ExecContext(context.Background(), "DROP TRIGGER prefs_fail")
	f.store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	f.command(func() { f.clock.Add(int64(f.opts.RetryInitial)) })
	if f.cursor() != seq {
		t.Fatal("prefs write did not retry")
	}
	if got, _ := f.store.PushPrefs(d.SlotID); got.PreviewMode != PushPreviewGeneric {
		t.Fatal("retried prefs missing")
	}
}

func TestPushMuteKeepsDeliveryAndAcknowledgement(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	d, key := f.seed("muted-device")
	d = enablePayloadPush(t, f, d)
	setPayloadPrefs(t, f, d, PushPreviewFull, "muted-conv")
	capture := &payloadPushCapture{make(chan WebPushPayload, 16)}
	f.opts.PushSender = capture
	f.start()
	f.inbound(d, key, 1, "muted-human", bridgeTestMessage("muted-human", "muted-conv", "session"))
	delivery := roomRuntimeDelivery(t, f)
	if err := f.mailbox.SendReply("session", delivery.Handle, "muted reply"); err != nil {
		t.Fatal(err)
	}
	f.command(func() {})
	rows, err := f.mailbox.ListPendingOutbox(d.DeviceID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var reply OutboxRow
	for _, row := range rows {
		if row.Kind == "reply" {
			reply = row
		}
	}
	if reply.Seq == 0 {
		t.Fatal("mute blocked message delivery")
	}
	f.command(func() {
		if !f.bridge.pushed[reply.Seq] {
			t.Error("muted row not marked handled")
		}
		if len(capture.sent) != 0 || len(f.bridge.pushPending) != 0 {
			t.Error("muted reply queued push")
		}
	})
	setPayloadPrefs(t, f, d, PushPreviewFull)
	f.command(func() {
		f.bridge.queuePush(d, reply)
		if len(f.bridge.pushPending) != 0 {
			t.Error("unmute replayed a stale push")
		}
	})
	delivered := false
	for _, sent := range f.mock.take() {
		if sent.Kind != TransportSendEnvelope {
			continue
		}
		if env := f.open(d, key, sent); env["type"] == "reply" && env["text"] == "muted reply" {
			delivered = true
		}
		f.event(TransportEvent{Kind: TransportEventAccepted, SlotID: d.SlotID, EnvelopeID: sent.EnvelopeID})
	}
	if !delivered {
		t.Fatal("muted reply was not delivered encrypted")
	}
	f.waitPending(d.DeviceID, 0)
}

func TestPushPayloadPrivacyAndCooldown(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	d, _ := f.seed("rich-device")
	d = enablePayloadPush(t, f, d)
	setPayloadPrefs(t, f, d, PushPreviewFull)
	capture := &payloadPushCapture{make(chan WebPushPayload, 32)}
	f.opts.PushSender = capture
	f.opts.PushCooldown = 20 * time.Second
	f.start()
	queue := func(seq int64, preview string) WebPushPayload {
		t.Helper()
		f.command(func() { f.bridge.queuePush(d, payloadReply(seq, "conv", preview, f.now())) })
		return receivePushPayload(t, capture)
	}
	first := queue(1, "first <ws:attach path='secret'/>")
	if first.Kind != WebPushKindReply || first.ConvID != "conv" || first.SenderLabel != "private session" ||
		first.HostLabel != "integration PC" || first.Quiet || strings.Contains(first.Preview, "ws:attach") || strings.Contains(first.Preview, "secret") ||
		first.TS != f.now().Format(time.RFC3339) {
		t.Fatalf("first payload=%+v", first)
	}
	f.clock.Add(int64(time.Second))
	second := queue(2, "newest")
	if !second.Quiet || second.Preview != "newest" {
		t.Fatalf("burst payload=%+v", second)
	}
	setPayloadPrefs(t, f, d, PushPreviewSenderOnly)
	sender := queue(3, "private")
	if sender.Preview != "" || sender.SenderLabel != first.SenderLabel || sender.HostLabel != first.HostLabel || !sender.Quiet {
		t.Fatalf("sender-only=%+v", sender)
	}
	setPayloadPrefs(t, f, d, PushPreviewGeneric)
	generic := queue(4, "private")
	if generic.ConvID != "conv" || generic.Kind != WebPushKindReply || !generic.Quiet || generic.TS == "" ||
		generic.Preview != "" || generic.SenderLabel != "" || generic.RoomTitle != "" || generic.HostLabel != "" {
		t.Fatalf("generic=%+v", generic)
	}
	setPayloadPrefs(t, f, d, PushPreviewFull)
	// Quiet replacements never extend the original alert window.
	f.clock.Add(int64(19 * time.Second))
	if after := queue(5, "after window"); after.Quiet {
		t.Fatalf("expired cooldown=%+v", after)
	}
	f.command(func() {
		f.bridge.enqueueWebPush(d, 6, webPushRequest{Kind: "urgent-test", ConvID: "conv", Preview: "urgent", Urgent: true, TS: f.now()})
	})
	if urgent := receivePushPayload(t, capture); urgent.Quiet || urgent.Kind != "urgent-test" {
		t.Fatalf("urgent=%+v", urgent)
	}
	if next := queue(7, "after urgent"); !next.Quiet {
		t.Fatal("urgent did not record alert time")
	}
	f.event(TransportEvent{Kind: TransportEventDeviceOnline, SlotID: d.SlotID})
	f.event(TransportEvent{Kind: TransportEventDeviceOffline, SlotID: d.SlotID})
	if online := queue(8, "after online"); online.Quiet {
		t.Fatal("online event kept cooldown")
	}
	f.command(func() {
		// Evaluation and metadata reads must not touch the bridge store.
		before := f.store.Counters()
		f.bridge.queuePush(d, payloadReply(9, "conv", "RAM only", f.now()))
		if after := f.store.Counters(); after != before {
			t.Errorf("push path storage I/O: %+v -> %+v", before, after)
		}
	})
	receivePushPayload(t, capture)
	raw := json.RawMessage(`{"session_reply_id":"session","status":"turn_ended_no_reply","content":"must omit"}`)
	f.command(func() {
		f.bridge.queuePush(d, OutboxRow{Seq: 10, Kind: "turn_status", ConvID: "conv", PayloadJSON: raw, CreatedAt: f.now()})
	})
	if turn := receivePushPayload(t, capture); turn.Kind != WebPushKindTurnEndedNoReply || turn.Preview != "" || turn.SenderLabel != "private session" {
		t.Fatalf("turn=%+v", turn)
	}
	for _, seq := range []int64{11, 12} {
		f.command(func() { f.bridge.enqueueWebPush(d, seq, webPushRequest{Kind: WebPushKindReply}) })
		if empty := receivePushPayload(t, capture); empty.Quiet {
			t.Fatal("empty conversation cooled down")
		}
	}
	other, _ := f.seed("other-device")
	other = enablePayloadPush(t, f, other)
	setPayloadPrefs(t, f, other, PushPreviewFull)
	f.command(func() { f.bridge.queuePush(other, payloadReply(13, "conv", "other slot", f.now())) })
	if slot := receivePushPayload(t, capture); slot.Quiet {
		t.Fatal("cooldown leaked across slots")
	}
	f.command(func() {
		if err := f.bridge.deletePairedDevice(d); err != nil {
			t.Error(err)
		}
		for key := range f.bridge.pushAlerts {
			if key.slotID == d.SlotID {
				t.Error("unpair kept cooldown")
			}
		}
	})
}

func TestPushNoPreferencesDefaultsToFullAndCooldown(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	d, _ := f.seed("default-push")
	d = enablePayloadPush(t, f, d)
	capture := &payloadPushCapture{make(chan WebPushPayload, 16)}
	f.opts.PushSender = capture
	f.start()
	for _, seq := range []int64{1, 2} {
		text := fmt.Sprintf("default preview %d", seq)
		f.command(func() { f.bridge.queuePush(d, payloadReply(seq, "conv", text, f.now())) })
		payload := receivePushPayload(t, capture)
		if payload.Kind != WebPushKindReply || payload.ConvID != "conv" || payload.Preview != text ||
			payload.HostLabel != f.store.HostIdentity().HostName || payload.SenderLabel != "private session" ||
			payload.TS != f.now().Format(time.RFC3339) || payload.Quiet != (seq == 2) {
			t.Fatalf("default full payload=%+v", payload)
		}
	}
	f.command(func() {
		f.bridge.enqueueWebPush(d, 3, webPushRequest{Kind: "urgent-test", ConvID: "conv", Preview: "urgent", Urgent: true})
	})
	if urgent := receivePushPayload(t, capture); urgent.Quiet || urgent.Preview != "urgent" {
		t.Fatalf("default urgent=%+v", urgent)
	}
	if _, ok := f.store.PushPrefs(d.SlotID); ok {
		t.Fatal("default evaluation persisted preferences")
	}
}

func TestRoomPushPreferencesMuteAndCooldown(t *testing.T) {
	f, owners := newRoomBridgeOwners(t, true)
	capture := &payloadPushCapture{make(chan WebPushPayload, 16)}
	f.opts.PushSender = capture
	f.start()
	owner := owners[0]
	roomRuntimeCap(t, f, owner)
	m := roomRuntimeManifest(f, owner.d.SlotID)
	roomRuntimeUpsert(t, f, owner, m)
	d := enablePayloadPush(t, f, owner.d)
	setPayloadPrefs(t, f, d, PushPreviewFull)
	seq := int64(100)
	queue := func(text string) WebPushPayload {
		t.Helper()
		seq++
		env := RoomSyncEventEnvelope{ConvID: m.ConvID, Role: "agent", OriginHostID: f.store.HostIdentity().HostID, SenderLabel: "Room agent", Text: text}
		raw, _ := json.Marshal(env)
		f.command(func() {
			f.bridge.queueRoomPush(d, RoomSyncRow{Seq: seq, Kind: "room_sync_event", PayloadJSON: raw, CreatedAt: f.now()})
		})
		return receivePushPayload(t, capture)
	}
	first := queue("first room reply")
	if first.Kind != WebPushKindRoomSyncEvent || first.ConvID != m.ConvID || first.RoomTitle != m.Title ||
		first.SenderLabel != "Room agent" || first.HostLabel != f.store.HostIdentity().HostName || first.Quiet {
		t.Fatalf("room=%+v", first)
	}
	second := queue("newest room reply")
	if !second.Quiet || second.Preview != "newest room reply" {
		t.Fatalf("room cooldown=%+v", second)
	}
	setPayloadPrefs(t, f, d, PushPreviewGeneric)
	if generic := queue("private room"); generic.ConvID != m.ConvID || !generic.Quiet || generic.Preview != "" ||
		generic.RoomTitle != "" || generic.SenderLabel != "" || generic.HostLabel != "" {
		t.Fatalf("room generic=%+v", generic)
	}
	setPayloadPrefs(t, f, d, PushPreviewFull, m.ConvID)
	raw, _ := json.Marshal(RoomSyncEventEnvelope{ConvID: m.ConvID, Role: "agent", Text: "muted room"})
	mutedRow := RoomSyncRow{Seq: 999, Kind: "room_sync_event", PayloadJSON: raw, CreatedAt: f.now()}
	f.command(func() {
		f.bridge.queueRoomPush(d, mutedRow)
		if !f.bridge.roomSync.pushed[mutedRow.Seq] || len(f.bridge.pushPending) != 0 {
			t.Error("room mute failed or omitted dedupe")
		}
		setPayloadPrefs(t, f, d, PushPreviewFull)
		f.bridge.queueRoomPush(d, mutedRow)
		if len(f.bridge.pushPending) != 0 {
			t.Error("room unmute replayed stale event")
		}
	})
	f.clock.Add(int64(10 * time.Second))
	if after := queue("new window"); after.Quiet {
		t.Fatal("room cooldown did not expire")
	}
}

func TestPushTitlesUseOnlyCurrentRAM(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	b, err := NewBridge(f.opts)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	current := f.store.meshBinding()
	f.mailbox.mu.Lock()
	f.mailbox.rooms.bound = true
	f.mailbox.rooms.binding = current
	f.mailbox.rooms.manifests["cached"] = roomState{Manifest: RoomManifest{Title: "Cached room"}}
	f.mailbox.mu.Unlock()
	roomRow := func(seq int64) (RoomSyncRow, RoomSyncEventEnvelope) {
		env := RoomSyncEventEnvelope{ConvID: "cached", Role: "agent", SenderLabel: "Room agent", Text: "room reply"}
		raw, _ := json.Marshal(env)
		return RoomSyncRow{Seq: seq, Kind: "room_sync_event", PayloadJSON: raw, CreatedAt: f.now()}, env
	}
	titles := func(seq int64) (string, string) {
		t.Helper()
		row, env := roomRow(seq)
		return b.outboxPushRequest(payloadReply(seq, "cached", "reply", f.now())).RoomTitle, b.roomPushRequest(row, env).RoomTitle
	}
	if reply, room := titles(1); reply != "Cached room" || room != "Cached room" {
		t.Fatalf("RAM titles reply=%q room=%q", reply, room)
	}
	// A changed or cold binding normally reconciles through a transaction. Push
	// metadata must instead omit the title, without touching any stored state.
	before := f.store.Counters()
	f.mailbox.mu.Lock()
	next := current
	next.Epoch++
	f.mailbox.rooms.context.Binding = func() meshBinding { return next }
	f.mailbox.mu.Unlock()
	if reply, room := titles(2); reply != "" || room != "" {
		t.Fatalf("stale titles reply=%q room=%q", reply, room)
	}
	f.mailbox.mu.Lock()
	f.mailbox.rooms.context.Binding = func() meshBinding { return current }
	f.mailbox.rooms.bound = false
	f.mailbox.mu.Unlock()
	if reply, room := titles(3); reply != "" || room != "" {
		t.Fatalf("cold titles reply=%q room=%q", reply, room)
	}
	if after := f.store.Counters(); after != before {
		t.Fatalf("push metadata touched bridge storage: before=%+v after=%+v", before, after)
	}
	f.mailbox.mu.Lock()
	defer f.mailbox.mu.Unlock()
	if f.mailbox.rooms.bound || f.mailbox.rooms.binding != current ||
		f.mailbox.rooms.manifests["cached"].Manifest.Title != "Cached room" {
		t.Fatal("push metadata reconciled the account binding")
	}
}
