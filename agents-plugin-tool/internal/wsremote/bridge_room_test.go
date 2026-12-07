package wsremote

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// This adapter deliberately supplies the room seam without MeshMailbox.
type roomOnlyBridgeMailbox struct {
	BridgeMailbox
	bridgeRoomMailbox
	bridgeRoomLocalMailbox
}

// Production passes *Store directly; keep its cached push-title seam visible.
func (m roomOnlyBridgeMailbox) cachedPushRoomTitle(convID string) string {
	return m.bridgeRoomMailbox.(*Store).cachedPushRoomTitle(convID)
}

type roomRuntimePush struct{ sent chan struct{} }

func (p *roomRuntimePush) Send(context.Context, DevicePushRecord, WebPushPayload) (bool, error) {
	p.sent <- struct{}{}
	return false, nil
}

func newRoomBridgeOwners(t *testing.T, noMesh bool) (*bridgeTestFixture, []roomRuntimeOwner) {
	t.Helper()
	af := newAccountPairFixture(t, nil)
	var owners []roomRuntimeOwner
	for _, seed := range []byte{171, 177} {
		cert, private := slotDeviceCert(t, af, seed, false, "", nil)
		slotSync(t, af.manager)
		_, reply := openDeviceGrant(t, af, cert, private)
		key, err := ecdh.X25519().NewPrivateKey(private)
		if err != nil {
			t.Fatal(err)
		}
		d, ok := af.store.Device(reply.SlotID)
		if !ok {
			t.Fatal("owner device missing")
		}
		owners = append(owners, roomRuntimeOwner{d, key})
	}
	f := newBridgeTestFixture(t, false)
	f.replaceStore(t, af.store)
	f.opts.HTTPClient = af.server.Client()
	f.opts.CFDeploy.Sleep = func(ctx context.Context, _ time.Duration) error { <-ctx.Done(); return ctx.Err() }
	if noMesh {
		f.opts.Mailbox = roomOnlyBridgeMailbox{f.mailbox, f.mailbox, f.mailbox}
	}
	return f, owners
}

func roomBridgeSent(t *testing.T, f *bridgeTestFixture, owners []roomRuntimeOwner) []TransportEnvelope {
	t.Helper()
	var out []TransportEnvelope
	for _, e := range f.mock.take() {
		if e.Kind != TransportSendEnvelope {
			continue
		}
		for _, o := range owners {
			if e.SlotID == o.d.SlotID {
				env := f.open(o.d, o.key, e)
				if env["type"] == "room_sync_event" || env["type"] == "room_sync_manifest" {
					out = append(out, e)
				}
			}
		}
	}
	return out
}

func TestBridgeRoomSameHostWithoutMeshAndCapabilitiesGained(t *testing.T) {
	f, owners := newRoomBridgeOwners(t, true)
	f.start()
	if f.bridge.Mesh() != nil {
		t.Fatal("fixture unexpectedly has mesh engine")
	}
	o1, o2 := owners[0], owners[1]
	roomRuntimeCap(t, f, o1)
	m := roomRuntimeManifest(f, o1.d.SlotID)
	m.Members = append(m.Members, RoomMember{HostID: f.store.HostIdentity().HostID, SessionReplyID: "sibling", Label: "Sibling"})
	if err := f.mailbox.SetBinding("sibling", RemoteBound); err != nil {
		t.Fatal(err)
	}
	roomRuntimeUpsert(t, f, o1, m)
	// The newly capable second owner is sent the existing manifest.
	roomRuntimeCap(t, f, o2)
	var manifestSeq int64
	for _, r := range roomRuntimeSyncRows(t, f, o2.d.DeviceID) {
		if r.Kind == "room_sync_manifest" {
			manifestSeq = r.Seq
			var env RoomSyncManifestEnvelope
			if json.Unmarshal(r.PayloadJSON, &env) != nil || env.Manifest.ConvID != m.ConvID {
				t.Fatal("wrong queued manifest")
			}
		}
	}
	if manifestSeq == 0 {
		t.Fatal("onRoomSyncGained did not queue manifest")
	}
	h := roomRuntimeHuman(t, f, o1, "same-host-human")
	f.command(func() {
		if err := f.mailbox.SendReply("session", h.Handle, "same host reply"); err != nil {
			t.Error(err)
		}
	})
	sibling := roomRuntimeDelivery(t, f)
	if sibling.SessionReplyID != "sibling" || sibling.ClientID != RoomClientID {
		t.Fatalf("sibling: %+v", sibling)
	}
	for _, o := range owners {
		var found bool
		for _, r := range roomRuntimeSyncRows(t, f, o.d.DeviceID) {
			var env RoomSyncEventEnvelope
			_ = json.Unmarshal(r.PayloadJSON, &env)
			found = found || env.Role == "agent" && env.Text == "same host reply" && env.DisplayOnly
		}
		if !found {
			t.Fatal("owner missing same-host display copy")
		}
		rows, _ := f.mailbox.ListPendingOutbox(o.d.DeviceID, 0)
		for _, r := range rows {
			if r.Kind == "reply" {
				t.Fatal("daemon room emitted legacy reply")
			}
		}
	}
	// Reconnecting retries the exact IDs, and accepted only retires room rows.
	before := roomBridgeSent(t, f, owners)
	if len(before) == 0 {
		t.Fatal("room drain did not send")
	}
	f.event(TransportEvent{Kind: TransportEventDisconnected})
	f.event(TransportEvent{Kind: TransportEventConnected})
	after := roomBridgeSent(t, f, owners)
	ids := map[string]bool{}
	for _, e := range before {
		ids[tuple(e.SlotID, e.EnvelopeID)] = true
	}
	for _, e := range after {
		if !ids[tuple(e.SlotID, e.EnvelopeID)] {
			t.Fatal("reconnect changed room envelope ID")
		}
		f.event(TransportEvent{Kind: TransportEventAccepted, SlotID: e.SlotID, EnvelopeID: e.EnvelopeID})
	}
	for _, o := range owners {
		if len(roomRuntimeSyncRows(t, f, o.d.DeviceID)) != 0 {
			t.Fatal("relay accepted retained room row")
		}
	}
}

func TestBridgeRoomGuestMalformedAndTransientAdmission(t *testing.T) {
	f, owners := newRoomBridgeOwners(t, true)
	f.start()
	o := owners[0]
	roomRuntimeCap(t, f, o)
	guest, key := f.seed("room-guest")
	m := roomRuntimeManifest(f, o.d.SlotID)
	f.inbound(guest, key, 1, "guest-upsert", RoomManifestUpsertEnvelope{V: 1, Type: "room_manifest_upsert", Manifest: m, TS: stamp(f.now())})
	if _, ok := f.mailbox.RoomManifest(m.ConvID); ok || f.cursor() != 1 {
		t.Fatal("guest upsert not ACKed without effect")
	}
	roomRuntimeUpsert(t, f, o, m)
	m.Paused = true
	m.ManifestRev++
	f.inbound(guest, key, 2, "guest-control", RoomControlEnvelope{V: 1, Type: "room_control", ConvID: m.ConvID, Action: "pause", ControlID: "guest-control", Manifest: &m, TS: stamp(f.now())})
	got, _ := f.mailbox.RoomManifest(m.ConvID)
	if got.Paused || f.cursor() != 2 {
		t.Fatal("guest control altered room or blocked ACK")
	}
	f.inbound(o.d, o.key, 3, "bad-manifest", map[string]any{"v": 1, "type": "room_manifest_upsert", "manifest": nil, "ts": stamp(f.now())})
	f.inbound(o.d, o.key, 4, "bad-control", map[string]any{"v": 1, "type": "room_control", "conv_id": m.ConvID, "action": "pause", "control_id": "bad-control", "ts": stamp(f.now())})
	if f.cursor() != 4 {
		t.Fatal("malformed room payload blocked ACK")
	}

	// Inject a real SQLite transaction failure at the already-existing Store
	// seam. Neither the cursor nor the published manifest may move.
	f.mailbox.mu.Lock()
	_, err := f.mailbox.conn.ExecContext(context.Background(), "CREATE TRIGGER room_fail_update BEFORE UPDATE ON remote_room_manifests BEGIN SELECT RAISE(ABORT, 'temporary room write failure'); END")
	f.mailbox.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	f.inbound(o.d, o.key, 5, "retry-control", RoomControlEnvelope{V: 1, Type: "room_control", ConvID: m.ConvID, Action: "pause", ControlID: "retry-control", Manifest: &m, TS: stamp(f.now())})
	if f.cursor() != 4 {
		t.Fatal("transient room error advanced cursor")
	}
	f.mailbox.mu.Lock()
	_, err = f.mailbox.conn.ExecContext(context.Background(), "DROP TRIGGER room_fail_update")
	f.mailbox.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Add(int64(time.Hour))
	f.command(func() {})
	if f.cursor() != 5 {
		t.Fatal("room control was not redelivered")
	}
	got, _ = f.mailbox.RoomManifest(m.ConvID)
	if !got.Paused {
		t.Fatal("retried control missing")
	}
}

func TestBridgeRoomCapabilityGainSendsManifestBeforeInjectedEvent(t *testing.T) {
	f, owners := newRoomBridgeOwners(t, true)
	f.start()
	roomRuntimeCap(t, f, owners[0])
	m := roomRuntimeManifest(f, owners[0].d.SlotID)
	roomRuntimeUpsert(t, f, owners[0], m)
	h := roomRuntimeHuman(t, f, owners[0], "racing-human")

	// The callback runs after the owner snapshot is published but before the
	// actor queues the initial manifests, matching an agent reply racing that
	// gap. The human event above is already queued for the remote owner.
	f.command(func() {
		prior := f.bridge.onRoomSyncGained
		f.bridge.onRoomSyncGained = func(slot RoomOwnerSlot) {
			prior(slot)
			if err := f.mailbox.SendReply("session", h.Handle, "racing-agent"); err != nil {
				t.Errorf("queue racing room reply: %v", err)
			}
		}
		raw, _ := json.Marshal(DeviceCapabilitiesEnvelope{V: 1, Type: "device_capabilities", Features: []string{roomSyncFeature}})
		if !f.bridge.admitDeviceCapabilities(owners[1].d, raw) {
			t.Error("capabilities not admitted")
		}
	})
	var sent []TransportEnvelope
	for _, e := range f.mock.take() {
		if e.Kind != TransportSendEnvelope || e.SlotID != owners[1].d.SlotID {
			continue
		}
		got := f.open(owners[1].d, owners[1].key, e)
		if got["type"] == "room_sync_event" || got["type"] == "room_sync_manifest" {
			sent = append(sent, e)
		}
	}
	if len(sent) != 2 {
		t.Fatalf("initial room sends to owner2 = %d, want manifest and agent event", len(sent))
	}
	for i, e := range sent {
		got := f.open(owners[1].d, owners[1].key, e)
		want := "room_sync_manifest"
		if i == 1 {
			want = "room_sync_event"
		}
		if got["type"] != want {
			t.Fatalf("send %d type = %v, want %s", i, got["type"], want)
		}
	}
}

func TestBridgeRoomIndependentFlightsPushAndPruning(t *testing.T) {
	f, owners := newRoomBridgeOwners(t, true)
	push := &roomRuntimePush{sent: make(chan struct{}, 16)}
	f.opts.PushSender = push
	f.start()
	for _, o := range owners {
		roomRuntimeCap(t, f, o)
	}
	o1, o2 := owners[0], owners[1]
	for i := range owners {
		d := owners[i].d
		d.Push = &DevicePushRecord{Endpoint: "https://push.invalid/sub"}
		if err := f.store.UpsertDevice(d); err != nil {
			t.Fatal(err)
		}
		owners[i].d = d
	}
	m := roomRuntimeManifest(f, o1.d.SlotID)
	m.Members = append(m.Members, RoomMember{HostID: f.store.HostIdentity().HostID, SessionReplyID: "sibling", Label: "Sibling"})
	if err := f.mailbox.SetBinding("sibling", RemoteBound); err != nil {
		t.Fatal(err)
	}
	roomRuntimeUpsert(t, f, owners[0], m)
	h := roomRuntimeHuman(t, f, owners[0], "push-human")
	// Queueing manifest/human rows is complete at these actor boundaries.
	f.command(func() {
		if len(f.bridge.pushPending) != 0 || len(f.bridge.pushJobs) != 0 || len(push.sent) != 0 {
			t.Error("manifest or human copy caused Web Push")
		}
		// Pretend browser outbox seqs already pushed; room seqs must not alias.
		for seq := int64(1); seq < 20; seq++ {
			f.bridge.pushed[seq] = true
		}
		if err := f.mailbox.SendReply("session", h.Handle, "push agent"); err != nil {
			t.Error(err)
		}
	})
	roomRuntimeDelivery(t, f)
	wstestutil.Wait(t, "offline room agent pushes", func() (bool, string) { return len(push.sent) == 2, fmt.Sprint(len(push.sent)) })
	f.command(func() {
		if len(f.bridge.roomSync.pushed) != 2 {
			t.Errorf("room push dedupe=%v", f.bridge.roomSync.pushed)
		}
	})
	// Room retry bookkeeping must not delay an unrelated browser row at seq 1.
	f.command(func() {
		for _, r := range roomRuntimeSyncRows(t, f, o1.d.DeviceID) {
			f.bridge.retries[r.Seq] = bridgeRetry{next: f.now().Add(24 * time.Hour)}
		}
	})
	f.event(TransportEvent{Kind: TransportEventDisconnected})
	f.event(TransportEvent{Kind: TransportEventConnected})
	if len(roomBridgeSent(t, f, owners)) == 0 {
		t.Fatal("browser retries blocked room drain")
	}
	f.command(func() {
		// deletePairedDevice includes browser receipt cleanup; the ensuing drain
		// must prune room state and flights by DeviceID (not by SlotID).
		if err := f.bridge.deletePairedDevice(o2.d); err != nil {
			t.Error(err)
		}
	})
	if len(roomRuntimeSyncRows(t, f, o2.d.DeviceID)) != 0 {
		t.Fatal("deleted device retained room rows")
	}
	f.command(func() {
		for _, flight := range f.bridge.roomSync.flights {
			if flight.row.DeviceID == o2.d.DeviceID {
				t.Error("deleted device retained room flight")
			}
		}
	})
}

func TestBridgeRoomHumanHookDeliveredDuplicateAndRefused(t *testing.T) {
	f, owners := newRoomBridgeOwners(t, true)
	f.start()
	for _, o := range owners {
		roomRuntimeCap(t, f, o)
	}
	m := roomRuntimeManifest(f, owners[0].d.SlotID)
	roomRuntimeUpsert(t, f, owners[0], m)
	env := bridgeTestMessage("human-hook", m.ConvID, "session")
	env.ConvKind = Group
	for i := 0; i < 2; i++ {
		f.inbound(owners[0].d, owners[0].key, uint64(i+1), fmt.Sprintf("human-wire-%d", i), env)
	}
	roomRuntimeDelivery(t, f)
	n := 0
	for _, r := range roomRuntimeSyncRows(t, f, owners[1].d.DeviceID) {
		var p RoomSyncEventEnvelope
		_ = json.Unmarshal(r.PayloadJSON, &p)
		if p.Role == "human" && p.OriginEventID == env.EventID {
			n++
		}
	}
	if n != 1 || len(f.deliveries) != 0 {
		t.Fatalf("human duplicate: sync=%d delivery=%d", n, len(f.deliveries))
	}
	env.EventID = "human-refused"
	env.SessionReplyID = "free" // not remote-bound: normal receipt remains rejected
	f.inbound(owners[0].d, owners[0].key, 3, "human-refused", env)
	f.mailbox.mu.Lock()
	st := f.mailbox.rooms.manifests[m.ConvID]
	f.mailbox.mu.Unlock()
	if st.ResetEventID != env.EventID || st.HopCount != 0 {
		t.Fatalf("refused human did not reset: %+v", st)
	}
}

func TestBridgeRoomAdmissionErrorClassification(t *testing.T) {
	b := &Bridge{}
	if !b.roomAdmission(refusal(PeerUnavailable, "not a member")) || b.roomAdmission(errors.New("disk failure")) {
		t.Fatal("bridge room error classification")
	}
	e := &MeshEngine{bridge: b}
	if e.roomAdmission(refusal(InvalidRequest, "refused")) != nil || e.roomAdmission(ErrClosed) == nil {
		t.Fatal("mesh room error classification")
	}
}

func TestBridgeRoomRetryAcceptedFailureAndStartupPrune(t *testing.T) {
	f, owners := newRoomBridgeOwners(t, true)
	f.start()
	for _, o := range owners {
		roomRuntimeCap(t, f, o)
	}
	m := roomRuntimeManifest(f, owners[0].d.SlotID)
	roomRuntimeUpsert(t, f, owners[0], m)
	rows := roomRuntimeSyncRows(t, f, owners[1].d.DeviceID)
	if len(rows) != 1 {
		t.Fatalf("manifest rows=%d", len(rows))
	}
	row := rows[0]
	key := tuple(row.SlotID, NormalizeWireEnvelopeID(row.EventID))
	f.mock.take()
	f.command(func() {
		f.clock.Add(int64(f.bridge.opts.AckTimeout + time.Second))
		f.bridge.expireRoomFlights()
		r, ok := f.bridge.roomSync.retries[row.Seq]
		if !ok || r.next.IsZero() {
			t.Error("room flight did not schedule retry")
		}
		if _, ok := f.bridge.retries[row.Seq]; ok {
			t.Error("room retry leaked into browser sequence space")
		}
		f.clock.Add(int64(f.opts.RetryInitial))
	})
	sent := roomBridgeSent(t, f, owners)
	if len(sent) != 1 || sent[0].EnvelopeID != NormalizeWireEnvelopeID(row.EventID) {
		t.Fatalf("room retry send=%+v", sent)
	}
	f.mailbox.mu.Lock()
	_, err := f.mailbox.conn.ExecContext(context.Background(), "CREATE TRIGGER room_fail_accept BEFORE DELETE ON remote_room_sync_outbox BEGIN SELECT RAISE(ABORT, 'temporary ACK failure'); END")
	f.mailbox.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	f.event(TransportEvent{Kind: TransportEventAccepted, SlotID: row.SlotID, EnvelopeID: NormalizeWireEnvelopeID(row.EventID)})
	if len(roomRuntimeSyncRows(t, f, row.DeviceID)) != 1 {
		t.Fatal("failed accepted write removed room row")
	}
	f.command(func() {
		if _, ok := f.bridge.roomSync.flights[key]; !ok {
			t.Error("failed accepted write removed flight")
		}
	})
	f.mailbox.mu.Lock()
	_, err = f.mailbox.conn.ExecContext(context.Background(), "DROP TRIGGER room_fail_accept")
	f.mailbox.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	f.event(TransportEvent{Kind: TransportEventAccepted, SlotID: row.SlotID, EnvelopeID: NormalizeWireEnvelopeID(row.EventID)})
	if len(roomRuntimeSyncRows(t, f, row.DeviceID)) != 0 {
		t.Fatal("retried accepted retained room row")
	}

	// Leave a durable room-sync row for a device removed while the bridge is
	// stopped. Startup must prune it even before any relay reconnect event.
	if err := f.bridge.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.mailbox.QueueRoomManifestsForSlot(RoomOwnerSlot{owners[1].d.DeviceID, owners[1].d.SlotID}); err != nil {
		t.Fatal(err)
	}
	if len(roomRuntimeSyncRows(t, f, owners[1].d.DeviceID)) != 1 {
		t.Fatal("startup prune fixture did not queue row")
	}
	// A local deletion alone is repaired by startup account reconciliation.
	// Persist revocation so both startup actors agree the device is unpaired.
	revoked := false
	for _, subject := range f.bridge.Account().roster.Subjects() {
		if subject.Kind == "device" && subject.X25519Pub == base64.RawURLEncoding.EncodeToString(owners[1].d.PublicKey) {
			if err := f.bridge.Account().Revoke(context.Background(), subject.Ed25519Pub, "retire", 0); err != nil {
				t.Fatal(err)
			}
			revoked = true
		}
	}
	if !revoked {
		t.Fatal("startup prune fixture owner was not revoked")
	}
	if err := f.store.DeleteDevice(owners[1].d.DeviceID); err != nil {
		t.Fatal(err)
	}
	var bridgeErr error
	f.bridge, bridgeErr = NewBridge(f.opts)
	if bridgeErr != nil {
		t.Fatal(bridgeErr)
	}
	if err := f.bridge.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.command(func() {})
	if len(roomRuntimeSyncRows(t, f, owners[1].d.DeviceID)) != 0 {
		t.Fatal("startup retained unpaired device room rows")
	}
}

func TestBridgeRoomPushSkipsOnlineOwner(t *testing.T) {
	f, owners := newRoomBridgeOwners(t, true)
	push := &roomRuntimePush{sent: make(chan struct{}, 16)}
	f.opts.PushSender = push
	f.start()
	o := owners[0]
	roomRuntimeCap(t, f, o)
	d := o.d
	d.Push = &DevicePushRecord{Endpoint: "https://push.invalid/sub"}
	if err := f.store.UpsertDevice(d); err != nil {
		t.Fatal(err)
	}
	f.event(TransportEvent{Kind: TransportEventDeviceOnline, SlotID: d.SlotID})
	m := roomRuntimeManifest(f, d.SlotID)
	m.Members = append(m.Members, RoomMember{HostID: f.store.HostIdentity().HostID, SessionReplyID: "sibling", Label: "Sibling"})
	if err := f.mailbox.SetBinding("sibling", RemoteBound); err != nil {
		t.Fatal(err)
	}
	roomRuntimeUpsert(t, f, o, m)
	h := roomRuntimeHuman(t, f, o, "online-human")
	f.command(func() {
		if err := f.mailbox.SendReply("session", h.Handle, "online agent"); err != nil {
			t.Error(err)
		}
	})
	roomRuntimeDelivery(t, f)
	f.command(func() {
		if len(f.bridge.roomSync.pushed) != 0 || len(push.sent) != 0 {
			t.Error("online room owner received push")
		}
	})
}
