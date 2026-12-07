package wsremote

import (
	"strings"
	"testing"
)

func TestRoomResetOrderReconcilesLegacyRoomWriter(t *testing.T) {
	f := newRoomStoreFixture(t)
	m := testRoomManifest("room:upgrade-order", 1, "slot-a", RoomFanoutDaemon)
	if err := f.s.UpsertRoomManifest("slot-a", m); err != nil {
		t.Fatal(err)
	}
	f.s.mu.Lock()
	st := f.s.rooms.manifests[m.ConvID]
	st.ResetSeq, st.ResetEventID, st.PrevResetEventID = 7, "z", "y"
	err := f.s.roomWrite(&st, nil, nil, nil)
	f.s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	// This is the room-capable old writer's existing column; it does not know
	// the additive reset-order table and leaves that table intact.
	meshSQL(t, f.s, "UPDATE remote_room_manifests SET reset_event_id='a',hop_count=0 WHERE conv_id='room:upgrade-order'")
	f.reopen(t)
	f.s.mu.Lock()
	st = f.s.rooms.manifests[m.ConvID]
	rows, err := f.s.roomEventSync(st, RoomSyncEventEnvelope{
		OriginEventID: "upgrade-stop", Role: "agent", SessionReplyID: "alpha",
		SenderLabel: "Alpha", Text: "stop", Hop: 13, ForwardingStopped: true, StopReason: RoomStopHopLimit,
	}, "")
	f.s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if st.ResetSeq != 8 || st.ResetEventID != "a" || st.PrevResetEventID != "z" {
		t.Fatalf("legacy reset was not reconciled: %+v", st)
	}
	if len(rows) == 0 || !strings.Contains(string(rows[0].PayloadJSON), ":hop-reset:WzgsImEiLCJ6Il0") {
		t.Fatalf("missing causal upgrade metadata: %+v", rows)
	}
	f.s.mu.Lock()
	err = f.s.roomWrite(&st, nil, nil, nil)
	f.s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	f.reopen(t)
	f.s.mu.Lock()
	st = f.s.rooms.manifests[m.ConvID]
	f.s.mu.Unlock()
	if st.ResetSeq != 8 || st.PrevResetEventID != "z" {
		t.Fatalf("reconciliation repeated or predecessor lost: %+v", st)
	}
}

func TestRoomResetOrderMigratesSequenceOnlyDevelopmentTable(t *testing.T) {
	f := newRoomStoreFixture(t)
	m := testRoomManifest("room:dev-order", 1, "slot-a", RoomFanoutDaemon)
	if err := f.s.UpsertRoomManifest("slot-a", m); err != nil {
		t.Fatal(err)
	}
	meshSQL(t, f.s, "DROP TABLE remote_room_reset_order")
	meshSQL(t, f.s, "CREATE TABLE remote_room_reset_order(conv_id TEXT PRIMARY KEY,reset_seq INTEGER NOT NULL)")
	meshSQL(t, f.s, "INSERT INTO remote_room_reset_order VALUES('room:dev-order',7)")
	meshSQL(t, f.s, "UPDATE remote_room_manifests SET reset_event_id='a' WHERE conv_id='room:dev-order'")
	f.reopen(t)
	f.s.mu.Lock()
	st := f.s.rooms.manifests[m.ConvID]
	err := f.s.roomWrite(&st, nil, nil, nil)
	f.s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if st.ResetSeq != 8 || st.ResetEventID != "a" {
		t.Fatalf("development migration: %+v", st)
	}
	f.reopen(t)
	f.s.mu.Lock()
	st = f.s.rooms.manifests[m.ConvID]
	f.s.mu.Unlock()
	if st.ResetSeq != 8 {
		t.Fatalf("migration did not persist: %+v", st)
	}
}

func TestRoomHumanResetRecordsCausalPredecessor(t *testing.T) {
	f := newRoomStoreFixture(t)
	m := testRoomManifest("room:lagging-order", 1, "slot-a", RoomFanoutDaemon)
	if err := f.s.UpsertRoomManifest("slot-a", m); err != nil {
		t.Fatal(err)
	}
	f.s.mu.Lock()
	st := f.s.rooms.manifests[m.ConvID]
	st.ResetSeq, st.ResetEventID = 2, "X"
	err := f.s.roomWrite(&st, nil, nil, nil)
	f.s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := f.s.RoomHumanMessage("slot-a", MessageEnvelope{
		EventID: "Y", ConvID: m.ConvID, ConvKind: Group, Sender: "Human", Text: "continue",
	}); err != nil {
		t.Fatal(err)
	}
	f.s.mu.Lock()
	st = f.s.rooms.manifests[m.ConvID]
	f.s.mu.Unlock()
	if st.ResetSeq != 3 || st.ResetEventID != "Y" || st.PrevResetEventID != "X" {
		t.Fatalf("missing causal predecessor: %+v", st)
	}
	rows := syncRows(t, f.s, "dev-b")
	if len(rows) == 0 || !strings.Contains(string(rows[len(rows)-1].PayloadJSON), ":hop-reset:WzMsIlkiLCJYIl0") {
		t.Fatalf("missing human successor metadata: %+v", rows)
	}
}
