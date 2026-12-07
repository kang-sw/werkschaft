package wsremote

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wssqlite"
)

type roomStoreFixture struct {
	s      *Store
	dir    string
	opts   Options
	m      *mailboxFixture
	now    time.Time
	hostID string
	slots  []RoomOwnerSlot
	labels map[string]string
	notify func()
}

func newRoomStoreFixture(t *testing.T) *roomStoreFixture {
	t.Helper()
	f := &roomStoreFixture{
		dir:    t.TempDir(),
		m:      newMailbox(),
		now:    testTime,
		hostID: "host_alpha",
		slots: []RoomOwnerSlot{
			{DeviceID: "dev-a", SlotID: "slot-a"},
			{DeviceID: "dev-b", SlotID: "slot-b"},
		},
		labels: map[string]string{
			"host_alpha": "Alpha Host",
			"host_beta":  "Beta Host",
			"host_gamma": "Gamma Host",
		},
	}
	f.opts = options(f.m)
	f.opts.Now = func() time.Time { return f.now }
	f.s = openTest(t, f.dir, f.opts)
	f.configure()
	return f
}

func (f *roomStoreFixture) configure() {
	f.s.SetRoomContext(RoomContext{
		HostID:     f.hostID,
		OwnerSlots: func() []RoomOwnerSlot { return append([]RoomOwnerSlot(nil), f.slots...) },
		HostLabel:  func(host string) string { return f.labels[host] },
		Notify: func() {
			if f.notify != nil {
				f.notify()
			}
		},
	})
}

func (f *roomStoreFixture) reopen(t *testing.T) {
	t.Helper()
	if err := f.s.Close(); err != nil {
		t.Fatal(err)
	}
	f.s = openTest(t, f.dir, f.opts)
	f.configure()
}

func testRoomManifest(convID string, rev int64, by string, mode string, members ...RoomMember) RoomManifest {
	if len(members) == 0 {
		members = []RoomMember{
			{HostID: "host_alpha", SessionReplyID: "alpha", Label: "Alpha"},
			{HostID: "host_beta", SessionReplyID: "beta", Label: "Beta"},
		}
	}
	return RoomManifest{
		ConvID:          convID,
		ManifestRev:     rev,
		UpdatedByDevice: by,
		Title:           "Team Room",
		FanoutMode:      mode,
		Members:         members,
		HopBudget:       12,
	}
}

func syncRows(t *testing.T, s *Store, deviceID string) []RoomSyncRow {
	t.Helper()
	rows, err := s.PendingRoomSync(deviceID, 0)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestRoomStoreRestoreAndLegacyT0(t *testing.T) {
	f := newRoomStoreFixture(t)
	m := testRoomManifest("room:one", 3, "slot-a", RoomFanoutDaemon)
	if err := f.s.UpsertRoomManifest("slot-a", m); err != nil {
		t.Fatal(err)
	}
	// Seed hop/reset state and both pending and completed room events.
	pendingReq := InboundRequest{
		ClientID: RoomClientID, ConvID: "room:one", EventID: "ev-pending",
		SessionReplyID: "alpha", ConvKind: Group, RoomTitle: "Team Room",
		Sender: "Beta Host / Beta", Members: "Alpha, Beta", Content: "hi",
	}
	f.s.mu.Lock()
	st := f.s.rooms.manifests["room:one"]
	st.HopCount = 5
	st.ResetEventID = "reset-1"
	st.ResetSeq = 7
	evPending := roomEventRow{
		OriginEventID: "ev-pending", ConvID: "room:one", OriginHostID: "host_beta",
		OriginSession: "beta", Role: "agent", Hop: 5, Status: "delivered",
		Pending: []InboundRequest{pendingReq}, CreatedAt: f.now,
	}
	evDone := roomEventRow{
		OriginEventID: "ev-done", ConvID: "room:one", OriginHostID: "host_alpha",
		OriginSession: "alpha", Role: "agent", Hop: 4, Status: "fanned_out",
		StopReason: RoomStopPeerUnsupported, CreatedAt: f.now,
	}
	if err := f.s.roomWrite(&st, &evPending, nil, nil); err != nil {
		f.s.mu.Unlock()
		t.Fatal(err)
	}
	if err := f.s.roomWrite(nil, &evDone, nil, nil); err != nil {
		f.s.mu.Unlock()
		t.Fatal(err)
	}
	f.s.mu.Unlock()

	// Verify defensive copies on read.
	gotM, ok := f.s.RoomManifest("room:one")
	if !ok || !reflect.DeepEqual(gotM, m) {
		t.Fatalf("manifest mismatch: %+v %v", gotM, ok)
	}
	gotM.Members[0].Label = "mutated"
	checkM, _ := f.s.RoomManifest("room:one")
	if checkM.Members[0].Label != "Alpha" {
		t.Fatal("RoomManifest leaked internal slice")
	}
	rows := syncRows(t, f.s, "dev-b")
	if len(rows) != 1 {
		t.Fatalf("want 1 sync row, got %d", len(rows))
	}
	rows[0].PayloadJSON[0] = 'x'
	if syncRows(t, f.s, "dev-b")[0].PayloadJSON[0] == 'x' {
		t.Fatal("PendingRoomSync leaked PayloadJSON")
	}

	// Verify reopen restores manifests, hop/reset state, pending/completed events, and sync outbox.
	f.reopen(t)
	f.s.mu.Lock()
	restoredState := f.s.rooms.manifests["room:one"]
	restoredPending := f.s.rooms.events["ev-pending"]
	restoredDone := f.s.rooms.events["ev-done"]
	f.s.mu.Unlock()
	if !reflect.DeepEqual(restoredState.Manifest, m) || restoredState.HopCount != 5 || restoredState.ResetEventID != "reset-1" || restoredState.ResetSeq != 7 {
		t.Fatalf("restored state: %+v", restoredState)
	}
	if !reflect.DeepEqual(restoredPending.Pending, []InboundRequest{pendingReq}) || len(restoredDone.Pending) != 0 || restoredDone.StopReason != RoomStopPeerUnsupported {
		t.Fatalf("restored events: %+v / %+v", restoredPending, restoredDone)
	}
	if len(syncRows(t, f.s, "dev-b")) != 1 {
		t.Fatal("sync outbox not restored")
	}

	// Verify legacy pre-room reader/writer (T0) leaves all room tables intact and user_version == 1.
	bind(t, f.s, "local", RemoteBound)
	browser := admit(t, f.s, request("local", "browser-conv", "browser-ev"))
	tables := []string{"remote_room_manifests", "remote_room_events", "remote_room_sync_outbox", "remote_room_reset_order"}
	before := meshDowngradeRows(t, f.s.conn, tables...)
	if err := f.s.Close(); err != nil {
		t.Fatal(err)
	}
	oldDB, err := sql.Open("sqlite", wssqlite.FileURI(filepath.Join(f.dir, DBName)))
	if err != nil {
		t.Fatal(err)
	}
	defer oldDB.Close()
	conn, err := oldDB.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var version int
	if err := conn.QueryRowContext(context.Background(), "PRAGMA user_version").Scan(&version); err != nil || version != 1 {
		t.Fatalf("user_version=%d err=%v", version, err)
	}
	legacy := &Store{
		conn: conn, opts: f.opts,
		bindings: map[string]BindingRecord{}, peers: map[string]PeerRecord{},
		active: map[string]string{}, admissions: map[string]admission{},
		correlation: map[string]string{}, pending: map[int64]OutboxRow{},
	}
	if err := legacy.restore(); err != nil {
		t.Fatal(err)
	}
	if err := legacy.SendReply("local", browser.Handle, "legacy reply"); err != nil {
		t.Fatal(err)
	}
	if got := meshDowngradeRows(t, conn, tables...); !reflect.DeepEqual(before, got) {
		t.Fatal("legacy reader/writer mutated room tables")
	}
	_ = conn.Close()
	_ = oldDB.Close()

	f.s = openTest(t, f.dir, f.opts)
	f.configure()
	if got := meshDowngradeRows(t, f.s.conn, tables...); !reflect.DeepEqual(before, got) {
		t.Fatal("room tables drifted after re-upgrade")
	}
}

func TestRoomWriteAtomicityAndRollback(t *testing.T) {
	f := newRoomStoreFixture(t)
	sig := f.s.SubscribeRoomSync()
	notified := 0
	f.notify = func() {
		notified++
		// Reentering Store proves Notify runs strictly after s.mu unlocks.
		if _, err := f.s.PendingRoomSync("dev-b", 0); err != nil {
			t.Errorf("reenter Store in Notify: %v", err)
		}
	}
	meshSQL(t, f.s, "CREATE TRIGGER fail_room_sync BEFORE INSERT ON remote_room_sync_outbox BEGIN SELECT RAISE(ABORT,'transient sync failure'); END")
	m := testRoomManifest("room:atomic", 1, "slot-a", RoomFanoutDaemon)
	if err := f.s.UpsertRoomManifest("slot-a", m); err == nil {
		t.Fatal("expected rollback error")
	}
	if _, ok := f.s.RoomManifest("room:atomic"); ok {
		t.Fatal("rolled-back manifest published to RAM")
	}
	if len(meshRows(t, f.s)) != 0 || len(syncRows(t, f.s, "dev-b")) != 0 || notified != 0 {
		t.Fatalf("rollback leaked side effects: mesh=%d sync=%d notified=%d", len(meshRows(t, f.s)), len(syncRows(t, f.s, "dev-b")), notified)
	}
	select {
	case <-sig:
		t.Fatal("rolled-back write signaled sync channel")
	default:
	}

	meshSQL(t, f.s, "DROP TRIGGER fail_room_sync")
	if err := f.s.UpsertRoomManifest("slot-a", m); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.s.RoomManifest("room:atomic"); !ok || len(meshRows(t, f.s)) != 1 || len(syncRows(t, f.s, "dev-b")) != 1 || notified != 1 {
		t.Fatalf("retry did not publish atomically: mesh=%d sync=%d notified=%d", len(meshRows(t, f.s)), len(syncRows(t, f.s, "dev-b")), notified)
	}
	select {
	case <-sig:
	default:
		t.Fatal("committed write did not signal sync channel")
	}

	// Duplicate (device_id, event_id) is ignored cleanly without corrupting RAM.
	dupRow := syncRows(t, f.s, "dev-b")[0]
	f.s.mu.Lock()
	err := f.s.roomWrite(nil, nil, nil, []RoomSyncRow{dupRow})
	f.s.mu.Unlock()
	if err != nil {
		t.Fatalf("duplicate sync row failed: %v", err)
	}
	if len(syncRows(t, f.s, "dev-b")) != 1 {
		t.Fatal("duplicate sync row inserted twice")
	}
}

func TestRoomSyncOutboxQueueAndPrune(t *testing.T) {
	f := newRoomStoreFixture(t)
	daemonLocal := testRoomManifest("room:daemon-local", 1, "slot-a", RoomFanoutDaemon)
	pwaLocal := testRoomManifest("room:pwa-local", 1, "slot-a", RoomFanoutPWA)
	daemonRemoteOnly := testRoomManifest("room:daemon-remote", 1, "slot-a", RoomFanoutDaemon,
		RoomMember{HostID: "host_beta", SessionReplyID: "beta", Label: "Beta"},
		RoomMember{HostID: "host_gamma", SessionReplyID: "gamma", Label: "Gamma"},
	)
	for _, m := range []RoomManifest{daemonLocal, pwaLocal, daemonRemoteOnly} {
		if err := f.s.UpsertRoomManifest("slot-a", m); err != nil {
			t.Fatal(err)
		}
	}
	// Clear initial sync rows for dev-b so we isolate QueueRoomManifestsForSlot.
	for _, r := range syncRows(t, f.s, "dev-b") {
		if err := f.s.RoomSyncAccepted(r.Seq); err != nil {
			t.Fatal(err)
		}
		// Accepted is idempotent.
		if err := f.s.RoomSyncAccepted(r.Seq); err != nil {
			t.Fatal(err)
		}
	}
	if len(syncRows(t, f.s, "dev-b")) != 0 {
		t.Fatal("accepted rows remained")
	}

	// Validation: empty device/slot rejected.
	code(t, f.s.QueueRoomManifestsForSlot(RoomOwnerSlot{}), InvalidRequest)

	// Non-owner or mismatched DeviceID/SlotID queues nothing.
	if err := f.s.QueueRoomManifestsForSlot(RoomOwnerSlot{DeviceID: "guest-dev", SlotID: "guest-slot"}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.QueueRoomManifestsForSlot(RoomOwnerSlot{DeviceID: "dev-b", SlotID: "slot-a"}); err != nil {
		t.Fatal(err)
	}
	if len(syncRows(t, f.s, "guest-dev")) != 0 || len(syncRows(t, f.s, "dev-b")) != 0 {
		t.Fatal("non-owner or mismatched slot received manifests")
	}

	// Absent RoomContext (nil OwnerSlots) queues nothing even if MeshContext has HostID.
	f.s.SetMeshContext(MeshContext{HostID: f.hostID})
	f.s.SetRoomContext(RoomContext{})
	if err := f.s.QueueRoomManifestsForSlot(RoomOwnerSlot{DeviceID: "dev-b", SlotID: "slot-b"}); err != nil {
		t.Fatal(err)
	}
	if len(syncRows(t, f.s, "dev-b")) != 0 {
		t.Fatal("absent RoomContext still queued manifests")
	}
	f.configure()

	// Valid owner slot receives ONLY daemon-mode rooms containing this host.
	notified := 0
	f.notify = func() { notified++ }
	if err := f.s.QueueRoomManifestsForSlot(RoomOwnerSlot{DeviceID: "dev-b", SlotID: "slot-b"}); err != nil {
		t.Fatal(err)
	}
	rows := syncRows(t, f.s, "dev-b")
	if len(rows) != 1 || rows[0].ConvID != "room:daemon-local" || rows[0].Kind != "room_sync_manifest" || notified != 1 {
		t.Fatalf("queued rows=%+v notified=%d", rows, notified)
	}
	var env RoomSyncManifestEnvelope
	if err := json.Unmarshal(rows[0].PayloadJSON, &env); err != nil || env.Type != "room_sync_manifest" || env.V != 1 || env.Manifest.ConvID != "room:daemon-local" {
		t.Fatalf("sync manifest envelope: %+v %v", env, err)
	}

	// Queue another manifest so limit and SubscribeRoomSync non-empty signal are exercised.
	daemon2 := testRoomManifest("room:daemon-local-2", 1, "slot-a", RoomFanoutDaemon)
	if err := f.s.UpsertRoomManifest("slot-a", daemon2); err != nil {
		t.Fatal(err)
	}
	limited, err := f.s.PendingRoomSync("dev-b", 1)
	if err != nil || len(limited) != 1 {
		t.Fatalf("limit: %+v %v", limited, err)
	}
	select {
	case <-f.s.SubscribeRoomSync():
	default:
		t.Fatal("SubscribeRoomSync did not pre-signal non-empty outbox")
	}

	// PruneRoomSync removes unpaired devices and >7d rows, keeping live fresh rows.
	if err := f.s.UpsertRoomManifest("slot-b", testRoomManifest("room:daemon-local", 2, "slot-b", RoomFanoutDaemon)); err != nil {
		t.Fatal(err)
	}
	// dev-a now has 1 fresh row, dev-b has 2 rows; advance 8 days and add 1 fresh row for dev-b.
	f.now = f.now.Add(8 * 24 * time.Hour)
	if err := f.s.UpsertRoomManifest("slot-a", testRoomManifest("room:daemon-local", 3, "slot-a", RoomFanoutDaemon)); err != nil {
		t.Fatal(err)
	}
	// Keep only dev-b live -> dev-a (unpaired) + dev-b's 2 old rows should prune, leaving dev-b's 1 fresh row.
	if err := f.s.PruneRoomSync(map[string]bool{"dev-b": true}); err != nil {
		t.Fatal(err)
	}
	if len(syncRows(t, f.s, "dev-a")) != 0 || len(syncRows(t, f.s, "dev-b")) != 1 {
		t.Fatalf("after prune dev-a=%d dev-b=%d", len(syncRows(t, f.s, "dev-a")), len(syncRows(t, f.s, "dev-b")))
	}
	f.reopen(t)
	if len(syncRows(t, f.s, "dev-a")) != 0 || len(syncRows(t, f.s, "dev-b")) != 1 {
		t.Fatal("prune did not persist across reopen")
	}
}

func TestRoomRetentionAndMaintenance(t *testing.T) {
	f := newRoomStoreFixture(t)
	if err := f.s.UpsertRoomManifest("slot-a", testRoomManifest("room:ret", 1, "slot-a", RoomFanoutDaemon)); err != nil {
		t.Fatal(err)
	}
	f.s.mu.Lock()
	doneEv := roomEventRow{
		OriginEventID: "ev-old-done", ConvID: "room:ret", OriginHostID: "host_alpha",
		Role: "agent", Hop: 1, Status: "fanned_out", CreatedAt: f.now,
	}
	pendingEv := roomEventRow{
		OriginEventID: "ev-old-pending", ConvID: "room:ret", OriginHostID: "host_beta",
		Role: "agent", Hop: 1, Status: "delivered",
		Pending:   []InboundRequest{{ClientID: RoomClientID, ConvID: "room:ret", EventID: "ev-old-pending", SessionReplyID: "alpha", ConvKind: Group}},
		CreatedAt: f.now,
	}
	if err := f.s.roomWrite(nil, &doneEv, nil, nil); err != nil {
		f.s.mu.Unlock()
		t.Fatal(err)
	}
	if err := f.s.roomWrite(nil, &pendingEv, nil, nil); err != nil {
		f.s.mu.Unlock()
		t.Fatal(err)
	}
	f.s.mu.Unlock()

	// Advance past 7 days: reopen triggers startup maintenance.
	f.now = f.now.Add(7*24*time.Hour + time.Nanosecond)
	f.reopen(t)
	f.s.mu.Lock()
	_, doneStillThere := f.s.rooms.events["ev-old-done"]
	_, pendingStillThere := f.s.rooms.events["ev-old-pending"]
	syncRemaining := len(f.s.rooms.sync)
	f.s.mu.Unlock()
	if doneStillThere || !pendingStillThere || syncRemaining != 0 {
		t.Fatalf("retention: done=%v pending=%v sync=%d", doneStillThere, pendingStillThere, syncRemaining)
	}

	// Verify 10,000-row cap never touches pending rows and prunes only oldest non-pending rows.
	f.s.mu.Lock()
	for i := 0; i < 10002; i++ {
		id := fmt.Sprintf("ev-%05d", i)
		f.s.rooms.events[id] = roomEventRow{
			OriginEventID: id, ConvID: "room:ret", Status: "fanned_out",
			CreatedAt: f.now.Add(time.Duration(i) * time.Millisecond),
		}
	}
	candidates := f.s.roomEventRetentionCandidates()
	f.s.mu.Unlock()
	if len(candidates) != 2 || candidates[0] != "ev-00001" || candidates[1] != "ev-00000" {
		t.Fatalf("cap candidates: %v", candidates)
	}

	// Verify nil-safe roomMaintenance on a bare uninitialized Store (legacy fixture shape).
	bare := &Store{opts: f.opts}
	post, err := bare.roomMaintenance(nil)
	if err != nil || post != nil {
		t.Fatalf("bare roomMaintenance: postNonNil=%v err=%v", post != nil, err)
	}
}

func TestRoomHelpersAndClosedStore(t *testing.T) {
	f := newRoomStoreFixture(t)
	f.s.SetMeshContext(MeshContext{HostID: "mesh_fallback", PauseGeneration: func() int64 { return 9 }})

	f.s.mu.Lock()
	if got := f.s.roomHostLabel("host_beta"); got != "Beta Host" {
		f.s.mu.Unlock()
		t.Fatalf("host label=%q", got)
	}
	if got := f.s.roomHostLabel("host_unknown"); got != "host_unknown" {
		f.s.mu.Unlock()
		t.Fatalf("fallback host label=%q", got)
	}
	l1 := f.s.roomLoop("room:loop")
	l2 := f.s.roomLoop("room:loop")
	if l1 == nil || l1 != l2 {
		f.s.mu.Unlock()
		t.Fatal("roomLoop not stable per convID")
	}
	// Oversized room payload refused before write.
	m := testRoomManifest("room:big", 1, "slot-a", RoomFanoutDaemon)
	bigEv := RoomEvent{
		OriginEventID: "ev-big", ConvID: "room:big", FromSession: "alpha",
		FromLabel: "Alpha", Text: strings.Repeat("x", MeshCiphertextLimit), Hop: 1, Manifest: m,
	}
	_, err := f.s.roomMeshRow("host_beta", "alpha", "ev-big", MeshPayload{Kind: "room_event", RoomEvent: &bigEv})
	f.s.mu.Unlock()
	var remoteErr *Error
	if !errors.As(err, &remoteErr) || remoteErr.Code != InvalidRequest || remoteErr.Detail != "message too large for the agent mesh" {
		t.Fatalf("oversize roomMeshRow: %v", err)
	}

	// HostID falls back to MeshContext.HostID when RoomContext.HostID is empty.
	f.s.SetRoomContext(RoomContext{})
	f.s.mu.Lock()
	if got := f.s.roomHostID(); got != "mesh_fallback" {
		f.s.mu.Unlock()
		t.Fatalf("roomHostID fallback=%q", got)
	}
	if f.s.roomOwnerSlots() != nil {
		f.s.mu.Unlock()
		t.Fatal("nil OwnerSlots should return nil")
	}
	f.s.mu.Unlock()

	// Closed store returns ErrClosed on all operations.
	if err := f.s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.s.RoomManifest("room:any"); ok {
		t.Fatal("closed RoomManifest returned true")
	}
	for name, err := range map[string]error{
		"Upsert":      f.s.UpsertRoomManifest("slot-a", m),
		"Admit":       f.s.AdmitRoomManifest("host_beta", m),
		"ApplyCtrl":   f.s.ApplyRoomControl("slot-a", RoomControl{ConvID: m.ConvID, Action: "reset_hops", ControlID: "c1"}),
		"AdmitCtrl":   f.s.AdmitRoomControl("host_beta", RoomControl{ConvID: m.ConvID, Action: "reset_hops", ControlID: "c1", Manifest: m}),
		"Human":       f.s.RoomHumanMessage("slot-a", MessageEnvelope{EventID: "e1", ConvID: m.ConvID, Sender: "Owner", Text: "hi"}),
		"PendingSync": func() error { _, e := f.s.PendingRoomSync("dev-a", 0); return e }(),
		"Accepted":    f.s.RoomSyncAccepted(1),
		"QueueSlot":   f.s.QueueRoomManifestsForSlot(RoomOwnerSlot{DeviceID: "dev-a", SlotID: "slot-a"}),
		"Prune":       f.s.PruneRoomSync(map[string]bool{}),
	} {
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("%s on closed store: %v", name, err)
		}
	}
}
