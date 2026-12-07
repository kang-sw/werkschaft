package wsremote

import (
	"context"
	"crypto/ecdh"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestBridgeDeviceCapabilitiesAdmissionAndACK(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	f.start()

	d, key := f.seed("slot-admit")
	validEnv := DeviceCapabilitiesEnvelope{
		V:        1,
		Type:     "device_capabilities",
		Features: []string{roomSyncFeature},
		TS:       "2026-12-08T00:00:00Z",
	}
	f.inbound(d, key, 1, "cap-valid", validEnv)

	if got := f.cursor(); got != 1 {
		t.Fatalf("cursor after valid capabilities = %d, want 1", got)
	}
	if !reflect.DeepEqual(f.store.DeviceFeatures(d.SlotID), []string{roomSyncFeature}) {
		t.Fatalf("DeviceFeatures = %v, want [%s]", f.store.DeviceFeatures(d.SlotID), roomSyncFeature)
	}
	var ackSeq uint64
	for _, env := range f.mock.take() {
		if env.Kind == TransportSendAck {
			ackSeq = env.UpToSeq
		}
	}
	if ackSeq != 1 {
		t.Fatalf("ack UpToSeq = %d, want 1", ackSeq)
	}

	// Invalid device_capabilities payloads ACK cleanly with no store effect.
	invalidCases := []struct {
		id      string
		payload any
	}{
		{"cap-bad-feature", map[string]any{"v": 1, "type": "device_capabilities", "features": []string{"BAD"}}},
		{"cap-null-features", map[string]any{"v": 1, "type": "device_capabilities", "features": nil}},
		{"cap-extra-field", map[string]any{"v": 1, "type": "device_capabilities", "features": []string{}, "extra": 1}},
	}
	seq := uint64(2)
	for _, tc := range invalidCases {
		f.inbound(d, key, seq, tc.id, tc.payload)
		if got := f.cursor(); got != seq {
			t.Fatalf("%s cursor = %d, want %d", tc.id, got, seq)
		}
		if !reflect.DeepEqual(f.store.DeviceFeatures(d.SlotID), []string{roomSyncFeature}) {
			t.Fatalf("%s mutated DeviceFeatures = %v", tc.id, f.store.DeviceFeatures(d.SlotID))
		}
		sent := f.mock.take()
		if len(sent) != 1 || sent[0].Kind != TransportSendAck || sent[0].UpToSeq != seq {
			t.Fatalf("%s sent = %+v, want single ACK seq %d", tc.id, sent, seq)
		}
		seq++
	}

	// Unknown envelope types ACK cleanly with no store or delivery effect.
	f.inbound(d, key, seq, "unknown-type", map[string]any{"v": 1, "type": "future_room_control", "payload": 1})
	if got := f.cursor(); got != seq {
		t.Fatalf("unknown type cursor = %d, want %d", got, seq)
	}
	if len(f.deliveries) != 0 {
		t.Fatalf("unknown type enqueued %d deliveries", len(f.deliveries))
	}
	if !reflect.DeepEqual(f.store.DeviceFeatures(d.SlotID), []string{roomSyncFeature}) {
		t.Fatalf("unknown type mutated DeviceFeatures = %v", f.store.DeviceFeatures(d.SlotID))
	}
	sent := f.mock.take()
	if len(sent) != 1 || sent[0].Kind != TransportSendAck || sent[0].UpToSeq != seq {
		t.Fatalf("unknown type sent = %+v, want single ACK seq %d", sent, seq)
	}
	seq++

	// Empty features list clears stored capabilities and ACKs.
	f.inbound(d, key, seq, "cap-clear", DeviceCapabilitiesEnvelope{V: 1, Type: "device_capabilities", Features: []string{}})
	if got := f.cursor(); got != seq {
		t.Fatalf("clear cursor = %d, want %d", got, seq)
	}
	if got := f.store.DeviceFeatures(d.SlotID); got != nil {
		t.Fatalf("DeviceFeatures after clear = %v, want nil", got)
	}
}

func TestBridgeAccountOwnerAndRoomOwnerSlots(t *testing.T) {
	af := newAccountPairFixture(t, nil)
	cert1, priv1 := slotDeviceCert(t, af, 112, false, "", nil)
	cert2, priv2 := slotDeviceCert(t, af, 120, false, "", nil)
	slotSync(t, af.manager)
	_, reply1 := openDeviceGrant(t, af, cert1, priv1)
	_, reply2 := openDeviceGrant(t, af, cert2, priv2)

	key1, err := ecdh.X25519().NewPrivateKey(priv1)
	if err != nil {
		t.Fatal(err)
	}
	key2, err := ecdh.X25519().NewPrivateKey(priv2)
	if err != nil {
		t.Fatal(err)
	}

	g := newBridgeTestFixture(t, false)
	sleeping := make(chan struct{}, 1)
	g.store = af.store
	g.opts.Store = af.store
	g.opts.HTTPClient = af.server.Client()
	g.opts.CFDeploy.Sleep = func(ctx context.Context, _ time.Duration) error {
		select {
		case sleeping <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return ctx.Err()
	}
	g.start()
	wstestutil.WaitSignal(t, "account manager entered sleep", sleeping)

	var gained []RoomOwnerSlot
	g.command(func() {
		g.bridge.onRoomSyncGained = func(slot RoomOwnerSlot) {
			gained = append(gained, slot)
		}
	})

	if !g.bridge.AccountOwnerSlot(reply1.SlotID) || !g.bridge.AccountOwnerSlot(reply2.SlotID) {
		t.Fatalf("expected both certified devices to be account owner slots")
	}
	if got := g.bridge.RoomOwnerSlots(); len(got) != 0 {
		t.Fatalf("initial RoomOwnerSlots = %+v, want empty", got)
	}

	// Guest device is not an account owner even when it advertises room_sync.
	guest, guestKey := g.seed("guest-slot")
	if g.bridge.AccountOwnerSlot(guest.SlotID) {
		t.Fatalf("guest slot reported as AccountOwnerSlot")
	}
	g.inbound(guest, guestKey, 1, "guest-cap", DeviceCapabilitiesEnvelope{V: 1, Type: "device_capabilities", Features: []string{roomSyncFeature}})
	if !reflect.DeepEqual(g.store.DeviceFeatures(guest.SlotID), []string{roomSyncFeature}) {
		t.Fatalf("guest DeviceFeatures = %v, want [%s]", g.store.DeviceFeatures(guest.SlotID), roomSyncFeature)
	}
	if len(g.bridge.RoomOwnerSlots()) != 0 {
		t.Fatalf("guest promoted to RoomOwnerSlots: %+v", g.bridge.RoomOwnerSlots())
	}
	g.command(func() {
		if len(gained) != 0 {
			t.Fatalf("guest fired onRoomSyncGained: %+v", gained)
		}
	})

	d1, ok := g.store.Device(reply1.SlotID)
	if !ok {
		t.Fatalf("missing device %s", reply1.SlotID)
	}
	d2, ok := g.store.Device(reply2.SlotID)
	if !ok {
		t.Fatalf("missing device %s", reply2.SlotID)
	}

	// Owner device 1 gains room_sync.
	g.inbound(d1, key1, 2, "owner1-cap", DeviceCapabilitiesEnvelope{V: 1, Type: "device_capabilities", Features: []string{roomSyncFeature}})
	want1 := []RoomOwnerSlot{{DeviceID: d1.DeviceID, SlotID: d1.SlotID}}
	if !reflect.DeepEqual(g.bridge.RoomOwnerSlots(), want1) {
		t.Fatalf("RoomOwnerSlots after owner1 = %+v, want %+v", g.bridge.RoomOwnerSlots(), want1)
	}
	g.command(func() {
		if !reflect.DeepEqual(gained, want1) {
			t.Fatalf("onRoomSyncGained = %+v, want %+v", gained, want1)
		}
	})

	// Repeat room_sync must not re-fire onRoomSyncGained.
	g.inbound(d1, key1, 3, "owner1-repeat", DeviceCapabilitiesEnvelope{V: 1, Type: "device_capabilities", Features: []string{roomSyncFeature}})
	g.command(func() {
		if len(gained) != 1 {
			t.Fatalf("repeat room_sync fired onRoomSyncGained again: %+v", gained)
		}
	})

	// Owner device 2 gains room_sync; RoomOwnerSlots stays sorted by SlotID.
	g.inbound(d2, key2, 4, "owner2-cap", DeviceCapabilitiesEnvelope{V: 1, Type: "device_capabilities", Features: []string{roomSyncFeature}})
	wantBoth := []RoomOwnerSlot{
		{DeviceID: d1.DeviceID, SlotID: d1.SlotID},
		{DeviceID: d2.DeviceID, SlotID: d2.SlotID},
	}
	if d2.SlotID < d1.SlotID {
		wantBoth[0], wantBoth[1] = wantBoth[1], wantBoth[0]
	}
	if !reflect.DeepEqual(g.bridge.RoomOwnerSlots(), wantBoth) {
		t.Fatalf("RoomOwnerSlots after both = %+v, want %+v", g.bridge.RoomOwnerSlots(), wantBoth)
	}
	g.command(func() {
		if len(gained) != 2 || gained[1] != (RoomOwnerSlot{DeviceID: d2.DeviceID, SlotID: d2.SlotID}) {
			t.Fatalf("onRoomSyncGained after owner2 = %+v", gained)
		}
	})

	// Key mismatch disqualifies owner1 from AccountOwnerSlot and RoomOwnerSlots.
	mismatched := d1
	mismatched.PublicKey = testDevicePublicKey(t)
	if err := g.store.UpsertDevice(mismatched); err != nil {
		t.Fatal(err)
	}
	if g.bridge.AccountOwnerSlot(d1.SlotID) {
		t.Fatalf("mismatched key still reported as AccountOwnerSlot")
	}
	want2 := []RoomOwnerSlot{{DeviceID: d2.DeviceID, SlotID: d2.SlotID}}
	if !reflect.DeepEqual(g.bridge.RoomOwnerSlots(), want2) {
		t.Fatalf("RoomOwnerSlots after key mismatch = %+v, want %+v", g.bridge.RoomOwnerSlots(), want2)
	}

	// Restoring matching key restores owner1.
	if err := g.store.UpsertDevice(d1); err != nil {
		t.Fatal(err)
	}
	if !g.bridge.AccountOwnerSlot(d1.SlotID) {
		t.Fatalf("restored key not reported as AccountOwnerSlot")
	}
	if !reflect.DeepEqual(g.bridge.RoomOwnerSlots(), wantBoth) {
		t.Fatalf("RoomOwnerSlots after key restore = %+v, want %+v", g.bridge.RoomOwnerSlots(), wantBoth)
	}

	// Revoking owner1 removes it from AccountOwnerSlot and RoomOwnerSlots.
	if err := g.bridge.Account().Revoke(context.Background(), cert1.Cert.Ed25519Pub, "retire", 0); err != nil {
		t.Fatal(err)
	}
	slotSync(t, g.bridge.Account())
	if g.bridge.AccountOwnerSlot(d1.SlotID) {
		t.Fatalf("revoked device still reported as AccountOwnerSlot")
	}
	if !reflect.DeepEqual(g.bridge.RoomOwnerSlots(), want2) {
		t.Fatalf("RoomOwnerSlots after revoke = %+v, want %+v", g.bridge.RoomOwnerSlots(), want2)
	}
}

func TestBridgeDirectoryDaemonRoomFanoutAndLocalSnapshot(t *testing.T) {
	// Pre-Start check: Mesh() and manual view.Store work with no goroutines started.
	pre := newBridgeTestFixture(t, false)
	b, err := NewBridge(pre.opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	if b.Mesh() == nil {
		t.Fatal("expected non-nil Mesh() before Start")
	}
	if b.daemonRoomFanout() {
		t.Fatal("expected daemonRoomFanout() false initially")
	}
	b.Mesh().view.Store(&MeshStatus{Available: true, MeshEnabled: true})
	if !b.daemonRoomFanout() {
		t.Fatal("expected daemonRoomFanout() true after MeshStatus store before Start")
	}
	localRaw, err := b.InitialLocalSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(localRaw), "daemon_room_fanout") {
		t.Fatalf("InitialLocalSnapshot unexpectedly contained daemon_room_fanout: %s", localRaw)
	}

	// Running bridge: remote snapshot carries daemon_room_fanout, toggles emit empty delta to online devices only.
	f := newBridgeTestFixture(t, false)
	f.start()
	// Wait for MeshEngine's initial startup refresh() so subsequent manual view.Store is deterministic.
	if err := f.bridge.Mesh().call(context.Background(), func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}

	onlineDev, onlineKey := f.seed("online-slot")
	offlineDev, offlineKey := f.seed("offline-slot")

	f.event(TransportEvent{Kind: TransportEventDeviceOnline, SlotID: onlineDev.SlotID})
	sent := f.mock.take()
	if len(sent) != 1 || sent[0].SlotID != onlineDev.SlotID {
		t.Fatalf("online snapshot sent = %+v, want 1 envelope for %s", sent, onlineDev.SlotID)
	}
	snap := f.open(onlineDev, onlineKey, sent[0])
	if snap["type"] != "directory_snapshot" {
		t.Fatalf("snapshot type = %v, want directory_snapshot", snap["type"])
	}
	if fanout, ok := snap["daemon_room_fanout"].(bool); !ok || fanout {
		t.Fatalf("initial remote snapshot daemon_room_fanout = %v (present=%v), want false", snap["daemon_room_fanout"], ok)
	}

	// Enable fanout -> empty directory_delta with daemon_room_fanout=true to online devices only.
	f.command(func() {
		f.bridge.Mesh().view.Store(&MeshStatus{Available: true, MeshEnabled: true})
		f.bridge.publishDirectory()
	})
	sent = f.mock.take()
	if len(sent) != 1 || sent[0].SlotID != onlineDev.SlotID {
		t.Fatalf("enable delta sent = %+v, want 1 envelope for %s", sent, onlineDev.SlotID)
	}
	delta := f.open(onlineDev, onlineKey, sent[0])
	if delta["type"] != "directory_delta" {
		t.Fatalf("delta type = %v, want directory_delta", delta["type"])
	}
	if upsert, _ := delta["upsert"].([]any); len(upsert) != 0 {
		t.Fatalf("toggle delta upsert = %v, want empty", upsert)
	}
	if remove, _ := delta["remove"].([]any); len(remove) != 0 {
		t.Fatalf("toggle delta remove = %v, want empty", remove)
	}
	if fanout, ok := delta["daemon_room_fanout"].(bool); !ok || !fanout {
		t.Fatalf("enable delta daemon_room_fanout = %v (present=%v), want true", delta["daemon_room_fanout"], ok)
	}

	// Local InitialLocalSnapshot omits daemon_room_fanout even when fanout is enabled.
	localRaw, err = f.bridge.InitialLocalSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	var localObj map[string]any
	if err := json.Unmarshal(localRaw, &localObj); err != nil {
		t.Fatal(err)
	}
	if _, exists := localObj["daemon_room_fanout"]; exists {
		t.Fatalf("InitialLocalSnapshot included daemon_room_fanout: %s", localRaw)
	}

	// Repeat publishDirectory with unchanged fanout sends nothing.
	f.command(func() {
		f.bridge.publishDirectory()
	})
	if sent := f.mock.take(); len(sent) != 0 {
		t.Fatalf("unchanged publishDirectory sent %+v, want 0", sent)
	}

	// Newly coming online while fanout=true receives snapshot with daemon_room_fanout=true.
	f.event(TransportEvent{Kind: TransportEventDeviceOnline, SlotID: offlineDev.SlotID})
	sent = f.mock.take()
	if len(sent) != 1 || sent[0].SlotID != offlineDev.SlotID {
		t.Fatalf("second device online sent = %+v, want 1 envelope for %s", sent, offlineDev.SlotID)
	}
	snap2 := f.open(offlineDev, offlineKey, sent[0])
	if fanout, ok := snap2["daemon_room_fanout"].(bool); !ok || !fanout {
		t.Fatalf("second device snapshot daemon_room_fanout = %v (present=%v), want true", snap2["daemon_room_fanout"], ok)
	}

	// Disable fanout -> empty directory_delta with daemon_room_fanout=false to both online devices.
	f.command(func() {
		f.bridge.Mesh().view.Store(&MeshStatus{Available: true, MeshEnabled: false})
		f.bridge.publishDirectory()
	})
	sent = f.mock.take()
	if len(sent) != 2 {
		t.Fatalf("disable delta sent %d envelopes, want 2", len(sent))
	}
	for _, env := range sent {
		dev, key := onlineDev, onlineKey
		if env.SlotID == offlineDev.SlotID {
			dev, key = offlineDev, offlineKey
		}
		d := f.open(dev, key, env)
		if d["type"] != "directory_delta" {
			t.Fatalf("disable delta type = %v, want directory_delta", d["type"])
		}
		if fanout, ok := d["daemon_room_fanout"].(bool); !ok || fanout {
			t.Fatalf("disable delta daemon_room_fanout = %v (present=%v), want false", d["daemon_room_fanout"], ok)
		}
	}
}
