package wsremote

import (
	"context"
	"crypto/ecdh"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type roomRuntimeOwner struct {
	d   PairedDevice
	key *ecdh.PrivateKey
}

// Certify through the shared relay protocol rather than forging the bridge's
// owner snapshot. The account op mutex also excludes its background sync.
func roomRuntimeCertify(t *testing.T, f *meshEngineFixture, seed byte) roomRuntimeOwner {
	t.Helper()
	af := &accountPairFixture{store: f.store, manager: f.bridge.Account(), data: f.relayStore, server: f.server}
	af.manager.op.Lock()
	cert, private := slotDeviceCert(t, af, seed, false, "", nil)
	af.manager.op.Unlock()
	slotSync(t, af.manager)
	_, reply := openDeviceGrant(t, af, cert, private)
	key, err := ecdh.X25519().NewPrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	d, ok := f.store.Device(reply.SlotID)
	if !ok {
		t.Fatal("new account slot missing")
	}
	return roomRuntimeOwner{d, key}
}

func roomRuntimeCap(t *testing.T, f *bridgeTestFixture, owner roomRuntimeOwner) {
	t.Helper()
	raw, _ := json.Marshal(DeviceCapabilitiesEnvelope{V: 1, Type: "device_capabilities", Features: []string{"room_sync"}})
	f.command(func() {
		if !f.bridge.admitDeviceCapabilities(owner.d, raw) {
			t.Error("capabilities not admitted")
		}
	})
}

func roomRuntimeDevice(t *testing.T, f *bridgeTestFixture, owner roomRuntimeOwner, id string, payload any) {
	t.Helper()
	ev := TransportEvent{Kind: TransportEventEnvelope, SlotID: owner.d.SlotID, EnvelopeID: id,
		Ciphertext: f.sealed(owner.d, owner.key, id, payload)}
	f.command(func() {
		if !f.bridge.admitRemote(ev) {
			t.Error("device admission requested retry")
		}
	})
}

func roomRuntimeManifest(f *bridgeTestFixture, slot string, hosts ...*bridgeTestFixture) RoomManifest {
	m := RoomManifest{ConvID: "runtime-room", ManifestRev: 1, UpdatedByDevice: slot, Title: "Runtime room",
		FanoutMode: RoomFanoutDaemon, HopBudget: 12, Members: []RoomMember{}}
	for i, h := range append([]*bridgeTestFixture{f}, hosts...) {
		m.Members = append(m.Members, RoomMember{HostID: h.store.HostIdentity().HostID, SessionReplyID: "session", Label: fmt.Sprintf("Agent %d", i)})
	}
	return m
}

func roomRuntimeUpsert(t *testing.T, f *bridgeTestFixture, owner roomRuntimeOwner, m RoomManifest) {
	t.Helper()
	roomRuntimeDevice(t, f, owner, fmt.Sprintf("upsert-%d", m.ManifestRev),
		RoomManifestUpsertEnvelope{V: 1, Type: "room_manifest_upsert", Manifest: m, TS: stamp(f.now())})
	got, ok := f.mailbox.RoomManifest(m.ConvID)
	if !ok || got.ManifestRev != m.ManifestRev {
		t.Fatalf("manifest admission: %+v %v", got, ok)
	}
}

func roomRuntimeWaitManifest(t *testing.T, f *bridgeTestFixture, m RoomManifest) {
	t.Helper()
	wstestutil.Wait(t, "replicated room manifest", func() (bool, string) {
		got, ok := f.mailbox.RoomManifest(m.ConvID)
		return ok && got.ManifestRev == m.ManifestRev && got.Paused == m.Paused, fmt.Sprintf("%+v", got)
	})
}

func roomRuntimeHuman(t *testing.T, f *bridgeTestFixture, o roomRuntimeOwner, id string) Delivery {
	t.Helper()
	env := bridgeTestMessage(id, "runtime-room", "session")
	env.ConvKind = Group
	env.RoomTitle = "Runtime room"
	roomRuntimeDevice(t, f, o, id, env)
	return roomRuntimeDelivery(t, f)
}

func roomRuntimeDelivery(t *testing.T, f *bridgeTestFixture) Delivery {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case d := <-f.deliveries:
		return d
	case <-timer.C:
		t.Fatal("missing room delivery")
		return Delivery{}
	}
}

func roomRuntimeFeatures(t *testing.T, from *meshEngineFixture, hosts ...*meshEngineFixture) {
	t.Helper()
	for _, to := range hosts {
		wstestutil.Wait(t, "daemon room peer feature", func() (bool, string) {
			ok := from.bridge.Mesh().PeerHasFeature(to.store.HostIdentity().HostID, "daemon_room_fanout")
			return ok, fmt.Sprint(from.bridge.Mesh().Status())
		})
	}
}

func roomRuntimeSyncRows(t *testing.T, f *bridgeTestFixture, device string) []RoomSyncRow {
	t.Helper()
	rows, err := f.mailbox.PendingRoomSync(device, 0)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func roomRuntimeLastEvent(t *testing.T, f *bridgeTestFixture, text string) roomEventRow {
	t.Helper()
	f.mailbox.mu.Lock()
	defer f.mailbox.mu.Unlock()
	for _, ev := range f.mailbox.rooms.events {
		if ev.Role == "agent" && ev.OriginHostID == f.store.HostIdentity().HostID {
			// Sync can already be relay-accepted; the event log is durable.
			for _, r := range f.mailbox.rooms.sync {
				var env RoomSyncEventEnvelope
				_ = json.Unmarshal(r.PayloadJSON, &env)
				if env.OriginEventID == ev.OriginEventID && env.Text == text {
					return ev
				}
			}
		}
	}
	t.Fatalf("event sync for %q not found", text)
	return roomEventRow{}
}

func TestRoomRuntimeTwoDaemonsOfflineOwnersAndMeshReplay(t *testing.T) {
	a, b := newMeshEnginePair(t)
	roomRuntimeFeatures(t, a, b)
	roomRuntimeFeatures(t, b, a)
	o1 := roomRuntimeCertify(t, a, 141)
	o2 := roomRuntimeCertify(t, a, 147)
	roomRuntimeCap(t, a.bridgeTestFixture, o1)
	roomRuntimeCap(t, a.bridgeTestFixture, o2)
	m := roomRuntimeManifest(a.bridgeTestFixture, o1.d.SlotID, b.bridgeTestFixture)
	roomRuntimeUpsert(t, a.bridgeTestFixture, o1, m)
	roomRuntimeWaitManifest(t, b.bridgeTestFixture, m)
	// Owners are paired but offline when the agent replies.
	human := roomRuntimeHuman(t, a.bridgeTestFixture, o1, "offline-human")
	var replay MeshPayload
	if err := a.bridge.Mesh().call(context.Background(), func(context.Context) error {
		if err := a.mailbox.SendReply("session", human.Handle, "agent while phones offline"); err != nil {
			return err
		}
		rows, err := a.mailbox.PendingMeshOutbox(0)
		for _, r := range rows {
			if r.Kind == "room_event" {
				var disposition MeshDecodeDisposition
				replay, disposition, err = DecodeMeshPayload(r.PayloadJSON)
				if disposition != MeshDecoded {
					return fmt.Errorf("room payload disposition %v", disposition)
				}
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	got := roomRuntimeDelivery(t, b.bridgeTestFixture)
	if got.ClientID != RoomClientID || got.ConvID != m.ConvID || !strings.Contains(got.Envelope.Content, "agent while phones offline") {
		t.Fatalf("room delivery: %+v", got)
	}
	meshEngineSettled(t, a)
	before := b.store.MeshCursors()[a.store.HostIdentity().HostID]
	if err := a.bridge.Mesh().call(context.Background(), func(context.Context) error {
		return a.bridge.Mesh().sendPayload(b.store.HostIdentity().HostID, replay)
	}); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "redelivered room frame durably ACKed", func() (bool, string) {
		cursor := b.store.MeshCursors()[a.store.HostIdentity().HostID]
		return cursor > before, fmt.Sprint(cursor)
	})
	if len(b.deliveries) != 0 {
		t.Fatal("redelivery duplicated local mailbox delivery")
	}
	// Pending room rows are removed only after encrypted sends are relay-accepted.
	wstestutil.Wait(t, "both offline owner copies queued at relay", func() (bool, string) {
		r1, r2 := roomRuntimeSyncRows(t, a.bridgeTestFixture, o1.d.DeviceID), roomRuntimeSyncRows(t, a.bridgeTestFixture, o2.d.DeviceID)
		return len(r1) == 0 && len(r2) == 0, fmt.Sprintf("%d/%d", len(r1), len(r2))
	})
	for _, o := range []roomRuntimeOwner{o1, o2} {
		dev := a.socket(o.d, o.key)
		env := a.receive(dev, "room_sync_event")
		// Device two also receives the human echo before the agent copy.
		if env["role"] == "human" {
			env = a.receive(dev, "room_sync_event")
		}
		if env["role"] != "agent" || env["display_only"] != true || env["origin_event_id"] != replay.RoomEvent.OriginEventID {
			t.Fatalf("offline room display copy: %+v", env)
		}
		_ = dev.ws.Close()
	}
	// The receiver is terminal and never produces owner copies.
	for _, d := range b.store.ListDevices() {
		if len(roomRuntimeSyncRows(t, b.bridgeTestFixture, d.DeviceID)) != 0 {
			t.Fatal("receiver echoed owner sync")
		}
	}
}

func TestRoomRuntimeThreeHostBudgetHumanResetAndPause(t *testing.T) {
	hosts := newMeshThreeHosts(t)
	a := hosts[0]
	owner := roomRuntimeCertify(t, a.meshEngineFixture, 153)
	owners := make([]roomRuntimeOwner, len(hosts))
	for i, f := range hosts {
		slotSync(t, f.bridge.Account())
		d, ok := f.store.Device(owner.d.SlotID)
		if !ok {
			t.Fatal("shared owner slot missing")
		}
		owners[i] = roomRuntimeOwner{d, owner.key}
		roomRuntimeCap(t, f.bridgeTestFixture, owners[i])
		roomRuntimeFeatures(t, f.meshEngineFixture, hosts[(i+1)%3].meshEngineFixture, hosts[(i+2)%3].meshEngineFixture)
	}
	m := roomRuntimeManifest(a.bridgeTestFixture, owner.d.SlotID, hosts[1].bridgeTestFixture, hosts[2].bridgeTestFixture)
	m.HopBudget = 3
	roomRuntimeUpsert(t, a.bridgeTestFixture, owner, m)
	for _, f := range hosts {
		roomRuntimeWaitManifest(t, f.bridgeTestFixture, m)
	}
	h := ""
	for i, f := range hosts {
		d := roomRuntimeHuman(t, f.bridgeTestFixture, owners[i], "start-budget")
		if i == 0 {
			h = d.Handle
		}
	}
	handles := make([]string, 3)
	for step := 0; step < 3; step++ {
		from := hosts[step]
		if err := from.mailbox.SendReply("session", h, fmt.Sprintf("budget hop %d", step+1)); err != nil {
			t.Fatal(err)
		}
		for j, to := range hosts {
			if j == step {
				continue
			}
			d := roomRuntimeDelivery(t, to.bridgeTestFixture)
			handles[j] = d.Handle
			if j == (step+1)%3 {
				h = d.Handle
			}
		}
		meshEngineSettled(t, from.meshEngineFixture)
	}
	// Hold the device relay drain at a known actor boundary while inspecting
	// the synchronous event result. This avoids a negative timing assertion.
	a.command(func() {
		if err := a.mailbox.SendReply("session", h, "over budget"); err != nil {
			t.Error(err)
		}
		ev := roomRuntimeLastEvent(t, a.bridgeTestFixture, "over budget")
		if ev.StopReason != RoomStopHopLimit || ev.Status != "stopped" {
			t.Errorf("budget outcome: %+v", ev)
		}
		rows, _ := a.mailbox.PendingMeshOutbox(0)
		if len(rows) != 0 {
			t.Errorf("stopped event wrote mesh rows: %+v", rows)
		}
	})
	for _, f := range hosts {
		if len(f.deliveries) != 0 {
			t.Fatal("hop limit delivered mail")
		}
	}
	// The PWA normally sends a human message to every member host.
	for i, f := range hosts {
		d := roomRuntimeHuman(t, f.bridgeTestFixture, owners[i], "human-reset-budget")
		if i == 0 {
			h = d.Handle
		}
		f.mailbox.mu.Lock()
		st := f.mailbox.rooms.manifests[m.ConvID]
		f.mailbox.mu.Unlock()
		if st.HopCount != 0 || st.ResetEventID != "human-reset-budget" {
			t.Fatalf("human reset: %+v", st)
		}
	}
	if err := a.mailbox.SendReply("session", h, "after human reset"); err != nil {
		t.Fatal(err)
	}
	for _, f := range hosts[1:] {
		roomRuntimeDelivery(t, f.bridgeTestFixture)
	}
	meshEngineSettled(t, a.meshEngineFixture)

	m.ManifestRev++
	m.Paused = true
	control := RoomControlEnvelope{V: 1, Type: "room_control", ConvID: m.ConvID, Action: "pause", ControlID: "pause-room", Manifest: &m, TS: stamp(a.now())}
	roomRuntimeDevice(t, a.bridgeTestFixture, owner, "pause-room", control)
	for _, f := range hosts {
		roomRuntimeWaitManifest(t, f.bridgeTestFixture, m)
	}
	hosts[1].command(func() {
		// Reply through the room handle issued by the earlier event.
		peer := handles[1]
		if err := hosts[1].mailbox.SendReply("session", peer, "paused reply"); err != nil {
			t.Error(err)
		}
		ev := roomRuntimeLastEvent(t, hosts[1].bridgeTestFixture, "paused reply")
		if ev.StopReason != RoomStopPaused {
			t.Errorf("paused outcome: %+v", ev)
		}
		rows, _ := hosts[1].mailbox.PendingMeshOutbox(0)
		if len(rows) != 0 {
			t.Errorf("paused room delivered: %+v", rows)
		}
	})
	m.ManifestRev++
	m.Paused = false
	control.Action, control.ControlID, control.Manifest = "resume", "resume-room", &m
	roomRuntimeDevice(t, a.bridgeTestFixture, owner, "resume-room", control)
	for _, f := range hosts {
		roomRuntimeWaitManifest(t, f.bridgeTestFixture, m)
	}
	if err := a.mailbox.SendReply("session", h, "after room resume"); err != nil {
		t.Fatal(err)
	}
	for _, f := range hosts[1:] {
		roomRuntimeDelivery(t, f.bridgeTestFixture)
	}
}

func TestRoomRuntimeUnsupportedPeer(t *testing.T) {
	a, b := newMeshEnginePair(t)
	o := roomRuntimeCertify(t, a, 159)
	roomRuntimeCap(t, a.bridgeTestFixture, o)
	if _, err := b.bridge.Mesh().SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "peer capability withdrawn", func() (bool, string) {
		ok := a.bridge.Mesh().PeerHasFeature(b.store.HostIdentity().HostID, "daemon_room_fanout")
		return !ok, fmt.Sprint(ok)
	})
	m := roomRuntimeManifest(a.bridgeTestFixture, o.d.SlotID, b.bridgeTestFixture)
	roomRuntimeUpsert(t, a.bridgeTestFixture, o, m)
	roomRuntimeWaitManifest(t, b.bridgeTestFixture, m)
	meshEngineSettled(t, a)
	d := roomRuntimeHuman(t, a.bridgeTestFixture, o, "unsupported-human")
	a.command(func() {
		if err := a.mailbox.SendReply("session", d.Handle, "skip old host"); err == nil {
			t.Error("expected unsupported peer error")
		}
		rows := roomRuntimeSyncRows(t, a.bridgeTestFixture, o.d.DeviceID)
		for _, r := range rows {
			var e RoomSyncEventEnvelope
			_ = json.Unmarshal(r.PayloadJSON, &e)
			if e.Text == "skip old host" {
				if e.StopReason != RoomStopPeerUnsupported || len(e.SkippedHosts) != 1 || e.SkippedHosts[0] != "B" {
					t.Errorf("unsupported host outcome: %+v", e)
				}
				return
			}
		}
		t.Error("unsupported sync copy missing")
	})
	meshEngineSettled(t, a)
	if len(b.deliveries) != 0 {
		t.Fatal("unsupported peer received room event")
	}
}
