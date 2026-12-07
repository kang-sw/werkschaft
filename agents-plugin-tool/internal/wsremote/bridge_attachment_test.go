package wsremote

import (
	"context"
	"crypto/ecdh"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsattach"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestBridgeAttachmentHealthAndSnapshots(t *testing.T) {
	var blobs atomic.Bool
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v1/health" || r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("unexpected probe %s", r.URL.Path)
		}
		json.NewEncoder(w).Encode(map[string]bool{"blobs": blobs.Load()})
	}))
	defer server.Close()
	f := newBridgeTestFixture(t, false)
	f.opts.HTTPClient = server.Client()
	b, err := NewBridge(f.opts)
	if err != nil {
		t.Fatal(err)
	}
	f.bridge = b
	b.ctx = context.Background()
	c := b.opts.Store.ServeConfig()
	c.RelayURL, c.HostToken = server.URL, "test-token"
	c.TransportKind = TransportDirectRelayWS
	if err := b.opts.Store.SetServeConfig(c); err != nil {
		t.Fatal(err)
	}
	b.resetAttachmentRelay(c)
	b.refreshAttachmentHealth(context.Background(), c.RelayURL, c.HostToken)
	if b.attachmentCapable() {
		t.Fatal("advertised blobs=false")
	}
	blobs.Store(true)
	b.refreshAttachmentHealth(context.Background(), c.RelayURL, c.HostToken)
	if !b.attachmentCapable() {
		t.Fatal("did not advertise blobs=true")
	}
	for _, local := range []bool{false, true} {
		raw, err := b.attachmentSnapshot([]SessionDirectoryEntry{}, local)
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got["attachments"] != !local {
			t.Fatalf("snapshot local=%v: %s", local, raw)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("snapshot triggered probe: %d", calls.Load())
	}
	blobs.Store(false)
	b.refreshAttachmentHealth(context.Background(), c.RelayURL, c.HostToken)
	if b.attachmentCapable() {
		t.Fatal("failed to clear capability")
	}
	b.clearAttachmentRelay()
	b.refreshAttachmentHealth(context.Background(), c.RelayURL, c.HostToken)
	if calls.Load() != 3 {
		t.Fatal("probed without relay")
	}
}

func TestBridgeAttachmentOwnerSlotsAndMeshFeatures(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	b := &Bridge{opts: BridgeOptions{Store: f.store}}
	owners := []RoomOwnerSlot{}
	owners = appendAttachmentOwner(owners, PairedDevice{DeviceID: "owner", SlotID: "slot"}, []string{"attachments"})
	owners = appendAttachmentOwner(owners, PairedDevice{DeviceID: "old", SlotID: "old"}, []string{"room_sync"})
	b.room.slots.Store(&roomSlotSnapshot{attachments: owners})
	got := b.AttachOwnerSlots()
	if !reflect.DeepEqual(got, []RoomOwnerSlot{{"owner", "slot"}}) {
		t.Fatalf("slots: %+v", got)
	}
	got[0].SlotID = "mutated"
	if b.AttachOwnerSlots()[0].SlotID != "slot" {
		t.Fatal("accessor aliases snapshot")
	}
	e := &MeshEngine{bridge: b, enabled: true}
	b.attachment.capable.Store(true)
	if !reflect.DeepEqual(e.attachmentHostFeatures(), []string{"daemon_room_fanout", "attachments"}) {
		t.Fatal(e.attachmentHostFeatures())
	}
	e.enabled = false
	if len(e.attachmentHostFeatures()) != 0 {
		t.Fatal("disabled mesh advertised features")
	}
}

func TestAttachmentReplyDescriptorsGateLocalDrawer(t *testing.T) {
	payload, _ := json.Marshal(map[string]any{"content": "[attachment: a]", "attachments": []wsattach.Descriptor{{Name: "a"}}})
	for _, local := range []bool{false, true} {
		raw, err := encodeOutbox(OutboxRow{Kind: "reply", PayloadJSON: payload}, local)
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		json.Unmarshal(raw, &got)
		_, has := got["attachments"]
		if has == local {
			t.Fatalf("local=%v descriptors gate: %s", local, raw)
		}
	}
}

func TestBridgeCheckServeHealthAttachmentTransitions(t *testing.T) {
	var blobs atomic.Bool
	var bridge *Bridge
	var authProbes atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Both health paths must leave the bridge lock available during HTTP.
		if !bridge.mu.TryLock() {
			t.Error("HTTP performed while bridge mutex held")
		} else {
			bridge.mu.Unlock()
		}
		if !bridge.opts.Store.mu.TryLock() {
			t.Error("HTTP performed while store mutex held")
		} else {
			bridge.opts.Store.mu.Unlock()
		}
		if r.URL.Path == "/v1/health" {
			if r.Header.Get("Authorization") != "" {
				authProbes.Add(1)
			}
			json.NewEncoder(w).Encode(map[string]any{"status": "ok", "protocol": "ws-remote-relay/v1", "blobs": blobs.Load()})
		} else {
			w.Write([]byte(`{}`))
		}
	}))
	defer server.Close()
	f := newBridgeTestFixture(t, false)
	f.opts.HTTPClient = server.Client()
	b, err := NewBridge(f.opts)
	if err != nil {
		t.Fatal(err)
	}
	f.bridge = b
	bridge = b
	c := f.store.ServeConfig()
	c.RelayURL, c.HostToken = server.URL, "token"
	if err := f.store.SetServeConfig(c); err != nil {
		t.Fatal(err)
	}
	b.resetAttachmentRelay(c)
	for _, enabled := range []bool{false, true, false, true} {
		blobs.Store(enabled)
		health, err := b.CheckServeHealth(context.Background(), c.RelayURL, c.HostToken)
		if err != nil || !health.HealthOK || !health.AuthOK {
			t.Fatalf("health=%+v err=%v", health, err)
		}
		if b.attachmentCapable() != enabled {
			t.Fatalf("capable=%v want %v", b.attachmentCapable(), enabled)
		}
	}
	// A saved credential update preceding actor reset cannot probe the old client.
	c.HostToken = "new-token"
	if err := f.store.SetServeConfig(c); err != nil {
		t.Fatal(err)
	}
	before := authProbes.Load()
	b.refreshAttachmentHealth(context.Background(), c.RelayURL, c.HostToken)
	if authProbes.Load() != before {
		t.Fatal("stale credential client probed")
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if b.attachmentCapable() || b.attachment.client.Load() != nil {
		t.Fatal("closed bridge retained attachment credentials")
	}
}

func TestBridgeAttachmentLiveDirectoryFlags(t *testing.T) {
	f := newBridgeTestFixture(t, false)
	f.start()
	online, key := f.seed("attach-online")
	offline, _ := f.seed("attach-offline")
	f.event(TransportEvent{Kind: TransportEventDeviceOnline, SlotID: online.SlotID})
	sent := f.mock.take()
	if len(sent) != 1 || sent[0].SlotID != online.SlotID {
		t.Fatalf("snapshot deliveries: %+v", sent)
	}
	snap := f.open(online, key, sent[0])
	if snap["type"] != "directory_snapshot" || snap["attachments"] != false {
		t.Fatalf("initial snapshot: %+v", snap)
	}
	for _, enabled := range []bool{true, false} {
		f.command(func() { f.bridge.setAttachmentCapable(enabled); f.bridge.publishDirectory() })
		sent = f.mock.take()
		if len(sent) != 1 || sent[0].SlotID != online.SlotID || sent[0].SlotID == offline.SlotID {
			t.Fatalf("transition %v deliveries: %+v", enabled, sent)
		}
		delta := f.open(online, key, sent[0])
		if delta["type"] != "directory_delta" || delta["attachments"] != enabled {
			t.Fatalf("transition %v delta: %+v", enabled, delta)
		}
		up, upOK := delta["upsert"].([]any)
		remove, removeOK := delta["remove"].([]any)
		if !upOK || !removeOK || len(up) != 0 || len(remove) != 0 {
			t.Fatalf("capability delta must have empty arrays: %+v", delta)
		}
		f.command(func() { f.bridge.publishDirectory() })
		if sent := f.mock.take(); len(sent) != 0 {
			t.Fatalf("unchanged capability emitted %+v", sent)
		}
	}
	e := &MeshEngine{bridge: f.bridge, enabled: true}
	if got := e.attachmentHostFeatures(); !reflect.DeepEqual(got, []string{"daemon_room_fanout"}) {
		t.Fatalf("incapable enabled host features: %v", got)
	}
}

func TestBridgeAttachmentCertifiedOwnerLifecycle(t *testing.T) {
	af := newAccountPairFixture(t, nil)
	cert, priv := slotDeviceCert(t, af, 112, false, "", nil)
	slotSync(t, af.manager)
	_, grant := openDeviceGrant(t, af, cert, priv)
	key, err := ecdh.X25519().NewPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	f := newBridgeTestFixture(t, false)
	sleeping := make(chan struct{}, 1)
	f.store = af.store
	f.opts.Store = af.store
	f.opts.HTTPClient = af.server.Client()
	f.opts.CFDeploy.Sleep = func(ctx context.Context, _ time.Duration) error {
		select {
		case sleeping <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return ctx.Err()
	}
	f.start()
	wstestutil.WaitSignal(t, "account manager entered sleep", sleeping)
	owner, ok := f.store.Device(grant.SlotID)
	if !ok {
		t.Fatal("certified device missing")
	}
	if got := f.bridge.AttachOwnerSlots(); len(got) != 0 {
		t.Fatalf("owner without feature: %+v", got)
	}
	guest, guestKey := f.seed("attach-guest")
	caps := DeviceCapabilitiesEnvelope{V: 1, Type: "device_capabilities", Features: []string{"attachments"}}
	f.inbound(guest, guestKey, 1, "guest-attach-cap", caps)
	if got := f.store.DeviceFeatures(guest.SlotID); !reflect.DeepEqual(got, []string{"attachments"}) {
		t.Fatalf("guest feature was not admitted: %v", got)
	}
	if got := f.bridge.AttachOwnerSlots(); len(got) != 0 {
		t.Fatalf("guest promoted: %+v", got)
	}
	f.inbound(owner, key, 2, "owner-attach-cap", caps)
	want := []RoomOwnerSlot{{DeviceID: owner.DeviceID, SlotID: owner.SlotID}}
	if got := f.bridge.AttachOwnerSlots(); !reflect.DeepEqual(got, want) {
		t.Fatalf("certified attachment owner: %+v want %+v", got, want)
	}
	// Attachment ownership is independent of room_sync.
	if got := f.bridge.RoomOwnerSlots(); len(got) != 0 {
		t.Fatalf("attachments granted room ownership: %+v", got)
	}
	mismatched := owner
	mismatched.PublicKey = testDevicePublicKey(t)
	if err := f.store.UpsertDevice(mismatched); err != nil {
		t.Fatal(err)
	}
	if got := f.bridge.AttachOwnerSlots(); len(got) != 0 {
		t.Fatalf("mismatched key retained ownership: %+v", got)
	}
	if err := f.store.UpsertDevice(owner); err != nil {
		t.Fatal(err)
	}
	if got := f.bridge.AttachOwnerSlots(); !reflect.DeepEqual(got, want) {
		t.Fatalf("restored key did not restore ownership: %+v", got)
	}
	if err := f.bridge.Account().Revoke(context.Background(), cert.Cert.Ed25519Pub, "retire", 0); err != nil {
		t.Fatal(err)
	}
	slotSync(t, f.bridge.Account())
	if got := f.bridge.AttachOwnerSlots(); len(got) != 0 {
		t.Fatalf("revoked owner retained ownership: %+v", got)
	}
}
