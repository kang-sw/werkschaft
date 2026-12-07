package wsremote

import (
	"context"
	"testing"
)

func TestRoomOriginCommitFailureDoesNotPublishOrObserve(t *testing.T) {
	f := newMeshFixture(t, AutoWake)
	s := f.s
	s.SetRoomContext(RoomContext{HostID: "host-local",
		OwnerSlots:     func() []RoomOwnerSlot { return []RoomOwnerSlot{{DeviceID: "owner-one", SlotID: "slot-one"}} },
		PeerHasFeature: func(string, string) bool { return true }})
	manifest := RoomManifest{ConvID: "atomic-room", ManifestRev: 1, UpdatedByDevice: "slot-one",
		Title: "Atomic", FanoutMode: RoomFanoutDaemon, HopBudget: 0,
		Members: []RoomMember{{HostID: "host-local", SessionReplyID: "local", Label: "Local"},
			{HostID: "host-peer", SessionReplyID: "remote", Label: "Remote"}}}
	if err := s.UpsertRoomManifest("slot-one", manifest); err != nil {
		t.Fatal(err)
	}
	for _, row := range meshRows(t, s) {
		if err := s.MeshAccepted(row.Seq); err != nil {
			t.Fatal(err)
		}
	}
	handle := admit(t, s, InboundRequest{ClientID: RoomClientID, ConvID: manifest.ConvID,
		EventID: "seed", SessionReplyID: "local", ConvKind: Group, Content: "seed"}).Handle
	ctx := context.Background()
	if _, err := s.conn.ExecContext(ctx, "CREATE TRIGGER fail_room_sync BEFORE INSERT ON remote_room_sync_outbox BEGIN SELECT RAISE(FAIL,'injected room sync failure'); END"); err != nil {
		t.Fatal(err)
	}
	// Three rolled-back logical sends must not consume the repeat breaker budget.
	for i := 0; i < 3; i++ {
		if err := s.SendReply("local", handle, "same text"); err == nil {
			t.Fatal("injected transaction failure was hidden")
		}
		if got := s.rooms.manifests[manifest.ConvID].HopCount; got != 0 {
			t.Fatalf("uncommitted hop published: %d", got)
		}
		if len(s.rooms.events) != 0 || len(s.rooms.sync) != 0 || len(meshRows(t, s)) != 0 {
			t.Fatal("uncommitted event/outbox published")
		}
		for _, table := range []string{"remote_room_events", "remote_room_sync_outbox", "remote_mesh_outbox"} {
			var n int
			if err := s.conn.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n != 0 {
				t.Fatalf("%s retained %d rolled-back rows", table, n)
			}
		}
	}
	if _, err := s.conn.ExecContext(ctx, "DROP TRIGGER fail_room_sync"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := s.SendReply("local", handle, "same text"); err != nil {
			t.Fatal(err)
		}
	}
	if got := s.rooms.manifests[manifest.ConvID].HopCount; got != 2 {
		t.Fatalf("failed commits counted toward loop guard: hop %d", got)
	}
	if err := s.SendReply("local", handle, "same text"); err != nil {
		t.Fatal(err)
	}
	if got := s.rooms.manifests[manifest.ConvID].HopCount; got != 2 {
		t.Fatalf("would-trip send advanced hop: %d", got)
	}
	rows, err := s.PendingRoomSync("owner-one", 0)
	if err != nil || len(rows) != 3 {
		t.Fatalf("sync rows=%d err=%v", len(rows), err)
	}
	var stopped bool
	for _, event := range s.rooms.events {
		stopped = stopped || event.StopReason == RoomStopLoopBreaker
	}
	if !stopped {
		t.Fatal("third committed observation did not open room breaker")
	}
	if f.gate.records != 0 {
		t.Fatal("room guard polluted the direct mesh loop detector")
	}
}
