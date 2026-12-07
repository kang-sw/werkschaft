package wsremote

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wssqlite"
)

func TestRoomReplayOriginSiblingTransientFailureManifestChangeAndReconcile(t *testing.T) {
	f := newRoomFanoutFixture(t)
	f.bindAll("alpha", "betaone", "betatwo")

	m := rfManifest("room:replayorigin", "Original Title", 1, 12,
		RoomMember{rfHostA, "alpha", "Alpha", false},
		RoomMember{rfHostA, "betaone", "BetaOne", false},
		RoomMember{rfHostA, "betatwo", "BetaTwo", false},
		RoomMember{rfHostB, "gamma", "Gamma", false},
	)
	if err := f.s.UpsertRoomManifest("slot-one", m); err != nil {
		t.Fatal(err)
	}
	h := f.browserGroupHandle("dev-one", m.ConvID, "alpha", "seed-replay-1", "go")

	// Inject transient raw enqueue failure for betatwo only.
	transientErr := errors.New("transient mailbox lock")
	f.mb.mu.Lock()
	f.mb.enqueueErr = func(d Delivery) error {
		if d.SessionReplyID == "betatwo" {
			return transientErr
		}
		return nil
	}
	f.mb.mu.Unlock()

	if err := f.s.SendReply("alpha", h, "durable origin body"); err != nil {
		t.Fatalf("accepted room send must not return post-commit local enqueue error: %v", err)
	}
	if got := f.s.PendingRoomLocalCount(); got != 1 {
		t.Fatalf("pending local deliveries before reconcile = %d, want 1", got)
	}
	if len(f.mb.deliveriesFor("betaone")) != 1 || len(f.mb.deliveriesFor("betatwo")) != 0 {
		t.Fatalf("before reconcile: betaone=%d betatwo=%d", len(f.mb.deliveriesFor("betaone")), len(f.mb.deliveriesFor("betatwo")))
	}
	if len(f.roomMeshEvents(t)[rfHostB]) != 1 || len(f.roomSyncEvents(t, "dev-one")) != 1 {
		t.Fatal("origin commit did not persist mesh/sync rows before sibling enqueue error")
	}

	// Mutate manifest (rename title + sender label + mute betatwo) before crash/reopen.
	m2 := rfManifest(m.ConvID, "Renamed Title", 2, 12,
		RoomMember{rfHostA, "alpha", "AlphaRenamed", false},
		RoomMember{rfHostA, "betaone", "BetaOne", false},
		RoomMember{rfHostA, "betatwo", "BetaTwo", true},
		RoomMember{rfHostB, "gamma", "Gamma", false},
	)
	if err := f.s.UpsertRoomManifest("slot-one", m2); err != nil {
		t.Fatal(err)
	}

	// Crash + reopen with transient error cleared -> Reconcile replays byte-identical pending request.
	f.reopen(t)
	f.mb.mu.Lock()
	f.mb.enqueueErr = nil
	f.mb.mu.Unlock()

	if err := f.s.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile after reopen failed: %v", err)
	}
	if got := f.s.PendingRoomLocalCount(); got != 0 {
		t.Fatalf("pending local deliveries after reconcile = %d, want 0", got)
	}
	if len(f.mb.deliveriesFor("betaone")) != 1 || len(f.mb.deliveriesFor("betatwo")) != 1 {
		t.Fatalf("after reconcile: betaone=%d betatwo=%d", len(f.mb.deliveriesFor("betaone")), len(f.mb.deliveriesFor("betatwo")))
	}
	b2 := f.mb.deliveriesFor("betatwo")[0]
	if b2.ClientID != RoomClientID || b2.Envelope.Label != "Alpha" ||
		!strings.Contains(b2.Envelope.Content, "Original Title") || !strings.Contains(b2.Envelope.Content, "durable origin body") {
		t.Fatalf("replayed request did not preserve original immutable fields: %+v", b2)
	}
	assertNoRoomClientOutbox(t, f.s)

	// Second reopen + Reconcile is a no-op (pending cleared on disk).
	before := f.mb.totalEnqueues()
	f.reopen(t)
	if err := f.s.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.mb.totalEnqueues() != before {
		t.Fatalf("second Reconcile re-enqueued: got %d want %d", f.mb.totalEnqueues(), before)
	}
}

func TestRoomReplayInboundPartialFailureRetryAndReconcile(t *testing.T) {
	t.Run("duplicate_retry_completes_remaining_target", func(t *testing.T) {
		f := newRoomFanoutFixture(t)
		f.bindAll("alpha", "beta")
		m := rfManifest("room:inretry", "InboundRetry", 1, 12,
			RoomMember{rfHostA, "alpha", "Alpha", false},
			RoomMember{rfHostA, "beta", "Beta", false},
			RoomMember{rfHostB, "gamma", "Gamma", false},
		)
		ev := RoomEvent{OriginEventID: "11111111111111111111111111111111", ConvID: m.ConvID, FromSession: "gamma", FromLabel: "Gamma", Text: "retry me", Hop: 1, Manifest: m}

		transientErr := errors.New("transient enqueue")
		f.mb.mu.Lock()
		f.mb.enqueueErr = func(d Delivery) error {
			if d.SessionReplyID == "beta" {
				return transientErr
			}
			return nil
		}
		f.mb.mu.Unlock()

		if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, ev); !errors.Is(err, transientErr) {
			t.Fatalf("expected transient error to hold cursor, got %v", err)
		}
		if len(f.mb.deliveriesFor("alpha")) != 1 || len(f.mb.deliveriesFor("beta")) != 0 {
			t.Fatalf("partial state mismatch: alpha=%d beta=%d", len(f.mb.deliveriesFor("alpha")), len(f.mb.deliveriesFor("beta")))
		}

		f.mb.mu.Lock()
		f.mb.enqueueErr = nil
		f.mb.mu.Unlock()
		if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, ev); err != nil {
			t.Fatalf("duplicate retry failed: %v", err)
		}
		if len(f.mb.deliveriesFor("alpha")) != 1 || len(f.mb.deliveriesFor("beta")) != 1 {
			t.Fatalf("after duplicate retry: alpha=%d beta=%d", len(f.mb.deliveriesFor("alpha")), len(f.mb.deliveriesFor("beta")))
		}
		// Third duplicate is a strict no-op.
		if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, ev); err != nil {
			t.Fatal(err)
		}
		if f.mb.totalEnqueues() != 2 {
			t.Fatalf("third duplicate enqueued: %d", f.mb.totalEnqueues())
		}
	})

	t.Run("crash_reopen_reconcile_completes_inbound", func(t *testing.T) {
		f := newRoomFanoutFixture(t)
		f.bindAll("alpha", "beta")
		m := rfManifest("room:inreopen", "InboundReopen", 1, 12,
			RoomMember{rfHostA, "alpha", "Alpha", false},
			RoomMember{rfHostA, "beta", "Beta", false},
			RoomMember{rfHostB, "gamma", "Gamma", false},
		)
		ev := RoomEvent{OriginEventID: "22222222222222222222222222222222", ConvID: m.ConvID, FromSession: "gamma", FromLabel: "Gamma", Text: "crash inbound", Hop: 1, Manifest: m}

		transientErr := errors.New("crash mid inbound")
		f.mb.mu.Lock()
		f.mb.enqueueErr = func(d Delivery) error {
			if d.SessionReplyID == "beta" {
				return transientErr
			}
			return nil
		}
		f.mb.mu.Unlock()
		if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, ev); !errors.Is(err, transientErr) {
			t.Fatalf("expected transient error, got %v", err)
		}

		f.reopen(t)
		f.mb.mu.Lock()
		f.mb.enqueueErr = nil
		f.mb.mu.Unlock()
		if err := f.s.Reconcile(context.Background()); err != nil {
			t.Fatalf("Reconcile failed: %v", err)
		}
		if len(f.mb.deliveriesFor("alpha")) != 1 || len(f.mb.deliveriesFor("beta")) != 1 {
			t.Fatalf("after reopen+reconcile: alpha=%d beta=%d", len(f.mb.deliveriesFor("alpha")), len(f.mb.deliveriesFor("beta")))
		}
		if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, ev); err != nil {
			t.Fatal(err)
		}
		if f.mb.totalEnqueues() != 2 || len(meshRows(t, f.s)) != 0 || len(f.roomSyncEvents(t, "dev-one")) != 0 {
			t.Fatal("post-reconcile replay leaked")
		}
	})
}

func TestRoomReplayTerminalErrorClearedWhileTransientStaysPending(t *testing.T) {
	f := newRoomFanoutFixture(t)
	f.bindAll("alpha", "stoppedsib", "healthysib", "flakysib")
	// unboundsib intentionally left Unbound.
	f.mu.Lock()
	f.classify = func(session string) SessionClass {
		if session == "stoppedsib" {
			return Stopped
		}
		return AutoWake
	}
	f.mu.Unlock()

	m := rfManifest("room:term", "TermVsTransient", 1, 12,
		RoomMember{rfHostA, "alpha", "Alpha", false},
		RoomMember{rfHostA, "stoppedsib", "Stopped", false},
		RoomMember{rfHostA, "unboundsib", "Unbound", false},
		RoomMember{rfHostA, "healthysib", "Healthy", false},
		RoomMember{rfHostA, "flakysib", "Flaky", false},
	)
	if err := f.s.UpsertRoomManifest("slot-one", m); err != nil {
		t.Fatal(err)
	}
	h := f.browserGroupHandle("dev-one", m.ConvID, "alpha", "seed-term", "go")

	transientErr := errors.New("flaky queue down")
	f.mb.mu.Lock()
	f.mb.enqueueErr = func(d Delivery) error {
		if d.SessionReplyID == "flakysib" {
			return transientErr
		}
		return nil
	}
	f.mb.mu.Unlock()

	if err := f.s.SendReply("alpha", h, "mixed outcomes"); err != nil {
		t.Fatalf("accepted room send must not return post-commit local enqueue error: %v", err)
	}
	if got := f.s.PendingRoomLocalCount(); got != 1 {
		t.Fatalf("pending local deliveries before recovery = %d, want 1", got)
	}
	if len(f.mb.deliveriesFor("healthysib")) != 1 || len(f.mb.deliveriesFor("stoppedsib")) != 0 ||
		len(f.mb.deliveriesFor("unboundsib")) != 0 || len(f.mb.deliveriesFor("flakysib")) != 0 {
		t.Fatal("unexpected delivery state before recovery")
	}

	// Make previously-terminal sessions healthy and clear flaky error, then reopen & reconcile.
	f.mu.Lock()
	f.classify = func(string) SessionClass { return AutoWake }
	f.mu.Unlock()
	f.bindAll("unboundsib")
	f.mb.mu.Lock()
	f.mb.enqueueErr = nil
	f.mb.mu.Unlock()

	f.reopen(t)
	if err := f.s.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile failed: %v", err)
	}
	if got := f.s.PendingRoomLocalCount(); got != 0 {
		t.Fatalf("pending local deliveries after recovery = %d, want 0", got)
	}
	if len(f.mb.deliveriesFor("flakysib")) != 1 || len(f.mb.deliveriesFor("healthysib")) != 1 {
		t.Fatalf("transient sibling not recovered or healthy duplicated: flaky=%d healthy=%d",
			len(f.mb.deliveriesFor("flakysib")), len(f.mb.deliveriesFor("healthysib")))
	}
	if len(f.mb.deliveriesFor("stoppedsib")) != 0 || len(f.mb.deliveriesFor("unboundsib")) != 0 {
		t.Fatal("terminal *Error outcomes were not cleared from pending")
	}
}

func TestRoomReplayPreparedWitnessCrashRecovery(t *testing.T) {
	f := newRoomFanoutFixture(t)
	f.bindAll("alpha")
	m := rfManifest("room:witness", "Witness", 1, 12,
		RoomMember{rfHostA, "alpha", "Alpha", false},
		RoomMember{rfHostB, "gamma", "Gamma", false},
	)
	ev := RoomEvent{OriginEventID: "33333333333333333333333333333333", ConvID: m.ConvID, FromSession: "gamma", FromLabel: "Gamma", Text: "crash after witness", Hop: 1, Manifest: m}

	// Simulate crash after mailbox committed the durable witness (Enqueue recorded it, then returned uncertain error).
	uncertainErr := errors.New("connection lost after mailbox commit")
	f.mb.mu.Lock()
	f.mb.recordOnErr = true
	f.mb.enqueueErr = func(Delivery) error { return uncertainErr }
	f.mb.mu.Unlock()

	if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, ev); !errors.Is(err, uncertainErr) {
		t.Fatalf("expected uncertain error, got %v", err)
	}
	if f.mb.totalEnqueues() != 1 || f.mb.witnessCount() != 1 {
		t.Fatalf("expected 1 committed witness before crash: enqueues=%d witnesses=%d", f.mb.totalEnqueues(), f.mb.witnessCount())
	}

	// Reopen and reconcile: witness dedupes mailbox enqueue and Finalize cleans the witness.
	f.reopen(t)
	f.mb.mu.Lock()
	f.mb.recordOnErr = false
	f.mb.enqueueErr = nil
	f.mb.mu.Unlock()
	if err := f.s.Reconcile(context.Background()); err != nil {
		t.Fatalf("Reconcile witness recovery failed: %v", err)
	}
	if f.mb.totalEnqueues() != 1 || f.mb.witnessCount() != 0 {
		t.Fatalf("witness recovery mismatch: enqueues=%d witnesses=%d", f.mb.totalEnqueues(), f.mb.witnessCount())
	}
	assertNoRoomClientOutbox(t, f.s)
}

func TestRoomReplayReopenPreservesManifestHopsResetFenceAndOutboxes(t *testing.T) {
	f := newRoomFanoutFixture(t)
	f.bindAll("alpha")
	m := rfManifest("room:durable", "Durable Room", 1, 12,
		RoomMember{rfHostA, "alpha", "Alpha", false},
		RoomMember{rfHostB, "gamma", "Gamma", false},
	)
	if err := f.s.UpsertRoomManifest("slot-one", m); err != nil {
		t.Fatal(err)
	}
	h := f.browserGroupHandle("dev-one", m.ConvID, "alpha", "seed-durable", "hi")
	if err := f.s.SendReply("alpha", h, "hop 1"); err != nil {
		t.Fatal(err)
	}
	if err := f.s.RoomHumanMessage("slot-one", MessageEnvelope{
		V: 1, Type: "message", EventID: "human-fence-1", ConvID: m.ConvID,
		ConvKind: Group, SessionReplyID: "alpha", RoomTitle: m.Title, Sender: "Owner", Text: "reset", TS: stamp(f.now),
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, RoomEvent{
		OriginEventID: "44444444444444444444444444444444", ConvID: m.ConvID,
		FromSession: "gamma", FromLabel: "Gamma", Text: "post reset 4", Hop: 4, ResetEventID: "human-fence-1", Manifest: m,
	}); err != nil {
		t.Fatal(err)
	}
	newOwner := RoomOwnerSlot{DeviceID: "dev-new", SlotID: "slot-new"}
	// Non-owner slot is ignored until certified in OwnerSlots.
	if err := f.s.QueueRoomManifestsForSlot(newOwner); err != nil {
		t.Fatal(err)
	}
	if rows, err := f.s.PendingRoomSync("dev-new", 0); err != nil || len(rows) != 0 {
		t.Fatalf("non-owner slot received manifest sync: %v %+v", err, rows)
	}
	f.mu.Lock()
	f.owners = append(f.owners, newOwner)
	f.mu.Unlock()
	if err := f.s.QueueRoomManifestsForSlot(newOwner); err != nil {
		t.Fatal(err)
	}

	// Reopen and verify persisted manifest, sync outbox, mesh outbox, hop_count, reset_event_id, and dedupe.
	f.reopen(t)
	gotM, ok := f.s.RoomManifest(m.ConvID)
	if !ok || !reflect.DeepEqual(gotM, m) {
		t.Fatalf("manifest not restored: ok=%v got=%+v", ok, gotM)
	}
	devOneSync, err := f.s.PendingRoomSync("dev-one", 0)
	if err != nil || len(devOneSync) == 0 {
		t.Fatalf("dev-one sync not restored: %v %+v", err, devOneSync)
	}
	devNewSync, err := f.s.PendingRoomSync("dev-new", 0)
	if err != nil || len(devNewSync) != 1 || devNewSync[0].Kind != "room_sync_manifest" {
		t.Fatalf("dev-new manifest sync not restored: %v %+v", err, devNewSync)
	}
	meshBefore := meshRows(t, f.s)
	if len(meshBefore) == 0 {
		t.Fatal("mesh outbox not restored")
	}

	// Ack one sync row and all existing mesh rows (non-mail rows delete on MeshAccepted).
	if err := f.s.RoomSyncAccepted(devNewSync[0].Seq); err != nil {
		t.Fatal(err)
	}
	for _, r := range meshBefore {
		if err := f.s.MeshAccepted(r.Seq); err != nil {
			t.Fatal(err)
		}
	}
	f.reopen(t)
	if rows, err := f.s.PendingRoomSync("dev-new", 0); err != nil || len(rows) != 0 {
		t.Fatalf("RoomSyncAccepted not durable: %v %+v", err, rows)
	}
	if len(meshRows(t, f.s)) != 0 {
		t.Fatal("MeshAccepted deletion of room mesh rows not durable")
	}

	// Duplicate inbound event from before reopen stays deduped.
	beforeAlpha := len(f.mb.deliveriesFor("alpha"))
	if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, RoomEvent{
		OriginEventID: "44444444444444444444444444444444", ConvID: m.ConvID,
		FromSession: "gamma", FromLabel: "Gamma", Text: "post reset 4", Hop: 4, ResetEventID: "human-fence-1", Manifest: m,
	}); err != nil {
		t.Fatal(err)
	}
	if len(f.mb.deliveriesFor("alpha")) != beforeAlpha {
		t.Fatal("dedupe did not survive reopen")
	}

	// Stale pre-reset event after reopen still fenced; origin send continues at hop 5 with preserved fence.
	if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, RoomEvent{
		OriginEventID: "55555555555555555555555555555555", ConvID: m.ConvID,
		FromSession: "gamma", FromLabel: "Gamma", Text: "stale after reopen", Hop: 10, ResetEventID: "", Manifest: m,
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.SendReply("alpha", h, "after reopen"); err != nil {
		t.Fatal(err)
	}
	evs := f.roomMeshEvents(t)[rfHostB]
	if len(evs) != 1 || evs[0].Hop != 5 || evs[0].ResetEventID != "human-fence-1" {
		t.Fatalf("persisted hop/fence mismatch: %+v", evs)
	}
}

func TestRoomReplayRetentionProtectsPendingAndLegacyRestoreT0(t *testing.T) {
	t.Run("retention_protects_pending", func(t *testing.T) {
		f := newRoomFanoutFixture(t)
		f.bindAll("alpha", "beta")
		m := rfManifest("room:ret", "Retention", 1, 12,
			RoomMember{rfHostA, "alpha", "Alpha", false},
			RoomMember{rfHostA, "beta", "Beta", false},
			RoomMember{rfHostB, "gamma", "Gamma", false},
		)
		if err := f.s.UpsertRoomManifest("slot-one", m); err != nil {
			t.Fatal(err)
		}
		h := f.browserGroupHandle("dev-one", m.ConvID, "alpha", "seed-ret", "hi")

		// Leave one event with pending local work while aging past the 7-day retention window.
		transientErr := errors.New("offline sibling")
		f.mb.mu.Lock()
		f.mb.enqueueErr = func(d Delivery) error {
			if d.SessionReplyID == "beta" {
				return transientErr
			}
			return nil
		}
		f.mb.mu.Unlock()
		if err := f.s.SendReply("alpha", h, "pending past 7d"); err != nil {
			t.Fatalf("accepted room send must not return post-commit local enqueue error: %v", err)
		}
		if got := f.s.PendingRoomLocalCount(); got != 1 {
			t.Fatalf("pending local deliveries before aging = %d, want 1", got)
		}

		// Age 8 days and reopen (triggers startup maintenance); pending row MUST survive and deliver on Reconcile.
		f.advance(8 * 24 * time.Hour)
		f.reopen(t)
		f.mb.mu.Lock()
		f.mb.enqueueErr = nil
		f.mb.mu.Unlock()
		if err := f.s.Reconcile(context.Background()); err != nil {
			t.Fatalf("Reconcile aged pending failed: %v", err)
		}
		if got := f.s.PendingRoomLocalCount(); got != 0 {
			t.Fatalf("pending local deliveries after aged reconcile = %d, want 0", got)
		}
		if len(f.mb.deliveriesFor("beta")) != 1 {
			t.Fatalf("aged pending local delivery was pruned before completion: beta=%d", len(f.mb.deliveriesFor("beta")))
		}
	})

	t.Run("legacy_restore_t0", func(t *testing.T) {
		f := newRoomFanoutFixture(t)
		f.bindAll("alpha", "beta")
		m := rfManifest("room:t0", "LegacyT0", 1, 12,
			RoomMember{rfHostA, "alpha", "Alpha", false},
			RoomMember{rfHostA, "beta", "Beta", false},
			RoomMember{rfHostB, "gamma", "Gamma", false},
		)
		if err := f.s.UpsertRoomManifest("slot-one", m); err != nil {
			t.Fatal(err)
		}
		h := f.browserGroupHandle("dev-one", m.ConvID, "alpha", "seed-t0", "hi")
		if err := f.s.SendReply("alpha", h, "fresh room event for T0 snapshot"); err != nil {
			t.Fatal(err)
		}
		browser := admit(t, f.s, request("alpha", "browser-conv", "browser-event"))
		if err := f.s.SendReply("alpha", browser.Handle, "browser reply"); err != nil {
			t.Fatal(err)
		}
		roomTables := []string{"remote_room_manifests", "remote_room_events", "remote_room_sync_outbox"}
		before := meshDowngradeRows(t, f.s.conn, roomTables...)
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
			t.Fatalf("PRAGMA user_version=%d err=%v, want 1", version, err)
		}
		legacy := &Store{
			conn: conn, opts: f.opts, bindings: map[string]BindingRecord{}, peers: map[string]PeerRecord{},
			active: map[string]string{}, admissions: map[string]admission{}, correlation: map[string]string{}, pending: map[int64]OutboxRow{},
		}
		if err := legacy.restore(); err != nil {
			t.Fatalf("legacy restore failed on room-populated DB: %v", err)
		}
		if err := legacy.SetBinding("oldersession", LocalOnly); err != nil {
			t.Fatal(err)
		}
		if err := legacy.SendReply("alpha", browser.Handle, "reply on older binary"); err != nil {
			t.Fatal(err)
		}
		if got := meshDowngradeRows(t, conn, roomTables...); !reflect.DeepEqual(before, got) {
			t.Fatal("older reader/writer mutated remote_room_* tables")
		}
		if err := conn.Close(); err != nil {
			t.Fatal(err)
		}
		if err := oldDB.Close(); err != nil {
			t.Fatal(err)
		}

		// Re-open on new Store: room state intact and older binary's writes preserved.
		f.s = openTest(t, f.dir, f.opts)
		f.configure()
		if got := meshDowngradeRows(t, f.s.conn, roomTables...); !reflect.DeepEqual(before, got) {
			t.Fatal("remote_room_* tables lost after re-upgrade")
		}
		if mode, err := f.s.GetBinding("oldersession"); err != nil || mode != LocalOnly {
			t.Fatalf("legacy binding lost: %v %v", mode, err)
		}
	})
}

func TestRoomReplayReceiverMaxMergeAndResetFence(t *testing.T) {
	f := newRoomFanoutFixture(t)
	f.bindAll("alpha")
	m := rfManifest("room:fence", "Fence", 1, 12, RoomMember{rfHostA, "alpha", "Alpha", false}, RoomMember{rfHostB, "gamma", "Gamma", false})
	if err := f.s.UpsertRoomManifest("slot-one", m); err != nil {
		t.Fatal(err)
	}
	h := f.browserGroupHandle("dev-one", m.ConvID, "alpha", "seed-fence", "init")

	// Max-merge: hop 5 then hop 3 -> local hop_count stays 5 -> next origin reply is hop 6.
	for _, tc := range []struct {
		id  string
		hop int64
	}{{"ev-hop-5", 5}, {"ev-hop-3", 3}} {
		if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, RoomEvent{
			OriginEventID: tc.id, ConvID: m.ConvID, FromSession: "gamma", FromLabel: "Gamma", Text: tc.id, Hop: tc.hop, Manifest: m,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.s.SendReply("alpha", h, "after merge"); err != nil {
		t.Fatal(err)
	}
	if evs := f.roomMeshEvents(t)[rfHostB]; len(evs) != 1 || evs[0].Hop != 6 || evs[0].ResetEventID != "" {
		t.Fatalf("max-merge mismatch: %+v", evs)
	}

	// Human message resets hops + sets fence, echoes once to non-sender owner slots only.
	human := MessageEnvelope{V: 1, Type: "message", EventID: "human-reset-1", ConvID: m.ConvID, ConvKind: Group, SessionReplyID: "alpha", RoomTitle: m.Title, Sender: "Owner", Members: "Alpha, Gamma", Text: "reset now", TS: stamp(f.now)}
	if err := f.s.RoomHumanMessage("slot-one", human); err != nil {
		t.Fatal(err)
	}
	if err := f.s.RoomHumanMessage("slot-one", human); err != nil {
		t.Fatal(err)
	}
	for _, se := range f.roomSyncEvents(t, "dev-one") {
		if se.Role == "human" {
			t.Fatalf("sender slot got own human echo: %+v", se)
		}
	}
	var humans []RoomSyncEventEnvelope
	for _, se := range f.roomSyncEvents(t, "dev-two") {
		if se.Role == "human" {
			humans = append(humans, se)
		}
	}
	if len(humans) != 1 || !humans[0].DisplayOnly || humans[0].OriginEventID != "human-reset-1" || humans[0].SessionReplyID != "" || humans[0].SenderLabel != "Owner" || humans[0].Hop != 0 {
		t.Fatalf("unexpected human echoes: %+v", humans)
	}

	// Stale pre-reset event (Hop=11, ResetEventID="") delivers locally but cannot raise hop_count.
	beforeAlpha := len(f.mb.deliveriesFor("alpha"))
	if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, RoomEvent{
		OriginEventID: "stale-pre-reset", ConvID: m.ConvID, FromSession: "gamma", FromLabel: "Gamma", Text: "late", Hop: 11, ResetEventID: "", Manifest: m,
	}); err != nil {
		t.Fatal(err)
	}
	if len(f.mb.deliveriesFor("alpha")) != beforeAlpha+1 {
		t.Fatal("stale pre-reset event not delivered")
	}
	if err := f.s.SendReply("alpha", h, "post-reset 1"); err != nil {
		t.Fatal(err)
	}
	if evs := f.roomMeshEvents(t)[rfHostB]; evs[len(evs)-1].Hop != 1 || evs[len(evs)-1].ResetEventID != "human-reset-1" {
		t.Fatalf("fence violated: %+v", evs[len(evs)-1])
	}

	// Matching post-reset event (Hop=7) max-merges -> next origin reply is hop 8.
	if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, RoomEvent{
		OriginEventID: "post-reset-7", ConvID: m.ConvID, FromSession: "gamma", FromLabel: "Gamma", Text: "matched", Hop: 7, ResetEventID: "human-reset-1", Manifest: m,
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.SendReply("alpha", h, "post-reset 8"); err != nil {
		t.Fatal(err)
	}
	if evs := f.roomMeshEvents(t)[rfHostB]; evs[len(evs)-1].Hop != 8 || evs[len(evs)-1].ResetEventID != "human-reset-1" {
		t.Fatalf("post-reset merge failed: %+v", evs[len(evs)-1])
	}

	// reset_hops control advances fence again.
	if err := f.s.ApplyRoomControl("slot-one", RoomControl{ConvID: m.ConvID, Action: "reset_hops", ControlID: "ctrl-fence-2", Manifest: m}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.SendReply("alpha", h, "after ctrl reset"); err != nil {
		t.Fatal(err)
	}
	if evs := f.roomMeshEvents(t)[rfHostB]; evs[len(evs)-1].Hop != 1 || evs[len(evs)-1].ResetEventID != "ctrl-fence-2" {
		t.Fatalf("ctrl reset fence failed: %+v", evs[len(evs)-1])
	}
}

func TestRoomReplayNoRoomClientIDReceiptsIncludingClaim(t *testing.T) {
	f := newRoomFanoutFixture(t)
	f.mu.Lock()
	f.classify = func(string) SessionClass { return ManualPoll }
	f.mu.Unlock()
	f.bindAll("alpha", "beta")
	m := rfManifest("room:noreceipts", "NoReceipts", 1, 12,
		RoomMember{rfHostA, "alpha", "Alpha", false},
		RoomMember{rfHostA, "beta", "Beta", false},
		RoomMember{rfHostB, "gamma", "Gamma", false},
	)
	if err := f.s.UpsertRoomManifest("slot-one", m); err != nil {
		t.Fatal(err)
	}

	// Inbound peer event on ManualPoll: no delivered or consumed_by_cli receipt, no turn_status.
	if err := f.s.AdmitRoomEvent(context.Background(), rfHostB, RoomEvent{
		OriginEventID: "noreceipt-in-1", ConvID: m.ConvID, FromSession: "gamma", FromLabel: "Gamma", Text: "manual", Hop: 1, Manifest: m,
	}); err != nil {
		t.Fatal(err)
	}
	assertNoRoomClientOutbox(t, f.s)
	alphaDel := f.mb.deliveriesFor("alpha")[0]
	if alphaDel.ClientID != RoomClientID || alphaDel.Class != ManualPoll {
		t.Fatalf("unexpected delivery: %+v", alphaDel)
	}
	if err := f.s.Claimed("alpha", []wsmailbox.Envelope{alphaDel.Envelope}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.SubmittedHandles("alpha", []string{alphaDel.Handle}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.EndTurn("alpha"); err != nil {
		t.Fatal(err)
	}
	assertNoRoomClientOutbox(t, f.s)

	// Same-host sibling fan-out with fast Claimed racing during Enqueue.
	var fastErr error
	f.mb.mu.Lock()
	f.mb.after = func(d Delivery) {
		if d.SessionReplyID == "beta" && d.ClientID == RoomClientID {
			fastErr = f.s.Claimed("beta", []wsmailbox.Envelope{d.Envelope})
		}
	}
	f.mb.mu.Unlock()
	if err := f.s.SendReply("alpha", alphaDel.Handle, "fast claim"); err != nil {
		t.Fatal(err)
	}
	if fastErr != nil || len(f.mb.deliveriesFor("beta")) != 2 {
		t.Fatalf("fast claim err=%v beta=%d", fastErr, len(f.mb.deliveriesFor("beta")))
	}
	assertNoRoomClientOutbox(t, f.s)

	// Control: normal browser ManualPoll admission + Claimed still writes both receipts.
	f.mb.mu.Lock()
	f.mb.after = nil
	f.mb.mu.Unlock()
	ctrl := admit(t, f.s, InboundRequest{ClientID: "dev-ctrl", ConvID: "dm:ctrl", EventID: "ctrl-1", SessionReplyID: "alpha", ConvKind: DirectMessage, Sender: "Owner", Content: "ctrl"})
	var ctrlDel Delivery
	for _, d := range f.mb.deliveriesFor("alpha") {
		if d.Handle == ctrl.Handle {
			ctrlDel = d
		}
	}
	if err := f.s.Claimed("alpha", []wsmailbox.Envelope{ctrlDel.Envelope}); err != nil {
		t.Fatal(err)
	}
	ctrlRows := pending(t, f.s, "dev-ctrl")
	if len(ctrlRows) != 2 || status(t, ctrlRows[0]) != "delivered_to_mailbox" || status(t, ctrlRows[1]) != "consumed_by_cli" {
		t.Fatalf("control receipts missing: %+v", ctrlRows)
	}
	assertNoRoomClientOutbox(t, f.s)
}
