package wsremote

import (
	"encoding/json"
	"reflect"
	"sort"
	"testing"
)

func meshHosts(rows []MeshOutboxRow) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.PeerHostID)
	}
	sort.Strings(out)
	return out
}

func decodeSyncManifest(t *testing.T, r RoomSyncRow) RoomSyncManifestEnvelope {
	t.Helper()
	var env RoomSyncManifestEnvelope
	if err := json.Unmarshal(r.PayloadJSON, &env); err != nil {
		t.Fatal(err)
	}
	return env
}

func decodeSyncEvent(t *testing.T, r RoomSyncRow) RoomSyncEventEnvelope {
	t.Helper()
	var env RoomSyncEventEnvelope
	if err := json.Unmarshal(r.PayloadJSON, &env); err != nil {
		t.Fatal(err)
	}
	return env
}

func TestRoomManifestUpsertLWWAndReplication(t *testing.T) {
	f := newRoomStoreFixture(t)
	notified := 0
	f.notify = func() {
		notified++
		if _, err := f.s.PendingRoomSync("dev-b", 0); err != nil {
			t.Errorf("Notify held s.mu: %v", err)
		}
	}

	// Invalid manifest refused with zero side effects.
	bad := testRoomManifest("bad id", 1, "slot-a", RoomFanoutDaemon)
	code(t, f.s.UpsertRoomManifest("slot-a", bad), InvalidRequest)
	if len(meshRows(t, f.s)) != 0 || len(syncRows(t, f.s, "dev-b")) != 0 || notified != 0 {
		t.Fatal("invalid upsert wrote state")
	}

	// Initial upsert from slot-a: replicates to host_beta (not host_alpha), syncs to dev-b (not dev-a).
	m1 := testRoomManifest("room:lww", 1, "slot-a", RoomFanoutDaemon)
	if err := f.s.UpsertRoomManifest("slot-a", m1); err != nil {
		t.Fatal(err)
	}
	mRows := meshRows(t, f.s)
	if len(mRows) != 1 || mRows[0].Kind != "room_manifest" || mRows[0].PeerHostID != "host_beta" || mRows[0].Handle != "" || mRows[0].PeerSessionID != "" {
		t.Fatalf("mesh rows: %+v", mRows)
	}
	if p := meshPayload(t, mRows[0]); p.Kind != "room_manifest" || !reflect.DeepEqual(*p.Manifest, m1) {
		t.Fatalf("mesh payload: %+v", p)
	}
	if len(syncRows(t, f.s, "dev-a")) != 0 || len(syncRows(t, f.s, "dev-b")) != 1 || notified != 1 {
		t.Fatalf("sync dev-a=%d dev-b=%d notified=%d", len(syncRows(t, f.s, "dev-a")), len(syncRows(t, f.s, "dev-b")), notified)
	}
	if got := decodeSyncManifest(t, syncRows(t, f.s, "dev-b")[0]); !reflect.DeepEqual(got.Manifest, m1) {
		t.Fatalf("sync manifest: %+v", got)
	}

	// Seed runtime hop/reset state to confirm newer manifests preserve it.
	f.s.mu.Lock()
	st := f.s.rooms.manifests["room:lww"]
	st.HopCount = 7
	st.ResetEventID = "reset-keep"
	if err := f.s.roomWrite(&st, nil, nil, nil); err != nil {
		f.s.mu.Unlock()
		t.Fatal(err)
	}
	f.s.mu.Unlock()

	// Clear mesh outbox so we can observe exact old ∪ new replication.
	if _, err := f.s.DiscardMeshOutbox(""); err != nil {
		t.Fatal(err)
	}

	// Rev 2 replaces host_beta with host_gamma -> replicates to BOTH host_beta and host_gamma!
	m2 := testRoomManifest("room:lww", 2, "slot-z", RoomFanoutDaemon,
		RoomMember{HostID: "host_alpha", SessionReplyID: "alpha", Label: "Alpha"},
		RoomMember{HostID: "host_gamma", SessionReplyID: "gamma", Label: "Gamma"},
	)
	if err := f.s.UpsertRoomManifest("slot-b", m2); err != nil {
		t.Fatal(err)
	}
	if got := meshHosts(meshRows(t, f.s)); !reflect.DeepEqual(got, []string{"host_beta", "host_gamma"}) {
		t.Fatalf("old union new hosts: got %v", got)
	}
	f.s.mu.Lock()
	after := f.s.rooms.manifests["room:lww"]
	f.s.mu.Unlock()
	if after.HopCount != 7 || after.ResetEventID != "reset-keep" {
		t.Fatalf("runtime hop/reset lost on manifest update: %+v", after)
	}
	if len(syncRows(t, f.s, "dev-a")) != 1 || len(syncRows(t, f.s, "dev-b")) != 1 {
		t.Fatalf("rev2 sync dev-a=%d dev-b=%d", len(syncRows(t, f.s, "dev-a")), len(syncRows(t, f.s, "dev-b")))
	}

	// Lower candidate at same rev (lexicographic tie-break: slot-a < slot-z) is dropped and echoes current to fromSlot.
	if _, err := f.s.DiscardMeshOutbox(""); err != nil {
		t.Fatal(err)
	}
	m2Low := m2
	m2Low.UpdatedByDevice = "slot-a"
	m2Low.Title = "Stale Title"
	if err := f.s.UpsertRoomManifest("slot-a", m2Low); err != nil {
		t.Fatal(err)
	}
	if len(meshRows(t, f.s)) != 0 {
		t.Fatal("stale upsert replicated to mesh")
	}
	cur, _ := f.s.RoomManifest("room:lww")
	if cur.UpdatedByDevice != "slot-z" || cur.Title != "Team Room" {
		t.Fatalf("stale upsert overwrote manifest: %+v", cur)
	}
	devARows := syncRows(t, f.s, "dev-a")
	if len(devARows) != 2 || !reflect.DeepEqual(decodeSyncManifest(t, devARows[1]).Manifest, m2) {
		t.Fatalf("stale author echo missing: %+v", devARows)
	}

	// Equal candidate from a non-owner slot drops with zero echo and zero DB writes.
	beforeNotify := notified
	if err := f.s.UpsertRoomManifest("guest-slot", m2); err != nil {
		t.Fatal(err)
	}
	if notified != beforeNotify || len(meshRows(t, f.s)) != 0 {
		t.Fatal("non-owner equal candidate triggered notify/mesh")
	}

	// Switching fanout_mode back to pwa still stores, replicates to old ∪ new, and syncs.
	m3 := m2
	m3.ManifestRev = 3
	m3.FanoutMode = RoomFanoutPWA
	if err := f.s.UpsertRoomManifest("slot-a", m3); err != nil {
		t.Fatal(err)
	}
	cur, _ = f.s.RoomManifest("room:lww")
	if cur.FanoutMode != RoomFanoutPWA || len(meshRows(t, f.s)) != 1 || meshRows(t, f.s)[0].PeerHostID != "host_gamma" {
		t.Fatalf("pwa downgrade: %+v mesh=%+v", cur, meshRows(t, f.s))
	}
}

func TestAdmitRoomManifestAuthAndNoReplication(t *testing.T) {
	f := newRoomStoreFixture(t)
	notified := 0
	f.notify = func() { notified++ }

	m1 := testRoomManifest("room:mesh", 1, "slot-a", RoomFanoutDaemon)
	code(t, f.s.AdmitRoomManifest("bad host", m1), InvalidRequest)

	// Unauthorized host (not in stored or candidate) is ignored without error or side effects.
	if err := f.s.AdmitRoomManifest("host_gamma", m1); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.s.RoomManifest("room:mesh"); ok || len(meshRows(t, f.s)) != 0 || notified != 0 {
		t.Fatal("unauthorized host mutated room")
	}

	// Authorized host in candidate applies without mesh replication or sync broadcast.
	if err := f.s.AdmitRoomManifest("host_beta", m1); err != nil {
		t.Fatal(err)
	}
	if got, ok := f.s.RoomManifest("room:mesh"); !ok || !reflect.DeepEqual(got, m1) {
		t.Fatalf("admitted manifest: %+v %v", got, ok)
	}
	if len(meshRows(t, f.s)) != 0 || len(syncRows(t, f.s, "dev-a")) != 0 || len(syncRows(t, f.s, "dev-b")) != 0 || notified != 0 {
		t.Fatal("AdmitRoomManifest replicated or broadcast sync rows")
	}

	// Host present only in stored manifest (being removed by candidate) is still authorized.
	m2 := testRoomManifest("room:mesh", 2, "slot-b", RoomFanoutDaemon,
		RoomMember{HostID: "host_alpha", SessionReplyID: "alpha", Label: "Alpha"},
	)
	if err := f.s.AdmitRoomManifest("host_beta", m2); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.s.RoomManifest("room:mesh"); got.ManifestRev != 2 || len(got.Members) != 1 {
		t.Fatalf("removal manifest not admitted: %+v", got)
	}

	// Lower-or-equal candidate from authorized host echoes stored manifest ONLY to m.UpdatedByDevice if owner slot.
	m1Stale := testRoomManifest("room:mesh", 1, "slot-a", RoomFanoutDaemon,
		RoomMember{HostID: "host_alpha", SessionReplyID: "alpha", Label: "Alpha"},
		RoomMember{HostID: "host_gamma", SessionReplyID: "gamma", Label: "Gamma"},
	)
	if err := f.s.AdmitRoomManifest("host_gamma", m1Stale); err != nil {
		t.Fatal(err)
	}
	if len(syncRows(t, f.s, "dev-a")) != 1 || len(syncRows(t, f.s, "dev-b")) != 0 || notified != 1 {
		t.Fatalf("stale mesh echo dev-a=%d dev-b=%d notified=%d", len(syncRows(t, f.s, "dev-a")), len(syncRows(t, f.s, "dev-b")), notified)
	}
	if env := decodeSyncManifest(t, syncRows(t, f.s, "dev-a")[0]); env.Manifest.ManifestRev != 2 {
		t.Fatalf("echoed wrong manifest: %+v", env)
	}

	// Lower candidate authored by a non-owner device produces zero sync rows.
	m1Guest := m1Stale
	m1Guest.UpdatedByDevice = "non-owner-slot"
	if err := f.s.AdmitRoomManifest("host_gamma", m1Guest); err != nil {
		t.Fatal(err)
	}
	if notified != 1 || len(syncRows(t, f.s, "dev-a")) != 1 || len(syncRows(t, f.s, "dev-b")) != 0 {
		t.Fatal("non-owner stale candidate wrote sync rows")
	}
}

func openTestRoomBreaker(s *Store, convID string) {
	s.mu.Lock()
	d := s.roomLoop(convID)
	s.mu.Unlock()
	edge := MeshEdge{Src: MeshEndpoint{"host_alpha", "alpha"}, Dst: MeshEndpoint{"host_beta", "beta"}}
	for i := 0; i < meshLoopRepeatLimit; i++ {
		d.Record(edge, "repeat")
	}
}

func roomOpenBreakers(s *Store, convID string) int {
	s.mu.Lock()
	d := s.roomLoop(convID)
	s.mu.Unlock()
	return len(d.OpenBreakers())
}

func TestRoomControlsPauseResumeResetHops(t *testing.T) {
	f := newRoomStoreFixture(t)
	m1 := testRoomManifest("room:ctrl", 1, "slot-a", RoomFanoutDaemon)
	if err := f.s.UpsertRoomManifest("slot-a", m1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.DiscardMeshOutbox(""); err != nil {
		t.Fatal(err)
	}
	// Seed hop count and open breaker.
	f.s.mu.Lock()
	st := f.s.rooms.manifests["room:ctrl"]
	st.HopCount = 9
	if err := f.s.roomWrite(&st, nil, nil, nil); err != nil {
		f.s.mu.Unlock()
		t.Fatal(err)
	}
	f.s.mu.Unlock()
	openTestRoomBreaker(f.s, "room:ctrl")
	if roomOpenBreakers(f.s, "room:ctrl") != 1 {
		t.Fatal("breaker did not open")
	}

	// Invalid controls rejected.
	code(t, f.s.ApplyRoomControl("slot-a", RoomControl{ConvID: "room:ctrl", Action: "unknown", ControlID: "c0", Manifest: m1}), InvalidRequest)
	mBadPause := m1
	mBadPause.ManifestRev = 2
	mBadPause.Paused = false
	code(t, f.s.ApplyRoomControl("slot-a", RoomControl{ConvID: "room:ctrl", Action: "pause", ControlID: "c1", Manifest: mBadPause}), InvalidRequest)

	// Device pause: persists paused manifest, replicates room_control, echoes room_sync_manifest, keeps breaker & hops.
	m2 := m1
	m2.ManifestRev = 2
	m2.Paused = true
	if err := f.s.ApplyRoomControl("slot-a", RoomControl{ConvID: "room:ctrl", Action: "pause", ControlID: "c-pause", Manifest: m2}); err != nil {
		t.Fatal(err)
	}
	if cur, _ := f.s.RoomManifest("room:ctrl"); !cur.Paused || cur.ManifestRev != 2 {
		t.Fatalf("pause not stored: %+v", cur)
	}
	if roomOpenBreakers(f.s, "room:ctrl") != 1 {
		t.Fatal("pause unexpectedly reset loop breaker")
	}
	mRows := meshRows(t, f.s)
	if len(mRows) != 1 || mRows[0].Kind != "room_control" || meshPayload(t, mRows[0]).Control.Action != "pause" {
		t.Fatalf("pause mesh rows: %+v", mRows)
	}

	// Failed commit on resume must NOT reset the loop breaker.
	m3 := m2
	m3.ManifestRev = 3
	m3.Paused = false
	meshSQL(t, f.s, "CREATE TRIGGER fail_ctrl BEFORE INSERT ON remote_mesh_outbox BEGIN SELECT RAISE(ABORT,'transient'); END")
	if err := f.s.ApplyRoomControl("slot-a", RoomControl{ConvID: "room:ctrl", Action: "resume", ControlID: "c-resume", Manifest: m3}); err == nil {
		t.Fatal("expected resume failure")
	}
	if roomOpenBreakers(f.s, "room:ctrl") != 1 {
		t.Fatal("failed resume reset loop breaker")
	}
	meshSQL(t, f.s, "DROP TRIGGER fail_ctrl")

	// Successful device resume: persists unpaused manifest, replicates room_control, resets loop breaker.
	if _, err := f.s.DiscardMeshOutbox(""); err != nil {
		t.Fatal(err)
	}
	if err := f.s.ApplyRoomControl("slot-a", RoomControl{ConvID: "room:ctrl", Action: "resume", ControlID: "c-resume", Manifest: m3}); err != nil {
		t.Fatal(err)
	}
	if cur, _ := f.s.RoomManifest("room:ctrl"); cur.Paused || cur.ManifestRev != 3 || roomOpenBreakers(f.s, "room:ctrl") != 0 {
		t.Fatalf("resume failed: %+v breakers=%d", cur, roomOpenBreakers(f.s, "room:ctrl"))
	}

	// Device reset_hops with zero Manifest (wire omits manifest): resolves stored manifest, resets hops & breaker, replicates room_control.
	if _, err := f.s.DiscardMeshOutbox(""); err != nil {
		t.Fatal(err)
	}
	beforeSync := len(syncRows(t, f.s, "dev-a")) + len(syncRows(t, f.s, "dev-b"))
	openTestRoomBreaker(f.s, "room:ctrl")
	if err := f.s.ApplyRoomControl("slot-a", RoomControl{ConvID: "room:ctrl", Action: "reset_hops", ControlID: "c-reset-1"}); err != nil {
		t.Fatal(err)
	}
	f.s.mu.Lock()
	st = f.s.rooms.manifests["room:ctrl"]
	f.s.mu.Unlock()
	if st.HopCount != 0 || st.ResetEventID != "c-reset-1" || roomOpenBreakers(f.s, "room:ctrl") != 0 {
		t.Fatalf("reset_hops state: %+v breakers=%d", st, roomOpenBreakers(f.s, "room:ctrl"))
	}
	if len(syncRows(t, f.s, "dev-a"))+len(syncRows(t, f.s, "dev-b")) != beforeSync {
		t.Fatal("reset_hops emitted unexpected sync rows")
	}
	mRows = meshRows(t, f.s)
	if len(mRows) != 1 || mRows[0].Kind != "room_control" || meshPayload(t, mRows[0]).Control.Manifest.ManifestRev != 3 {
		t.Fatalf("reset_hops mesh replication: %+v", mRows)
	}

	// Duplicate reset_hops with same ControlID does not zero out subsequent hops.
	f.s.mu.Lock()
	st = f.s.rooms.manifests["room:ctrl"]
	st.HopCount = 4
	_ = f.s.roomWrite(&st, nil, nil, nil)
	f.s.mu.Unlock()
	if _, err := f.s.DiscardMeshOutbox(""); err != nil {
		t.Fatal(err)
	}
	if err := f.s.ApplyRoomControl("slot-a", RoomControl{ConvID: "room:ctrl", Action: "reset_hops", ControlID: "c-reset-1"}); err != nil {
		t.Fatal(err)
	}
	f.s.mu.Lock()
	st = f.s.rooms.manifests["room:ctrl"]
	f.s.mu.Unlock()
	if st.HopCount != 4 || len(meshRows(t, f.s)) != 0 {
		t.Fatalf("duplicate reset_hops had side effects: hop=%d mesh=%d", st.HopCount, len(meshRows(t, f.s)))
	}

	// reset_hops on unknown room is a clean no-op.
	if err := f.s.ApplyRoomControl("slot-a", RoomControl{ConvID: "room:missing", Action: "reset_hops", ControlID: "c-missing"}); err != nil {
		t.Fatal(err)
	}

	// Mesh AdmitRoomControl: unauthorized host ignored.
	m4 := m3
	m4.ManifestRev = 4
	m4.Paused = true
	if err := f.s.AdmitRoomControl("host_gamma", RoomControl{ConvID: "room:ctrl", Action: "pause", ControlID: "c-unauth", Manifest: m4}); err != nil {
		t.Fatal(err)
	}
	if cur, _ := f.s.RoomManifest("room:ctrl"); cur.ManifestRev != 3 {
		t.Fatal("unauthorized mesh control applied")
	}

	// Mesh AdmitRoomControl reset_hops with equal manifest: resets hops & breaker, no mesh re-replication, no spurious sync echo.
	openTestRoomBreaker(f.s, "room:ctrl")
	beforeSync = len(syncRows(t, f.s, "dev-a")) + len(syncRows(t, f.s, "dev-b"))
	if err := f.s.AdmitRoomControl("host_beta", RoomControl{ConvID: "room:ctrl", Action: "reset_hops", ControlID: "c-reset-mesh", Manifest: m3}); err != nil {
		t.Fatal(err)
	}
	f.s.mu.Lock()
	st = f.s.rooms.manifests["room:ctrl"]
	f.s.mu.Unlock()
	if st.HopCount != 0 || st.ResetEventID != "c-reset-mesh" || roomOpenBreakers(f.s, "room:ctrl") != 0 || len(meshRows(t, f.s)) != 0 {
		t.Fatalf("mesh reset_hops failed: %+v mesh=%d", st, len(meshRows(t, f.s)))
	}
	if len(syncRows(t, f.s, "dev-a"))+len(syncRows(t, f.s, "dev-b")) != beforeSync {
		t.Fatal("equal-manifest mesh reset_hops spuriously echoed sync manifest")
	}

	// Mesh AdmitRoomControl whose newer manifest removes srcHost: persists manifest, refuses control side-effect.
	f.s.mu.Lock()
	st = f.s.rooms.manifests["room:ctrl"]
	st.HopCount = 6
	_ = f.s.roomWrite(&st, nil, nil, nil)
	f.s.mu.Unlock()
	mRemoved := testRoomManifest("room:ctrl", 5, "slot-a", RoomFanoutDaemon,
		RoomMember{HostID: "host_alpha", SessionReplyID: "alpha", Label: "Alpha"},
	)
	if err := f.s.AdmitRoomControl("host_beta", RoomControl{ConvID: "room:ctrl", Action: "reset_hops", ControlID: "c-removed", Manifest: mRemoved}); err != nil {
		t.Fatal(err)
	}
	f.s.mu.Lock()
	st = f.s.rooms.manifests["room:ctrl"]
	f.s.mu.Unlock()
	if st.Manifest.ManifestRev != 5 || st.HopCount != 6 || st.ResetEventID == "c-removed" {
		t.Fatalf("removed host control authorization failed: %+v", st)
	}
}

func TestRoomHumanMessageDedupeAndSync(t *testing.T) {
	f := newRoomStoreFixture(t)
	notified := 0
	f.notify = func() {
		notified++
		if _, err := f.s.PendingRoomSync("dev-b", 0); err != nil {
			t.Errorf("Notify held s.mu: %v", err)
		}
	}

	// Validation of used envelope fields.
	code(t, f.s.RoomHumanMessage("slot-a", MessageEnvelope{EventID: "bad id", ConvID: "room:h", Sender: "Me", Text: "hi"}), InvalidRequest)
	code(t, f.s.RoomHumanMessage("slot-a", MessageEnvelope{EventID: "ev-1", ConvID: "bad id", Sender: "Me", Text: "hi"}), InvalidRequest)
	code(t, f.s.RoomHumanMessage("slot-a", MessageEnvelope{EventID: "ev-1", ConvID: "room:h", Sender: string([]byte{255}), Text: "hi"}), InvalidRequest)
	code(t, f.s.RoomHumanMessage("slot-a", MessageEnvelope{EventID: "ev-1", ConvID: "room:h", Sender: "Me", Text: string([]byte{255})}), InvalidRequest)
	code(t, f.s.RoomHumanMessage("slot-a", MessageEnvelope{EventID: "ev-1", ConvID: "room:h", ConvKind: DirectMessage, Sender: "Me", Text: "hi"}), InvalidRequest)

	// No-op for unknown room or pwa-mode room.
	if err := f.s.RoomHumanMessage("slot-a", MessageEnvelope{EventID: "ev-none", ConvID: "room:missing", Sender: "Me", Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.UpsertRoomManifest("slot-a", testRoomManifest("room:pwa", 1, "slot-a", RoomFanoutPWA)); err != nil {
		t.Fatal(err)
	}
	for _, r := range syncRows(t, f.s, "dev-b") {
		_ = f.s.RoomSyncAccepted(r.Seq)
	}
	notified = 0
	if err := f.s.RoomHumanMessage("slot-a", MessageEnvelope{EventID: "ev-pwa", ConvID: "room:pwa", Sender: "Me", Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	if len(syncRows(t, f.s, "dev-b")) != 0 || notified != 0 {
		t.Fatal("pwa room emitted human sync")
	}

	// Daemon room: first human message resets hop_count/reset_event_id + loop breaker, records event, echoes to other owner slots only.
	if err := f.s.UpsertRoomManifest("slot-a", testRoomManifest("room:h", 2, "slot-a", RoomFanoutDaemon)); err != nil {
		t.Fatal(err)
	}
	for _, r := range syncRows(t, f.s, "dev-b") {
		_ = f.s.RoomSyncAccepted(r.Seq)
	}
	if _, err := f.s.DiscardMeshOutbox(""); err != nil {
		t.Fatal(err)
	}
	f.s.mu.Lock()
	st := f.s.rooms.manifests["room:h"]
	st.HopCount = 11
	_ = f.s.roomWrite(&st, nil, nil, nil)
	f.s.mu.Unlock()
	openTestRoomBreaker(f.s, "room:h")
	notified = 0

	msg := MessageEnvelope{EventID: "human-ev-1", ConvID: "room:h", ConvKind: Group, Sender: "Alice", Text: "next question"}
	if err := f.s.RoomHumanMessage("slot-a", msg); err != nil {
		t.Fatal(err)
	}
	f.s.mu.Lock()
	st = f.s.rooms.manifests["room:h"]
	ev, logged := f.s.rooms.events["human-ev-1"]
	f.s.mu.Unlock()
	if st.HopCount != 0 || st.ResetEventID != "human-ev-1" || roomOpenBreakers(f.s, "room:h") != 0 {
		t.Fatalf("human reset failed: %+v breakers=%d", st, roomOpenBreakers(f.s, "room:h"))
	}
	if !logged || ev.Role != "human" || ev.Status != "human" || ev.Hop != 0 {
		t.Fatalf("human event row: %+v %v", ev, logged)
	}
	if len(meshRows(t, f.s)) != 0 || len(syncRows(t, f.s, "dev-a")) != 0 || notified != 1 {
		t.Fatalf("mesh=%d dev-a=%d notified=%d", len(meshRows(t, f.s)), len(syncRows(t, f.s, "dev-a")), notified)
	}
	devBRows := syncRows(t, f.s, "dev-b")
	if len(devBRows) != 1 || devBRows[0].Kind != "room_sync_event" || devBRows[0].EventID != NormalizeWireEnvelopeID("room-sync:human-ev-1") {
		t.Fatalf("human sync row: %+v", devBRows)
	}
	env := decodeSyncEvent(t, devBRows[0])
	if !env.DisplayOnly || env.Role != "human" || env.OriginEventID != "human-ev-1" || env.SessionReplyID != "" ||
		env.SenderLabel != "Alice" || env.Text != "next question" || env.Hop != 0 || env.ManifestRev != 2 || env.OriginHostID != "host_alpha" {
		t.Fatalf("human sync envelope: %+v", env)
	}

	// Duplicate human message (second local session or replay after restart) is deduped.
	f.s.mu.Lock()
	st = f.s.rooms.manifests["room:h"]
	st.HopCount = 3
	_ = f.s.roomWrite(&st, nil, nil, nil)
	f.s.mu.Unlock()
	if err := f.s.RoomHumanMessage("slot-a", msg); err != nil {
		t.Fatal(err)
	}
	f.reopen(t)
	if err := f.s.RoomHumanMessage("slot-a", msg); err != nil {
		t.Fatal(err)
	}
	f.s.mu.Lock()
	st = f.s.rooms.manifests["room:h"]
	f.s.mu.Unlock()
	if st.HopCount != 3 || len(syncRows(t, f.s, "dev-b")) != 1 || notified != 1 {
		t.Fatalf("duplicate human message had side effects: hop=%d sync=%d notified=%d", st.HopCount, len(syncRows(t, f.s, "dev-b")), notified)
	}
}
