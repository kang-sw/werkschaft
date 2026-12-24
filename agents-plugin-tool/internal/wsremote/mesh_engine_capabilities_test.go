package wsremote

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func sealTestMeshPayload(t *testing.T, from, to *meshEngineFixture, p MeshPayload) meshFrame {
	t.Helper()
	p.V = 1
	p.SentAt = stamp(from.now())
	raw, err := EncodeMeshPayload(p)
	if err != nil {
		t.Fatal(err)
	}
	local, peer := from.store.HostIdentity(), to.store.HostIdentity()
	key, err := DeriveMeshKey(local.PrivateKey, peer.PublicKey, from.store.accountState().AccountID, local.HostID, peer.HostID)
	if err != nil {
		t.Fatal(err)
	}
	id, err := RandomEnvelopeID()
	if err != nil {
		t.Fatal(err)
	}
	wire, err := SealMesh(key, from.store.accountState().AccountID, local.HostID, peer.HostID, id, raw)
	if err != nil {
		t.Fatal(err)
	}
	return meshFrame{Type: "envelope", SrcHost: local.HostID, EnvelopeID: id, Ciphertext: wire, Seq: 1}
}

func decodeTestMeshEnvelope(t *testing.T, from, to *meshEngineFixture, accountID, envelopeID, ciphertext string) MeshPayload {
	t.Helper()
	local, peer := to.store.HostIdentity(), from.store.HostIdentity()
	key, err := DeriveMeshKey(local.PrivateKey, peer.PublicKey, accountID, peer.HostID, local.HostID)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := OpenMesh(key, accountID, peer.HostID, local.HostID, envelopeID, ciphertext)
	if err != nil {
		t.Fatal(err)
	}
	p, disp, err := DecodeMeshPayload(raw)
	if err != nil || disp != MeshDecoded {
		t.Fatalf("decode mesh payload failed: disp=%v err=%v", disp, err)
	}
	return p
}

func TestMeshEngineCapabilitiesOrdering(t *testing.T) {
	a, b := newMeshEnginePair(t)
	aHost := a.store.HostIdentity().HostID
	bHost := b.store.HostIdentity().HostID
	// Wait until A has consumed B's full initial flush_complete sequence
	// (host_capabilities, directory_snapshot, roster_head) and any initial
	// SetEnabled snapshots so no startup frame remains queued past cursor.
	wstestutil.Wait(t, "initial peer capability and startup frames consumed", func() (bool, string) {
		cur := a.store.MeshCursors()[bHost]
		if !a.bridge.Mesh().PeerHasFeature(bHost, "daemon_room_fanout") || cur < 3 {
			return false, fmt.Sprintf("cur=%d features=%v", cur, a.store.PeerFeatures())
		}
		inboxes, err := a.relayStore.MeshReplay(aHost, map[string]uint64{bHost: cur}, a.now())
		if err != nil {
			return false, err.Error()
		}
		for _, inbox := range inboxes {
			if inbox.Source == bHost && len(inbox.Envelopes) > 0 {
				return false, fmt.Sprintf("cur=%d remaining=%d", cur, len(inbox.Envelopes))
			}
		}
		return true, ""
	})
	quietMeshEngine(t, a)
	cursor := a.store.MeshCursors()[bHost]
	if _, err := b.bridge.Mesh().SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	if _, err := b.bridge.Mesh().SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	var payloads []MeshPayload
	accountID := a.store.accountState().AccountID
	wstestutil.Wait(t, "ordered capabilities before snapshots", func() (bool, string) {
		inboxes, err := a.relayStore.MeshReplay(aHost, map[string]uint64{bHost: cursor}, a.now())
		if err != nil {
			return false, err.Error()
		}
		payloads = nil
		for _, inbox := range inboxes {
			if inbox.Source != bHost {
				continue
			}
			for _, env := range inbox.Envelopes {
				payloads = append(payloads, decodeTestMeshEnvelope(t, b, a, accountID, env.EnvelopeID, env.Ciphertext))
			}
		}
		return len(payloads) >= 4, fmt.Sprintf("got %d payloads", len(payloads))
	})
	wantKinds := []string{"host_capabilities", "directory_snapshot", "host_capabilities", "directory_snapshot"}
	for i, want := range wantKinds {
		if payloads[i].Kind != want {
			t.Fatalf("payload[%d].Kind = %q, want %q (all=%+v)", i, payloads[i].Kind, want, payloads)
		}
	}
	if len(payloads[0].Features) != 0 {
		t.Fatalf("disabled host_capabilities features = %v, want empty", payloads[0].Features)
	}
	if !reflect.DeepEqual(payloads[2].Features, []string{"daemon_room_fanout"}) {
		t.Fatalf("enabled host_capabilities features = %v, want [daemon_room_fanout]", payloads[2].Features)
	}
}

func TestMeshEngineCapabilitiesToggleAndDowngrade(t *testing.T) {
	a, b := newMeshEnginePair(t)
	bHost := b.store.HostIdentity().HostID
	wstestutil.Wait(t, "peer capability enabled", func() (bool, string) {
		return a.bridge.Mesh().PeerHasFeature(bHost, "daemon_room_fanout"), fmt.Sprint(a.store.PeerFeatures())
	})
	if _, err := b.bridge.Mesh().SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "peer capability cleared on disable", func() (bool, string) {
		return !a.bridge.Mesh().PeerHasFeature(bHost, "daemon_room_fanout"), fmt.Sprint(a.store.PeerFeatures())
	})
	if _, err := b.bridge.Mesh().SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "peer capability restored on enable", func() (bool, string) {
		return a.bridge.Mesh().PeerHasFeature(bHost, "daemon_room_fanout"), fmt.Sprint(a.store.PeerFeatures())
	})

	wstestutil.Wait(t, "enable snapshot consumed", func() (bool, string) {
		seen := true
		err := a.bridge.Mesh().call(context.Background(), func(context.Context) error {
			seen = a.bridge.Mesh().capSeen[bHost]
			return nil
		})
		return err == nil && !seen, fmt.Sprintf("capSeen=%v err=%v", seen, err)
	})

	quietMeshEngine(t, b)
	quietMeshEngine(t, a)
	// A directory_snapshot without a preceding host_capabilities clears features.
	snap := sealTestMeshPayload(t, b, a, MeshPayload{Kind: "directory_snapshot", Entries: []SessionDirectoryEntry{}})
	if err := a.bridge.Mesh().call(context.Background(), func(ctx context.Context) error {
		snap.Seq = a.store.MeshCursors()[bHost] + 1
		return a.bridge.Mesh().inbound(ctx, snap)
	}); err != nil {
		t.Fatal(err)
	}
	if a.bridge.Mesh().PeerHasFeature(bHost, "daemon_room_fanout") {
		t.Fatal("expected PeerHasFeature false after snapshot without host_capabilities")
	}
	if got := a.store.PeerFeatures()[bHost]; len(got) != 0 {
		t.Fatalf("persisted PeerFeatures[%s] = %v, want empty", bHost, got)
	}

	// host_capabilities marks seen; following directory_snapshot keeps features and resets seen.
	caps := sealTestMeshPayload(t, b, a, MeshPayload{Kind: "host_capabilities", Features: []string{"daemon_room_fanout"}})
	snap1 := sealTestMeshPayload(t, b, a, MeshPayload{Kind: "directory_snapshot", Entries: []SessionDirectoryEntry{}})
	snap2 := sealTestMeshPayload(t, b, a, MeshPayload{Kind: "directory_snapshot", Entries: []SessionDirectoryEntry{}})
	if err := a.bridge.Mesh().call(context.Background(), func(ctx context.Context) error {
		caps.Seq = a.store.MeshCursors()[bHost] + 1
		snap1.Seq, snap2.Seq = caps.Seq+1, caps.Seq+2
		if err := a.bridge.Mesh().inbound(ctx, caps); err != nil {
			return err
		}
		if err := a.bridge.Mesh().inbound(ctx, snap1); err != nil {
			return err
		}
		if !a.bridge.Mesh().PeerHasFeature(bHost, "daemon_room_fanout") {
			t.Fatal("expected PeerHasFeature true after host_capabilities + directory_snapshot")
		}
		return a.bridge.Mesh().inbound(ctx, snap2)
	}); err != nil {
		t.Fatal(err)
	}
	if a.bridge.Mesh().PeerHasFeature(bHost, "daemon_room_fanout") {
		t.Fatal("expected PeerHasFeature false after second snapshot without host_capabilities (seen must reset)")
	}
}

func TestMeshEngineCapabilitiesRestartAndBindingRemoval(t *testing.T) {
	a, b := newMeshEnginePair(t)
	bHost := b.store.HostIdentity().HostID
	wstestutil.Wait(t, "peer capability before restart", func() (bool, string) {
		return a.bridge.Mesh().PeerHasFeature(bHost, "daemon_room_fanout"), fmt.Sprint(a.store.PeerFeatures())
	})
	if err := a.bridge.Close(); err != nil {
		t.Fatal(err)
	}
	opts := a.mailbox.opts
	if err := a.mailbox.Close(); err != nil {
		t.Fatal(err)
	}
	if err := a.store.Close(); err != nil {
		t.Fatal(err)
	}
	var err error
	a.mailbox, err = Open(a.dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	a.store, err = openFixtureBridgeStore(t, filepath.Join(a.dir, BridgeDBName), BridgeStoreOptions{Now: a.now})
	if err != nil {
		t.Fatal(err)
	}
	a.opts.Store = a.store
	a.opts.Mailbox = a.mailbox
	a.bridge, err = NewBridge(a.opts)
	if err != nil {
		t.Fatal(err)
	}
	if !a.bridge.Mesh().PeerHasFeature(bHost, "daemon_room_fanout") {
		t.Fatal("expected persisted PeerHasFeature true immediately after NewBridge restart")
	}
	if err = a.bridge.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "restarted mesh connected", func() (bool, string) {
		s := a.bridge.Mesh().Status()
		return s.Available && s.ConnectionState == ConnConnected, fmt.Sprintf("%+v", s)
	})
	if !a.bridge.Mesh().PeerHasFeature(bHost, "daemon_room_fanout") {
		t.Fatal("expected PeerHasFeature true after restart")
	}

	if _, err := a.bridge.Account().Leave(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "empty snapshot after binding removal", func() (bool, string) {
		s := a.bridge.Mesh().Status()
		return !s.Available && !a.bridge.Mesh().PeerHasFeature(bHost, "daemon_room_fanout"), fmt.Sprintf("%+v", s)
	})
}
