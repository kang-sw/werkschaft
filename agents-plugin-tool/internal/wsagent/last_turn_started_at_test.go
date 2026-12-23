package wsagent

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

func TestLastTurnStartedAtStampingSettlementAndRecovery(t *testing.T) {
	t.Parallel()

	t.Run("setPromptBoundary reportable vs internal and clearAgyInternalPrompt", func(t *testing.T) {
		t.Parallel()
		f := newActivityUnionFixture(t, false)
		c := f.conv(t, "worker-1", &f.leadRef)
		c.rec.Backend = "agy"

		c.update(func(rec *Record) {
			c.setPromptBoundary(rec, 1000, true)
		})
		rec := c.record()
		if !rec.TurnOpen || rec.TurnStartedAt != 1000 || rec.LastTurnStartedAt != 1000 {
			t.Fatalf("initial reportable boundary = %+v", rec)
		}

		// Non-reportable internal prompt updates TurnStartedAt for tracking
		// without overwriting LastTurnStartedAt.
		c.update(func(rec *Record) {
			c.setPromptBoundary(rec, 2000, false)
		})
		rec = c.record()
		if rec.TurnOpen || rec.TurnStartedAt != 2000 || rec.LastTurnStartedAt != 1000 {
			t.Fatalf("internal prompt overwrote LastTurnStartedAt: %+v", rec)
		}

		// clearAgyInternalPrompt clears TurnStartedAt without clearing LastTurnStartedAt.
		c.rec.HolderID = "gc-test"
		c.r.opts.Backends = map[string]BackendRegistration{"agy": {Lifecycle: LifecyclePolicy{InternalTurns: true}}}
		if !c.clearAgyInternalPrompt() {
			t.Fatal("clearAgyInternalPrompt returned false")
		}
		rec = c.record()
		if rec.TurnStartedAt != 0 || rec.LastTurnStartedAt != 1000 {
			t.Fatalf("clearAgyInternalPrompt cleared LastTurnStartedAt: %+v", rec)
		}

		// Follow-up reportable wakeup after settling the first turn overwrites LastTurnStartedAt.
		finishActiveTurn(&rec, 1800)
		rec.TurnOpen = false
		if rec.TurnStartedAt != 0 || rec.LastTurnStartedAt != 1000 || rec.ActiveMs != 800 {
			t.Fatalf("first settlement = %+v", rec)
		}
		c.update(func(r *Record) {
			*r = rec
			c.setPromptBoundary(r, 3500, true)
		})
		rec = c.record()
		if !rec.TurnOpen || rec.TurnStartedAt != 3500 || rec.LastTurnStartedAt != 3500 {
			t.Fatalf("follow-up wakeup = %+v", rec)
		}

		// Settlement / failure clears TurnStartedAt while preserving LastTurnStartedAt.
		finishActiveTurn(&rec, 4200)
		rec.TurnOpen = false
		if rec.TurnStartedAt != 0 || rec.LastTurnStartedAt != 3500 || rec.ActiveMs != 1500 {
			t.Fatalf("post-settlement = %+v", rec)
		}
		rec.TurnOpen, rec.TurnStartedAt = true, 5000
		clearActiveTurn(&rec)
		if rec.TurnStartedAt != 0 || rec.LastTurnStartedAt != 3500 {
			t.Fatalf("post-clearActiveTurn = %+v", rec)
		}
	})

	t.Run("noteGenuineSteer stamps promoted child turn", func(t *testing.T) {
		t.Parallel()
		f := newActivityUnionFixture(t, false)
		f.clock.set(7000)
		c := f.conv(t, "worker-steer", &f.leadRef)
		c.rec.LastTurnStartedAt = 1000
		c.turn = true
		c.compactInternalTurn = true
		c.idleNudge.nudgeTurn = true

		c.noteGenuineSteer()
		rec := c.record()
		if !rec.TurnOpen || rec.TurnStartedAt != 7000 || rec.LastTurnStartedAt != 7000 {
			t.Fatalf("promoted steer turn = %+v", rec)
		}

		// When an internal prompt already recorded a positive TurnStartedAt,
		// promotion adopts that boundary for LastTurnStartedAt too.
		f.clock.set(9000)
		c.rec.TurnOpen = false
		c.rec.TurnStartedAt = 8200
		c.rec.LastTurnStartedAt = 7000
		c.compactInternalTurn = true
		c.noteGenuineSteer()
		rec = c.record()
		if !rec.TurnOpen || rec.TurnStartedAt != 8200 || rec.LastTurnStartedAt != 8200 {
			t.Fatalf("promoted steer turn with existing boundary = %+v", rec)
		}
	})

	t.Run("beginTurn opensTask stamps LastTurnStartedAt when TurnOpen was false", func(t *testing.T) {
		t.Parallel()
		f := newActivityUnionFixture(t, false)
		f.clock.set(6000)
		c := f.conv(t, "worker-begin", &f.leadRef)
		c.live = newLiveWriter(c.dir, "worker-begin-key", "", f.clock.now, io.Discard)
		c.rec.LastTurnStartedAt = 1000

		c.beginTurn(false)
		rec := c.record()
		if !rec.TurnOpen || rec.LastTurnStartedAt != 6000 {
			t.Fatalf("beginTurn opensTask = %+v", rec)
		}
	})

	t.Run("admitDurableInput preserves LastTurnStartedAt on idleNudge and stamps genuine turns", func(t *testing.T) {
		t.Parallel()
		clock := &activityUnionClock{}
		clock.set(4000)
		r := &Runner{
			opts: Options{
				Dir:      t.TempDir(),
				Log:      io.Discard,
				Now:      clock.now,
				Backends: map[string]BackendRegistration{"durable-test": {ProcessKind: ProcessDurable}},
			},
			convs:  map[string]*conv{},
			notify: func(string, string) {},
		}
		if _, complete := r.openDurableAgentRecords(); !complete {
			t.Fatal("durable record store did not open completely")
		}
		t.Cleanup(func() { _ = r.durableRecords.Close() })
		f := &activityUnionFixture{clock: clock, r: r, leadRef: ParentRef{Kind: ParentLead, ReplyID: "lead-1"}}
		c := f.conv(t, "workerdurable", &f.leadRef)
		c.rec.Backend = "durable-test"
		c.rec.LastTurnStartedAt = 1500

		committed, _ := c.admitDurableInput(continuationInput{text: "idle nudge"}, nil, 1, 4000, false, false, true)
		if !committed {
			t.Fatal("idleNudge admitDurableInput did not commit")
		}
		if got := c.record().LastTurnStartedAt; got != 1500 {
			t.Fatalf("idleNudge overwrote LastTurnStartedAt: got %d, want 1500", got)
		}

		committed, _ = c.admitDurableInput(continuationInput{text: "real follow-up"}, nil, 2, 5500, false, false, false)
		if !committed {
			t.Fatal("genuine admitDurableInput did not commit")
		}
		if got := c.record().LastTurnStartedAt; got != 5500 {
			t.Fatalf("genuine admitDurableInput LastTurnStartedAt = %d, want 5500", got)
		}
	})
}

func TestLastTurnStartedAtProjectionsAndState(t *testing.T) {
	t.Parallel()
	f := newActivityUnionFixture(t, false)
	c := f.conv(t, "worker-proj", &f.leadRef)
	c.rec.LastTurnStartedAt = 1700000123000
	c.rec.ActiveMs = 4200
	c.rec.TurnOpen = false
	c.rec.TurnStartedAt = 0

	// Resident idle state carries LastTurnStartedAt ungated by c.turn / TurnOpen.
	st := c.state()
	if st.TurnStartedAt != 0 || st.LastTurnStartedAt != 1700000123000 {
		t.Fatalf("idle state = %+v", st)
	}

	// Closed state, closedSummary.record(), and durableHistoryProjection() all preserve it.
	c.closed = true
	c.rec.ClosedAt = "2026-12-23T06:00:00Z"
	cst := closedState(c.rec)
	if cst.LastTurnStartedAt != 1700000123000 {
		t.Fatalf("closedState = %+v", cst)
	}
	summary := closedSummary{state: cst, wsKey: c.rec.WSKey}
	if got := summary.record().LastTurnStartedAt; got != 1700000123000 {
		t.Fatalf("closedSummary.record().LastTurnStartedAt = %d, want 1700000123000", got)
	}
	proj := durableHistoryProjection(c.rec)
	if proj.LastTurnStartedAt != 1700000123000 {
		t.Fatalf("durableHistoryProjection().LastTurnStartedAt = %d, want 1700000123000", proj.LastTurnStartedAt)
	}

	// SpawnAgentEvent carries LastTurnStartedAt ungated across every status.
	for _, status := range []string{StatusRunning, StatusIdle, StatusClosed, StatusHandedOff} {
		s := State{ID: "child", Status: status, ActiveMs: 4200, LastTurnStartedAt: 1700000123000, WakeBlocked: status == StatusIdle}
		ev := SpawnAgentEvent(s, "")
		if ev.LastTurnStartedAt != 1700000123000 {
			t.Fatalf("SpawnAgentEvent(%s) LastTurnStartedAt = %d, want 1700000123000", status, ev.LastTurnStartedAt)
		}
	}
}

// TestLastTurnStartedAtT0AuthoritativeRewriteAndReopen exercises the pinned
// 60517203a069 pre-feature T0 scenario: a new Record writes last_turn_started_at,
// an old authoritative writer mutates known fields while preserving unknown
// top-level JSON members, and reopening on the new binary recovers the stamp
// across both JSON file and SQLite authoritative stores.
func TestLastTurnStartedAtT0AuthoritativeRewriteAndReopen(t *testing.T) {
	t.Parallel()
	leadRef := ParentRef{Kind: ParentLead, ReplyID: "lead-1"}
	root := t.TempDir()

	t.Run("zero omits field and file rewrite preserves stamp", func(t *testing.T) {
		t.Parallel()
		emptyRaw, err := json.Marshal(Record{SchemaVersion: 1, ReplyID: "child-0", Root: root, WSKey: "k0", Parent: &leadRef})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(emptyRaw), "last_turn_started_at") {
			t.Fatalf("zero LastTurnStartedAt must be omitted: %s", emptyRaw)
		}

		rec := Record{
			SchemaVersion:     1,
			ReplyID:           "child-1",
			Root:              root,
			WSKey:             "k1",
			Parent:            &leadRef,
			ActiveMs:          2000,
			LastTurnStartedAt: 1700000123000,
		}
		raw, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"last_turn_started_at":1700000123000`) {
			t.Fatalf("expected persisted last_turn_started_at: %s", raw)
		}

		// Simulate pre-feature 60517203a069 Record read-modify-write.
		rewritten := legacyActivityRewrite(t, raw, func(old *legacyActivityRecord) {
			old.TurnOpen = false
			old.TurnStartedAt = 0
			old.ActiveMs = 2800
		})
		if !strings.Contains(string(rewritten), `"last_turn_started_at":1700000123000`) {
			t.Fatalf("old authoritative writer dropped unknown last_turn_started_at: %s", rewritten)
		}

		reopened := writeRawActivityRecord(t, "child-1", rewritten)
		if reopened.ActiveMs != 2800 || reopened.LastTurnStartedAt != 1700000123000 {
			t.Fatalf("reopened record = %+v", reopened)
		}
	})

	t.Run("SQLite authoritative store survives old delta rewrite and reopens", func(t *testing.T) {
		t.Parallel()
		store, err := wsmeta.Open(t.TempDir(), wsmeta.Options{CheckpointIdle: -1})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.Close() })
		ctx := context.Background()
		if _, err := store.Cutover(ctx, wsmeta.CutoverOptions{}); err != nil {
			t.Fatal(err)
		}

		rec := Record{
			SchemaVersion:     1,
			ReplyID:           "childsql",
			Root:              root,
			WSKey:             "ksql",
			Parent:            &leadRef,
			ActiveMs:          1000,
			LastTurnStartedAt: 1700000456000,
		}
		raw, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.PutRecord(ctx, rec.ReplyID, "", raw); err != nil {
			t.Fatal(err)
		}
		// Pre-feature binary reads raw JSON, mutates ActiveMs while keeping
		// unknown top-level members, and applies a delta patch to SQLite.
		rewritten := legacyActivityRewrite(t, raw, func(old *legacyActivityRecord) {
			old.ActiveMs = 1750
		})
		patch, err := wsmeta.DiffJSONObjects(raw, rewritten)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.PatchRecord(ctx, rec.ReplyID, patch); err != nil {
			t.Fatal(err)
		}
		loaded, ok, err := store.LoadRecord(ctx, rec.ReplyID)
		if err != nil || !ok {
			t.Fatalf("LoadRecord ok=%v err=%v", ok, err)
		}
		var reopened Record
		if err := json.Unmarshal(loaded.JSON, &reopened); err != nil {
			t.Fatal(err)
		}
		if reopened.ActiveMs != 1750 || reopened.LastTurnStartedAt != 1700000456000 {
			t.Fatalf("SQLite reopened = %+v", reopened)
		}
	})

	t.Run("handleACPDeadSession recovery preserves original LastTurnStartedAt", func(t *testing.T) {
		t.Parallel()
		restore := func(_, _, key string, cause RestoreCause, _ []AgentChild) (string, error) {
			return "<ws-restore>key=" + key + "</ws-restore>", nil
		}
		r, b, id := newWSCompactTestRunner(t, t.TempDir(), BackendAgy, wsconfig.CompactionModeWS, restore)
		c := r.conv(id)
		wantWake := time.Now().Add(-3 * time.Minute).UnixMilli()
		c.doT(t, func(failf func(string, ...any)) {
			c.turn = true
			if err := c.update(func(rec *Record) {
				rec.TurnOpen = true
				rec.TurnStartedAt = wantWake
				rec.LastTurnStartedAt = wantWake
			}); err != nil {
				failf("seed boundary: %v", err)
				return
			}
			if !c.handleACPDeadSession(&acpDeadSessionError{message: "Session not found", promptOpen: true}) {
				failf("handleACPDeadSession returned false")
				return
			}
		})
		sends, _ := b.latest().sent()
		if len(sends) != 1 {
			t.Fatalf("ACP recovery continuation sends = %d, want 1", len(sends))
		}
		after := c.record()
		if after.TurnStartedAt != wantWake || after.LastTurnStartedAt != wantWake {
			t.Fatalf("ACP dead-session recovery overwrote wakeup boundary: got TurnStartedAt=%d LastTurnStartedAt=%d, want %d", after.TurnStartedAt, after.LastTurnStartedAt, wantWake)
		}
	})
}
