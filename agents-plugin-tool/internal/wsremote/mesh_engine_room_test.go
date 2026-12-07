package wsremote

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

func TestRoomMeshOutboxAcceptedAndPauseGenerationWithoutMailHandles(t *testing.T) {
	a, b := newMeshEnginePair(t)
	roomRuntimeFeatures(t, a, b)
	o := roomRuntimeCertify(t, a, 183)
	roomRuntimeCap(t, a.bridgeTestFixture, o)
	m := roomRuntimeManifest(a.bridgeTestFixture, o.d.SlotID, b.bridgeTestFixture)
	quietMeshEngine(t, a)
	roomRuntimeUpsert(t, a.bridgeTestFixture, o, m)
	h := roomRuntimeHuman(t, a.bridgeTestFixture, o, "outbox-human")
	if err := a.mailbox.SendReply("session", h.Handle, "pending room reply"); err != nil {
		t.Fatal(err)
	}
	roomRuntimeDevice(t, a.bridgeTestFixture, o, "reset-outbox", RoomControlEnvelope{
		V: 1, Type: "room_control", ConvID: m.ConvID, Action: "reset_hops", ControlID: "reset-outbox", TS: stamp(a.now())})
	rows, err := a.mailbox.PendingMeshOutbox(0)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, r := range rows {
		kinds[r.Kind] = true
		if r.Handle != "" || r.PeerSessionID != "" || r.PauseGen != 0 {
			t.Fatalf("room inherited mail contract: kind=%s handle=%q peer=%q gen=%d", r.Kind, r.Handle, r.PeerSessionID, r.PauseGen)
		}
	}
	if len(kinds) != 3 || !kinds["room_manifest"] || !kinds["room_event"] || !kinds["room_control"] {
		t.Fatalf("room kinds: %v", kinds)
	}
	// A missed pause+resume discards every kind at generation zero. A room row
	// carries no session-notice semantics, including a manifest with no session.
	a.command(func() {
		if err := a.mailbox.SendReply("session", h.Handle, "pending sync across pause"); err != nil {
			t.Error(err)
		}
		before := roomRuntimeSyncRows(t, a.bridgeTestFixture, o.d.DeviceID)
		if len(before) == 0 {
			t.Error("room send did not queue owner copy")
		}
		if err := a.bridge.Mesh().call(context.Background(), func(ctx context.Context) error {
			e := a.bridge.Mesh()
			state := a.store.accountState()
			p, err := account.SignMeshPause(state.ApproverPrivate, account.MeshPause{AccountID: state.AccountID, PauseSeq: 2,
				Paused: false, Issuer: "cert:" + ownApproverAccountCert(e.roster, accountPublic(state.ApproverPrivate))})
			if err != nil {
				return err
			}
			return e.applyPause(ctx, p)
		}); err != nil {
			t.Error(err)
		}
		after := roomRuntimeSyncRows(t, a.bridgeTestFixture, o.d.DeviceID)
		if len(after) != len(before) {
			t.Errorf("mesh pause removed owner copies: %d -> %d", len(before), len(after))
		}
	})
	rows, err = a.mailbox.PendingMeshOutbox(0)
	if err != nil || len(rows) != 0 {
		t.Fatalf("pause generation kept room rows: %d %v", len(rows), err)
	}
	if len(a.notices.matching("session", "discarded")) != 0 || len(a.notices.matching("", "discarded")) != 0 {
		t.Fatal("room rows produced mail discard notices")
	}

	// Queue all room kinds again at the new generation, then process accepted
	// and not_member without ever constructing/looking up a mail handle.
	m.ManifestRev++
	roomRuntimeUpsert(t, a.bridgeTestFixture, o, m)
	if err := a.mailbox.SendReply("session", h.Handle, "new generation"); err != nil {
		t.Fatal(err)
	}
	roomRuntimeDevice(t, a.bridgeTestFixture, o, "reset-new-generation", RoomControlEnvelope{
		V: 1, Type: "room_control", ConvID: m.ConvID, Action: "reset_hops", ControlID: "reset-new-generation", TS: stamp(a.now())})
	if err := a.bridge.Mesh().call(context.Background(), func(ctx context.Context) error {
		e := a.bridge.Mesh()
		rows, err := a.mailbox.PendingMeshOutbox(0)
		if err != nil {
			return err
		}
		for i, r := range rows {
			if r.PauseGen != 2 {
				return fmt.Errorf("room generation=%d", r.PauseGen)
			}
			id := fmt.Sprintf("accepted-room-%d", i)
			e.flights[id] = r
			if err := e.frame(ctx, meshFrame{Type: "accepted", DstHost: r.PeerHostID, EnvelopeID: id}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	meshEngineSettled(t, a)
	m.ManifestRev++
	roomRuntimeUpsert(t, a.bridgeTestFixture, o, m)
	if err := a.bridge.Mesh().call(context.Background(), func(ctx context.Context) error {
		e := a.bridge.Mesh()
		rows, err := a.mailbox.PendingMeshOutbox(0)
		if err != nil {
			return err
		}
		for i, r := range rows {
			id := fmt.Sprintf("refused-room-%d", i)
			e.flights[id] = r
			if err := e.frame(ctx, meshFrame{Type: "error", Code: "not_member", DstHost: r.PeerHostID, EnvelopeID: id}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	meshEngineSettled(t, a)
	if len(a.notices.matching("", "refused")) != 0 || len(a.notices.matching("session", "refused")) != 0 {
		t.Fatal("room rows produced mail refusal notices")
	}
}

func TestRoomMeshTransientLocalAdmissionRetainsCursor(t *testing.T) {
	a, b := newMeshEnginePair(t)
	roomRuntimeFeatures(t, a, b)
	o := roomRuntimeCertify(t, a, 189)
	roomRuntimeCap(t, a.bridgeTestFixture, o)
	m := roomRuntimeManifest(a.bridgeTestFixture, o.d.SlotID, b.bridgeTestFixture)
	roomRuntimeUpsert(t, a.bridgeTestFixture, o, m)
	roomRuntimeWaitManifest(t, b.bridgeTestFixture, m)
	meshEngineSettled(t, a)
	quietMeshEngine(t, a)
	quietMeshEngine(t, b)
	h := roomRuntimeHuman(t, a.bridgeTestFixture, o, "transient-room-human")
	if err := a.mailbox.SendReply("session", h.Handle, "transient room event"); err != nil {
		t.Fatal(err)
	}
	rows, err := a.mailbox.PendingMeshOutbox(0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("room pending=%d err=%v", len(rows), err)
	}
	var payload MeshPayload
	if err := json.Unmarshal(rows[0].PayloadJSON, &payload); err != nil {
		t.Fatal(err)
	}
	local, peer := a.store.HostIdentity(), b.store.HostIdentity()
	key, err := DeriveMeshKey(local.PrivateKey, peer.PublicKey, a.store.accountState().AccountID, local.HostID, peer.HostID)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := RandomEnvelopeID()
	wire, err := SealMesh(key, a.store.accountState().AccountID, local.HostID, peer.HostID, id, rows[0].PayloadJSON)
	if err != nil {
		t.Fatal(err)
	}
	seq := b.store.MeshCursors()[local.HostID] + 1
	frame := meshFrame{Type: "envelope", SrcHost: local.HostID, EnvelopeID: id, Ciphertext: wire, Seq: seq}
	b.failAdmission.Store(true)
	if err := b.bridge.Mesh().call(context.Background(), func(ctx context.Context) error {
		return b.bridge.Mesh().frame(ctx, frame)
	}); err == nil {
		t.Fatal("transient admission was ACKed")
	}
	if b.store.MeshCursors()[local.HostID] >= seq {
		t.Fatal("transient room admission advanced cursor")
	}
	b.failAdmission.Store(false)
	// The engine is deliberately disconnected, so durable admission succeeds
	// and the cursor advances before the expected socket ACK failure.
	_ = b.bridge.Mesh().call(context.Background(), func(ctx context.Context) error {
		return b.bridge.Mesh().frame(ctx, frame)
	})
	d := roomRuntimeDelivery(t, b.bridgeTestFixture)
	if d.EventID != payload.RoomEvent.OriginEventID || b.store.MeshCursors()[local.HostID] != seq {
		t.Fatal("retry did not durably deliver room event")
	}
	_ = b.bridge.Mesh().call(context.Background(), func(ctx context.Context) error {
		return b.bridge.Mesh().frame(ctx, frame)
	})
	if len(b.deliveries) != 0 {
		t.Fatal("cursor replay duplicated delivery")
	}
}
