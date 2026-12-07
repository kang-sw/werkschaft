package wsremote

import (
	"context"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func bridgeStoreSQL(t *testing.T, s *BridgeStore, stmt string) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.conn.ExecContext(context.Background(), stmt); err != nil {
		t.Fatal(err)
	}
}

func installMeshCursorFault(t *testing.T, s *BridgeStore, srcHost string, seq uint64) {
	t.Helper()
	wantSeq := strconv.FormatUint(seq, 10)
	// SQLite stores last_seq as TEXT; match both INSERT and UPDATE paths for
	// the exact (src_host_id, seq) tuple so earlier frames commit normally.
	t.Cleanup(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.closed && s.conn != nil {
			_, _ = s.conn.ExecContext(context.Background(), "DROP TRIGGER IF EXISTS fail_mesh_cursor_insert; DROP TRIGGER IF EXISTS fail_mesh_cursor_update;")
		}
	})
	bridgeStoreSQL(t, s, fmt.Sprintf(
		"CREATE TRIGGER fail_mesh_cursor_insert BEFORE INSERT ON bridge_mesh_cursors WHEN NEW.src_host_id='%s' AND NEW.last_seq='%s' BEGIN SELECT RAISE(ABORT,'injected cursor advance failure'); END",
		srcHost, wantSeq))
	bridgeStoreSQL(t, s, fmt.Sprintf(
		"CREATE TRIGGER fail_mesh_cursor_update BEFORE UPDATE ON bridge_mesh_cursors WHEN NEW.src_host_id='%s' AND NEW.last_seq='%s' BEGIN SELECT RAISE(ABORT,'injected cursor advance failure'); END",
		srcHost, wantSeq))
}

func dropMeshCursorFault(t *testing.T, s *BridgeStore) {
	t.Helper()
	bridgeStoreSQL(t, s, "DROP TRIGGER IF EXISTS fail_mesh_cursor_insert; DROP TRIGGER IF EXISTS fail_mesh_cursor_update;")
}

func TestMeshEngineSnapshotCursorFailureReplayRetainsCapabilities(t *testing.T) {
	a, b := newMeshEnginePair(t)
	bHost := b.store.HostIdentity().HostID
	wstestutil.Wait(t, "initial peer capability", func() (bool, string) {
		return a.bridge.Mesh().PeerHasFeature(bHost, "daemon_room_fanout"), fmt.Sprint(a.store.PeerFeatures())
	})
	quietMeshEngine(t, a)
	quietMeshEngine(t, b)

	// Baseline: clear peer capabilities via a snapshot without host_capabilities.
	seq0 := a.store.MeshCursors()[bHost] + 1
	bare := sealTestMeshPayload(t, b, a, MeshPayload{Kind: "directory_snapshot", Entries: []SessionDirectoryEntry{}})
	bare.Seq = seq0
	_ = a.bridge.Mesh().call(context.Background(), func(ctx context.Context) error {
		return a.bridge.Mesh().frame(ctx, bare)
	})
	if a.store.MeshCursors()[bHost] != seq0 {
		t.Fatalf("baseline cursor = %d, want %d", a.store.MeshCursors()[bHost], seq0)
	}
	if a.bridge.Mesh().PeerHasFeature(bHost, "daemon_room_fanout") || len(a.store.PeerHostFeatures(bHost)) != 0 {
		t.Fatalf("baseline snapshot did not clear features: mem=%v store=%v",
			a.bridge.Mesh().PeerHasFeature(bHost, "daemon_room_fanout"), a.store.PeerHostFeatures(bHost))
	}

	// Peer advertises capabilities at seq1 and then sends directory_snapshot at seq2.
	seq1 := seq0 + 1
	seq2 := seq1 + 1
	caps := sealTestMeshPayload(t, b, a, MeshPayload{Kind: "host_capabilities", Features: []string{"daemon_room_fanout"}})
	caps.Seq = seq1
	snap := sealTestMeshPayload(t, b, a, MeshPayload{
		Kind: "directory_snapshot",
		Entries: []SessionDirectoryEntry{{
			SessionReplyID: "session",
			SessionLabel:   "B-after-cap",
			BindingMode:    RemoteBound,
			DeliveryMode:   AutoWake,
			Status:         "active",
		}},
	})
	snap.Seq = seq2

	// host_capabilities@seq1 applies and checkpoints its cursor (expected
	// disconnected ACK write error occurs after advanceMeshCursor commits).
	_ = a.bridge.Mesh().call(context.Background(), func(ctx context.Context) error {
		return a.bridge.Mesh().frame(ctx, caps)
	})
	if a.store.MeshCursors()[bHost] != seq1 {
		t.Fatalf("host_capabilities cursor = %d, want %d", a.store.MeshCursors()[bHost], seq1)
	}
	if !a.bridge.Mesh().PeerHasFeature(bHost, "daemon_room_fanout") {
		t.Fatal("expected PeerHasFeature true after host_capabilities")
	}

	// Inject cursor-advance failure for directory_snapshot@seq2.
	installMeshCursorFault(t, a.store, bHost, seq2)
	err := a.bridge.Mesh().call(context.Background(), func(ctx context.Context) error {
		return a.bridge.Mesh().frame(ctx, snap)
	})
	if err == nil || !strings.Contains(err.Error(), "injected cursor advance failure") {
		t.Fatalf("expected injected cursor advance failure, got %v", err)
	}
	if a.store.MeshCursors()[bHost] != seq1 {
		t.Fatalf("cursor advanced despite fault: got %d, want %d", a.store.MeshCursors()[bHost], seq1)
	}
	if !a.bridge.Mesh().PeerHasFeature(bHost, "daemon_room_fanout") {
		t.Fatal("features cleared on failed snapshot cursor advance")
	}

	// Clear the fault and replay ONLY directory_snapshot@seq2 (cursor stayed at seq1).
	dropMeshCursorFault(t, a.store)
	_ = a.bridge.Mesh().call(context.Background(), func(ctx context.Context) error {
		return a.bridge.Mesh().frame(ctx, snap)
	})
	if a.store.MeshCursors()[bHost] != seq2 {
		t.Fatalf("replayed snapshot cursor = %d, want %d", a.store.MeshCursors()[bHost], seq2)
	}
	if !a.bridge.Mesh().PeerHasFeature(bHost, "daemon_room_fanout") {
		t.Fatal("expected PeerHasFeature true after snapshot replay following cursor failure")
	}
	if got := a.store.PeerHostFeatures(bHost); !reflect.DeepEqual(got, []string{"daemon_room_fanout"}) {
		t.Fatalf("persisted PeerHostFeatures = %v, want [daemon_room_fanout]", got)
	}
	dir, ok := a.store.MeshPeerDirectory(bHost)
	if !ok || len(dir.Entries) != 1 || dir.Entries[0].SessionLabel != "B-after-cap" {
		t.Fatalf("peer directory after replay = %+v (ok=%v)", dir, ok)
	}

	// Once seq2 committed, capSeen must have been consumed so a later snapshot
	// without host_capabilities still clears capabilities on downgrade.
	seq3 := seq2 + 1
	downgrade := sealTestMeshPayload(t, b, a, MeshPayload{Kind: "directory_snapshot", Entries: []SessionDirectoryEntry{}})
	downgrade.Seq = seq3
	_ = a.bridge.Mesh().call(context.Background(), func(ctx context.Context) error {
		return a.bridge.Mesh().frame(ctx, downgrade)
	})
	if a.store.MeshCursors()[bHost] != seq3 {
		t.Fatalf("downgrade snapshot cursor = %d, want %d", a.store.MeshCursors()[bHost], seq3)
	}
	if a.bridge.Mesh().PeerHasFeature(bHost, "daemon_room_fanout") || len(a.store.PeerHostFeatures(bHost)) != 0 {
		t.Fatalf("downgrade snapshot after committed replay did not clear features: mem=%v store=%v",
			a.bridge.Mesh().PeerHasFeature(bHost, "daemon_room_fanout"), a.store.PeerHostFeatures(bHost))
	}
}

func TestMeshEngineLiveReconnectSnapshotReplayAfterCursorFailure(t *testing.T) {
	a, b := newMeshEnginePair(t)
	aHost := a.store.HostIdentity().HostID
	bHost := b.store.HostIdentity().HostID
	wstestutil.Wait(t, "initial peer capability", func() (bool, string) {
		return a.bridge.Mesh().PeerHasFeature(bHost, "daemon_room_fanout"), fmt.Sprint(a.store.PeerFeatures())
	})
	quietMeshEngine(t, a)
	quietMeshEngine(t, b)

	// Clear persisted features on A so only the queued relay pair restores them.
	if err := a.bridge.Mesh().call(context.Background(), func(context.Context) error {
		e := a.bridge.Mesh()
		if err := a.store.ClearPeerFeatures(bHost); err != nil {
			return err
		}
		delete(e.capSeen, bHost)
		e.publishPeerFeatures()
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Append host_capabilities (N) and directory_snapshot (N+1) to the real relay.
	caps := sealTestMeshPayload(t, b, a, MeshPayload{Kind: "host_capabilities", Features: []string{"daemon_room_fanout"}})
	capEnv, _, err := a.relayStore.MeshAppend(aHost, bHost, caps.EnvelopeID, caps.Ciphertext, a.now())
	if err != nil {
		t.Fatal(err)
	}
	snap := sealTestMeshPayload(t, b, a, MeshPayload{
		Kind: "directory_snapshot",
		Entries: []SessionDirectoryEntry{{
			SessionReplyID: "session",
			SessionLabel:   "B-live-replay",
			BindingMode:    RemoteBound,
			DeliveryMode:   AutoWake,
			Status:         "active",
		}},
	})
	snapEnv, _, err := a.relayStore.MeshAppend(aHost, bHost, snap.EnvelopeID, snap.Ciphertext, a.now())
	if err != nil {
		t.Fatal(err)
	}

	// Fail cursor advance specifically for snapEnv.Seq so N commits, N+1 applies
	// its directory and fails cursor persistence, forcing ConnError + reconnect.
	installMeshCursorFault(t, a.store, bHost, snapEnv.Seq)
	if err := a.bridge.Mesh().call(context.Background(), func(context.Context) error {
		a.bridge.Mesh().nextRetry = time.Time{}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Frozen fixture clock keeps the engine in ConnError after the injected
	// cursor failure until the test clears the fault and schedules reconnect.
	wstestutil.Wait(t, "engine committed caps cursor and hit injected snapshot cursor failure", func() (bool, string) {
		cur := a.store.MeshCursors()[bHost]
		dir, ok := a.store.MeshPeerDirectory(bHost)
		st := a.bridge.Mesh().Status()
		hasLabel := ok && len(dir.Entries) == 1 && dir.Entries[0].SessionLabel == "B-live-replay"
		return cur == capEnv.Seq && hasLabel && st.ConnectionState == ConnError,
			fmt.Sprintf("cur=%d capSeq=%d snapSeq=%d hasLabel=%v state=%s", cur, capEnv.Seq, snapEnv.Seq, hasLabel, st.ConnectionState)
	})
	if !a.bridge.Mesh().PeerHasFeature(bHost, "daemon_room_fanout") {
		t.Fatal("features cleared before reconnect replay")
	}

	// Drop the fault and trigger immediate reconnect; relay replays only snapEnv.Seq.
	dropMeshCursorFault(t, a.store)
	if err := a.bridge.Mesh().call(context.Background(), func(context.Context) error {
		a.bridge.Mesh().nextRetry = time.Time{}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "reconnected engine replayed snapshot and committed cursor", func() (bool, string) {
		cur := a.store.MeshCursors()[bHost]
		st := a.bridge.Mesh().Status()
		return cur >= snapEnv.Seq && st.ConnectionState == ConnConnected,
			fmt.Sprintf("cur=%d snapSeq=%d state=%s", cur, snapEnv.Seq, st.ConnectionState)
	})
	if !a.bridge.Mesh().PeerHasFeature(bHost, "daemon_room_fanout") {
		t.Fatal("live reconnect snapshot replay cleared peer capabilities")
	}
	if got := a.store.PeerHostFeatures(bHost); !reflect.DeepEqual(got, []string{"daemon_room_fanout"}) {
		t.Fatalf("persisted PeerHostFeatures after live replay = %v, want [daemon_room_fanout]", got)
	}
}
