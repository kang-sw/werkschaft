package wsagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// waitWindowRecord polls the persisted Record (meta snapshot or file) until
// cond holds, so boundary assertions observe durable state, not loop RAM.
func waitWindowRecord(t *testing.T, h *leadHarness, id, what string, cond func(Record) bool) Record {
	t.Helper()
	var rec Record
	wstestutil.Wait(t, what, func() (bool, string) {
		r, err := h.readRecord(id)
		if err != nil {
			return false, err.Error()
		}
		rec = r
		return cond(r), fmt.Sprintf("epoch=%d fired=%d resetSeq=%d resetPending=%d",
			r.CompactionEpoch, r.IdleNudgeFiredEpoch, r.CompactionResetSeq, r.CompactionResetPendingSeq)
	})
	return rec
}

func windowSuggestions(inputs []string) int {
	n := 0
	for _, in := range inputs {
		if strings.Contains(in, "Context usage is around") {
			n++
		}
	}
	return n
}

// windowRestartRig performs a real leadHarness daemon restart and returns a
// rig bound to the restored conversation over the same holder/timers.
func windowRestartRig(t *testing.T, f *idleNudgeRig) *idleNudgeRig {
	t.Helper()
	f.h.restart()
	wait(t, "holder scan after restart", f.h.runner.rejoined)
	holder := f.h.holder(f.id)
	f.h.sync(f.id, holder)
	c := f.h.runner.conv(f.id)
	if c == nil {
		t.Fatal("conversation not restored after restart")
	}
	return &idleNudgeRig{h: f.h, c: c, id: f.id, holder: holder, timers: f.timers}
}

func failWindowEpochWrite(f *idleNudgeRig, fail *atomic.Bool, epoch int64) {
	f.c.do(func() {
		f.c.r.opts.beforeDurableWrite = func(rec Record) error {
			if fail.Load() && rec.CompactionEpoch == epoch {
				return errors.New("fixture compaction epoch write refused")
			}
			return nil
		}
	})
}

func failWindowResetWrite(f *idleNudgeRig, fail *atomic.Bool, seq uint64) {
	f.c.do(func() {
		f.c.r.opts.beforeDurableWrite = func(rec Record) error {
			if fail.Load() && rec.CompactionResetSeq == seq {
				return errors.New("fixture compaction reset write refused")
			}
			return nil
		}
	})
}

func clearWindowWrites(f *idleNudgeRig) {
	f.c.do(func() { f.c.r.opts.beforeDurableWrite = nil })
}

// windowRunCompactBoundary drives one actual guarded compaction start/end
// through the fake holder, mirroring TestIdleCompactionNudgeCompactEndOpensWindow.
func windowRunCompactBoundary(t *testing.T, f *idleNudgeRig) {
	t.Helper()
	if result := f.h.runner.Compact(f.h.record(f.id).WSKey, "", nil); result.Status != "queued" {
		t.Fatal(result)
	}
	f.end(110_000)
	compactBoundary(f.h, f.id, f.holder)
}

func TestIdleNudgeWindowRecordT0RoundTrip(t *testing.T) {
	t.Parallel()
	zero, err := json.Marshal(Record{SchemaVersion: 1, ReplyID: "x", WSKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	var zeroMap map[string]any
	if err := json.Unmarshal(zero, &zeroMap); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"compaction_epoch", "idle_nudge_fired_epoch", "compaction_reset_seq", "compaction_reset_pending_seq"} {
		if _, ok := zeroMap[key]; ok {
			t.Errorf("zero Record marshaled %q: %s", key, zero)
		}
	}

	src := []byte(`{"schema_version":1,"reply_id":"x","ws_session_key":"k","compaction_epoch":3,"idle_nudge_fired_epoch":4,"compaction_reset_seq":5,"compaction_reset_pending_seq":6,"future_unknown_member":{"n":1}}`)
	var rec Record
	if err := json.Unmarshal(src, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.CompactionEpoch != 3 || rec.IdleNudgeFiredEpoch != 4 || rec.CompactionResetSeq != 5 || rec.CompactionResetPendingSeq != 6 {
		t.Fatalf("decoded epochs = %+v", rec)
	}
	// An older writer's read-modify-write retains the additive members and
	// any unknown top-level member alongside its own change.
	rec.SessionID = "sess-2"
	out, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	var round map[string]any
	if err := json.Unmarshal(out, &round); err != nil {
		t.Fatal(err)
	}
	if round["compaction_epoch"] != float64(3) || round["idle_nudge_fired_epoch"] != float64(4) ||
		round["compaction_reset_seq"] != float64(5) || round["compaction_reset_pending_seq"] != float64(6) {
		t.Fatalf("round-tripped epochs = %v", round)
	}
	if _, ok := round["future_unknown_member"]; !ok {
		t.Fatalf("unknown top-level member lost: %s", out)
	}

	// The reset sequence is in-memory delivery metadata only (json:"-").
	evOut, err := json.Marshal(wslive.Event{Kind: wslive.KindReset, ResetSeq: 9})
	if err != nil {
		t.Fatal(err)
	}
	var evMap map[string]any
	if err := json.Unmarshal(evOut, &evMap); err != nil {
		t.Fatal(err)
	}
	if _, ok := evMap["ResetSeq"]; ok {
		t.Fatalf("ResetSeq marshaled: %s", evOut)
	}
	if _, ok := evMap["reset_seq"]; ok {
		t.Fatalf("reset_seq marshaled: %s", evOut)
	}
	var ev wslive.Event
	if err := json.Unmarshal([]byte(`{"kind":"reset","reset_seq":9}`), &ev); err != nil {
		t.Fatal(err)
	}
	if ev.ResetSeq != 0 {
		t.Fatalf("wire reset_seq decoded to %d, want 0", ev.ResetSeq)
	}
}

func TestIdleNudgeWindowRestartPersistence(t *testing.T) {
	t.Parallel()
	f := newIdleNudgeRig(t)
	f.end(100_000)
	f.fire()
	waitWindowRecord(t, f.h, f.id, "fired marker persisted before restart", func(rec Record) bool {
		return rec.CompactionEpoch == 0 && rec.IdleNudgeFiredEpoch == 1
	})

	f2 := windowRestartRig(t, f)
	f2.c.do(func() {
		if !f2.c.idleNudgeWindowFired() || !f2.c.idleNudge.latched {
			t.Error("restored conversation lost fired-window suppression")
		}
	})
	f2.h.send(f2.id, "after restart real work")
	eventually(t, "post-restart turn running", func() bool { return f2.h.state(f2.id).Status == StatusRunning })
	f2.end(120_000)
	f2.assertArmed(false)
	// A stale timer expiry after restart dispatches nothing.
	f2.c.do(func() { f2.c.idleCompactionNudgeTimedOut() })
	if inputs := f2.h.userInputs(f2.holder); windowSuggestions(inputs) != 1 {
		t.Fatalf("restart revived idle nudge: %q", inputs)
	}
	waitWindowRecord(t, f2.h, f2.id, "fired marker unchanged after restart", func(rec Record) bool {
		return rec.CompactionEpoch == 0 && rec.IdleNudgeFiredEpoch == 1
	})
}

func TestIdleNudgeWindowZeroPostCutDeltaKeepsWindow(t *testing.T) {
	t.Parallel()
	f := newIdleNudgeRig(t)
	f.end(110_000)
	f.assertArmed(true)
	// A clean cut with no post-cut activity: the expiry must latch without
	// consuming the window's single nudge.
	f.c.do(func() {
		if err := wslive.AppendRing(filepath.Join(f.c.dir, "ring"), []wslive.RingEntry{{Kind: wslive.RingCompact}}); err != nil {
			t.Error(err)
		}
	})
	f.fire()
	if inputs := f.h.userInputs(f.holder); len(inputs) != 1 {
		t.Fatalf("zero-delta expiry dispatched: %q", inputs)
	}
	f.c.do(func() {
		if f.c.rec.CompactionEpoch != 0 || f.c.rec.IdleNudgeFiredEpoch != 0 {
			t.Error("zero-delta suppression consumed the window")
		}
		if !f.c.idleNudge.latched || f.c.idleNudge.eligibleForIdle {
			t.Error("zero-delta expiry did not latch this idle stretch")
		}
	})
	waitWindowRecord(t, f.h, f.id, "zero epoch persisted", func(rec Record) bool {
		return rec.CompactionEpoch == 0 && rec.IdleNudgeFiredEpoch == 0
	})

	// Real post-cut work grows back above threshold in the same window and
	// the single nudge remains available.
	f.h.send(f.id, "post-cut real work")
	eventually(t, "post-cut turn running", func() bool { return f.h.state(f.id).Status == StatusRunning })
	f.end(120_000)
	f.assertArmed(true)
	f.fire()
	if inputs := f.h.userInputs(f.holder); len(inputs) != 3 || windowSuggestions(inputs) != 1 {
		t.Fatalf("post-cut work did not earn the window nudge: %q", inputs)
	}
	waitWindowRecord(t, f.h, f.id, "window nudge consumed after real work", func(rec Record) bool {
		return rec.CompactionEpoch == 0 && rec.IdleNudgeFiredEpoch == 1
	})
}

func TestIdleNudgeWindowFailedCompactEndMultiBoundaryRetry(t *testing.T) {
	t.Parallel()
	f := newIdleNudgeRig(t)
	f.end(100_000)
	f.fire()
	waitWindowRecord(t, f.h, f.id, "fired marker persisted", func(rec Record) bool {
		return rec.CompactionEpoch == 0 && rec.IdleNudgeFiredEpoch == 1
	})

	var failEpoch atomic.Bool
	failEpoch.Store(true)
	failWindowEpochWrite(f, &failEpoch, 1)
	t.Cleanup(func() {
		failEpoch.Store(false)
		clearWindowWrites(f)
	})

	// First guarded CompactEnd: the epoch write is refused, so the prior
	// window and its suppression stand and no nudge may fire.
	windowRunCompactBoundary(t, f)
	f.c.do(func() {
		if f.c.rec.CompactionEpoch != 0 || f.c.rec.IdleNudgeFiredEpoch != 1 {
			t.Errorf("failed CompactEnd advanced epochs in RAM: %+v", f.c.rec)
		}
		if !f.c.idleNudge.boundaryBlocked || f.c.idleNudge.pendingEpochTarget != 1 {
			t.Errorf("failed CompactEnd did not stage pending boundary: %+v", f.c.idleNudge)
		}
	})
	waitWindowRecord(t, f.h, f.id, "failed epoch write not persisted", func(rec Record) bool {
		return rec.CompactionEpoch == 0 && rec.IdleNudgeFiredEpoch == 1
	})
	f.end(110_000) // Settled continuation; internal turns never retry.
	f.assertArmed(false)
	f.c.do(func() { f.c.idleCompactionNudgeTimedOut() })
	if inputs := f.h.userInputs(f.holder); windowSuggestions(inputs) != 1 {
		t.Fatalf("blocked boundary dispatched a nudge: %q", inputs)
	}

	// Second actual start/end stages one more increment on the pending
	// target: the commit advances the epoch by two in total, not one.
	failEpoch.Store(false)
	windowRunCompactBoundary(t, f)
	waitWindowRecord(t, f.h, f.id, "two boundaries persisted as +2", func(rec Record) bool {
		return rec.CompactionEpoch == 2 && rec.IdleNudgeFiredEpoch == 1
	})
	f.c.do(func() {
		if f.c.idleNudge.boundaryBlocked || f.c.idleNudge.pendingEpochTarget != 0 {
			t.Errorf("committed boundary stayed pending: %+v", f.c.idleNudge)
		}
	})
	f.end(110_000) // Settle the second continuation.
	f.h.send(f.id, "real work in new window")
	eventually(t, "new window turn running", func() bool { return f.h.state(f.id).Status == StatusRunning })
	f.end(120_000)
	f.assertArmed(true)
	f.fire()
	if inputs := f.h.userInputs(f.holder); len(inputs) != 7 || windowSuggestions(inputs) != 2 {
		t.Fatalf("new window did not earn exactly one nudge: %q", inputs)
	}
	waitWindowRecord(t, f.h, f.id, "new window fired marker persisted", func(rec Record) bool {
		return rec.CompactionEpoch == 2 && rec.IdleNudgeFiredEpoch == 3
	})

	// A duplicate CompactEnd with no intervening start is guarded out.
	f.h.holders.out(f.holder, `{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"manual"}}`)
	f.h.sync(f.id, f.holder)
	f.c.do(func() {
		if f.c.rec.CompactionEpoch != 2 {
			t.Errorf("duplicate CompactEnd advanced epoch to %d", f.c.rec.CompactionEpoch)
		}
	})
}

func TestIdleNudgeWindowFailedAbandonedCompactionKeepsEpoch(t *testing.T) {
	t.Parallel()
	f := newIdleNudgeRig(t)
	f.end(100_000)
	f.fire()
	if result := f.h.runner.Compact(f.h.record(f.id).WSKey, "", nil); result.Status != "queued" {
		t.Fatal(result)
	}
	f.end(110_000)
	if got := f.h.userInputs(f.holder); len(got) < 3 || got[2] != "/compact" {
		t.Fatalf("native compaction missing: %q", got)
	}
	f.h.holders.out(f.holder,
		`{"type":"system","subtype":"status","status":"compacting"}`,
		`{"type":"system","subtype":"status","status":null,"compact_result":"failed","compact_error":"fixture compaction failed"}`,
		resultLine(), stateLine(HarnessIdle))
	f.h.sync(f.id, f.holder)
	f.h.quiesce(f.id)
	f.c.do(func() {
		if f.c.compacting {
			t.Error("failed compaction left compacting set")
		}
		if f.c.rec.CompactionEpoch != 0 || f.c.rec.IdleNudgeFiredEpoch != 1 {
			t.Errorf("failed compaction advanced epochs: %+v", f.c.rec)
		}
		if !f.c.idleNudge.latched {
			t.Error("failed compaction cleared fired-window latch")
		}
	})
	waitWindowRecord(t, f.h, f.id, "failed compaction kept epoch", func(rec Record) bool {
		return rec.CompactionEpoch == 0 && rec.IdleNudgeFiredEpoch == 1
	})

	f.h.send(f.id, "real work after failed compaction")
	eventually(t, "post-failure turn running", func() bool { return f.h.state(f.id).Status == StatusRunning })
	f.end(120_000)
	f.assertArmed(false)
	f.c.do(func() { f.c.idleCompactionNudgeTimedOut() })
	if inputs := f.h.userInputs(f.holder); windowSuggestions(inputs) != 1 {
		t.Fatalf("failed compaction rearmed idle nudge: %q", inputs)
	}
}

func TestIdleNudgeWindowLiveResetDedup(t *testing.T) {
	t.Parallel()
	f := newIdleNudgeRig(t)
	f.end(100_000)
	f.assertArmed(true)

	f.c.do(func() {
		// Unknown/source-less reset (seq 0): never advances, never clears.
		f.c.apply(wslive.Event{Kind: wslive.KindReset})
		if f.c.rec.CompactionEpoch != 0 || f.c.rec.CompactionResetSeq != 0 {
			t.Error("source-less reset advanced epoch")
		}
		if f.c.idleNudge.timerC == nil || !f.c.idleNudge.snapshotValid {
			t.Error("source-less reset cleared idle state")
		}
		// Genuine source-assigned reset minted at the reset operation.
		if err := f.c.update(func(rec *Record) { rec.CompactionResetPendingSeq = 7 }); err != nil {
			t.Error(err)
		}
		f.c.apply(wslive.Event{Kind: wslive.KindReset, ResetSeq: 7})
		if f.c.rec.CompactionEpoch != 1 || f.c.rec.CompactionResetSeq != 7 || f.c.rec.CompactionResetPendingSeq != 0 {
			t.Errorf("genuine reset epochs = epoch=%d seq=%d pending=%d",
				f.c.rec.CompactionEpoch, f.c.rec.CompactionResetSeq, f.c.rec.CompactionResetPendingSeq)
		}
		if f.c.idleNudge.snapshotValid || f.c.idleNudge.latched || f.c.idleNudge.timerC != nil {
			t.Error("genuine reset retained idle state")
		}
		// Duplicate and stale deliveries are idempotent.
		f.c.apply(wslive.Event{Kind: wslive.KindReset, ResetSeq: 7})
		f.c.apply(wslive.Event{Kind: wslive.KindReset, ResetSeq: 3})
		f.c.apply(wslive.Event{Kind: wslive.KindReset})
		if f.c.rec.CompactionEpoch != 1 || f.c.rec.CompactionResetSeq != 7 {
			t.Error("duplicate reset re-advanced epoch")
		}
	})
	waitWindowRecord(t, f.h, f.id, "reset identity and epoch persisted together", func(rec Record) bool {
		return rec.CompactionEpoch == 1 && rec.CompactionResetSeq == 7 && rec.CompactionResetPendingSeq == 0
	})

	// The fresh window earns exactly one nudge.
	f.h.send(f.id, "real work after reset")
	eventually(t, "post-reset turn running", func() bool { return f.h.state(f.id).Status == StatusRunning })
	f.end(120_000)
	f.assertArmed(true)
	f.fire()
	if inputs := f.h.userInputs(f.holder); windowSuggestions(inputs) != 1 {
		t.Fatalf("reset window did not earn one nudge: %q", inputs)
	}
	waitWindowRecord(t, f.h, f.id, "reset window fired marker persisted", func(rec Record) bool {
		return rec.CompactionEpoch == 1 && rec.IdleNudgeFiredEpoch == 2 && rec.CompactionResetSeq == 7
	})
}

func TestIdleNudgeWindowResetWriteFailurePendingNotDropped(t *testing.T) {
	t.Parallel()
	f := newIdleNudgeRig(t)
	f.end(100_000)
	f.fire()
	waitWindowRecord(t, f.h, f.id, "fired marker persisted", func(rec Record) bool {
		return rec.CompactionEpoch == 0 && rec.IdleNudgeFiredEpoch == 1
	})
	f.c.do(func() {
		if err := f.c.update(func(rec *Record) { rec.CompactionResetPendingSeq = 12 }); err != nil {
			t.Error(err)
		}
	})

	var failReset atomic.Bool
	failReset.Store(true)
	failWindowResetWrite(f, &failReset, 12)
	t.Cleanup(func() {
		failReset.Store(false)
		clearWindowWrites(f)
	})

	// The source-assigned boundary commits identity and epoch together;
	// the refused write keeps both uncommitted and the boundary blocked.
	f.c.do(func() { f.c.apply(wslive.Event{Kind: wslive.KindReset, ResetSeq: 12}) })
	f.c.do(func() {
		if f.c.rec.CompactionEpoch != 0 || f.c.rec.CompactionResetSeq != 0 {
			t.Errorf("failed reset write advanced RAM epochs: %+v", f.c.rec)
		}
		if !f.c.idleNudge.boundaryBlocked || f.c.idleNudge.pendingResetSeq != 12 || f.c.idleNudge.pendingEpochTarget != 1 {
			t.Errorf("failed reset did not stage pending boundary: %+v", f.c.idleNudge)
		}
	})
	waitWindowRecord(t, f.h, f.id, "pending reset survives refused write", func(rec Record) bool {
		return rec.CompactionEpoch == 0 && rec.CompactionResetSeq == 0 && rec.CompactionResetPendingSeq == 12
	})

	// A delayed older delivery must not drop or regress the newer pending
	// reset, and a stale expiry dispatches nothing while blocked.
	f.c.do(func() {
		f.c.apply(wslive.Event{Kind: wslive.KindReset, ResetSeq: 11})
		f.c.idleCompactionNudgeTimedOut()
		if !f.c.idleNudge.boundaryBlocked || f.c.idleNudge.pendingResetSeq != 12 {
			t.Errorf("delayed older reset dropped newer pending: %+v", f.c.idleNudge)
		}
	})
	if inputs := f.h.userInputs(f.holder); windowSuggestions(inputs) != 1 {
		t.Fatalf("blocked reset dispatched a nudge: %q", inputs)
	}

	// Redelivery of the same source identity retries that boundary only.
	failReset.Store(false)
	f.c.do(func() { f.c.apply(wslive.Event{Kind: wslive.KindReset, ResetSeq: 12}) })
	waitWindowRecord(t, f.h, f.id, "reset retry persisted", func(rec Record) bool {
		return rec.CompactionEpoch == 1 && rec.CompactionResetSeq == 12 && rec.CompactionResetPendingSeq == 0 && rec.IdleNudgeFiredEpoch == 1
	})
	f.c.do(func() {
		f.c.apply(wslive.Event{Kind: wslive.KindReset, ResetSeq: 12})
		f.c.apply(wslive.Event{Kind: wslive.KindReset, ResetSeq: 11})
		if f.c.rec.CompactionEpoch != 1 || f.c.rec.CompactionResetSeq != 12 {
			t.Error("committed reset redelivery re-advanced epoch")
		}
	})
}

func TestIdleNudgeWindowReplayAndDuplicateBoundaries(t *testing.T) {
	t.Parallel()
	f := newIdleNudgeRig(t)
	f.end(100_000)
	f.fire()
	waitWindowRecord(t, f.h, f.id, "fired marker persisted", func(rec Record) bool {
		return rec.CompactionEpoch == 0 && rec.IdleNudgeFiredEpoch == 1
	})

	f.c.doT(t, func(failf func(string, ...any)) {
		c := f.c
		c.replaying = true
		// Quiet historical replay of a compaction and a reset.
		c.handle(Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart}, Replay: true})
		c.handle(Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd}, Replay: true})
		c.handle(Event{Live: &wslive.Event{Kind: wslive.KindReset, ResetSeq: 9}, Replay: true})
		// Non-quiet replay: live-shaped events arriving while replaying.
		c.handle(Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart}})
		c.handle(Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd}})
		c.handle(Event{Live: &wslive.Event{Kind: wslive.KindReset, ResetSeq: 10}})
		c.replaying = false
		if c.rec.CompactionEpoch != 0 || c.rec.IdleNudgeFiredEpoch != 1 || c.rec.CompactionResetSeq != 0 {
			failf("replay advanced epochs: epoch=%d fired=%d seq=%d",
				c.rec.CompactionEpoch, c.rec.IdleNudgeFiredEpoch, c.rec.CompactionResetSeq)
		}
		if c.idleNudge.boundaryBlocked || c.idleNudge.pendingEpochTarget != 0 || c.idleNudge.pendingResetSeq != 0 {
			failf("replay staged a pending boundary: %+v", c.idleNudge)
		}
	})
	f.h.quiesce(f.id)
	waitWindowRecord(t, f.h, f.id, "replay persisted nothing", func(rec Record) bool {
		return rec.CompactionEpoch == 0 && rec.IdleNudgeFiredEpoch == 1 && rec.CompactionResetSeq == 0
	})

	// Replay consumed neither identity: the first live delivery of seq 9
	// commits exactly once, and redelivery is a no-op.
	f.c.do(func() {
		f.c.apply(wslive.Event{Kind: wslive.KindReset, ResetSeq: 9})
		if f.c.rec.CompactionEpoch != 1 || f.c.rec.CompactionResetSeq != 9 {
			t.Errorf("live reset after replay = epoch=%d seq=%d", f.c.rec.CompactionEpoch, f.c.rec.CompactionResetSeq)
		}
		f.c.apply(wslive.Event{Kind: wslive.KindReset, ResetSeq: 9})
		if f.c.rec.CompactionEpoch != 1 {
			t.Error("live reset redelivery re-advanced epoch")
		}
	})
	waitWindowRecord(t, f.h, f.id, "live reset after replay persisted", func(rec Record) bool {
		return rec.CompactionEpoch == 1 && rec.CompactionResetSeq == 9 && rec.IdleNudgeFiredEpoch == 1
	})
}

func TestIdleNudgeWindowSourceResetRetryAfterRestart(t *testing.T) {
	t.Parallel()
	f := newIdleNudgeRig(t)
	f.end(100_000)
	f.fire()
	waitWindowRecord(t, f.h, f.id, "fired marker persisted", func(rec Record) bool {
		return rec.CompactionEpoch == 0 && rec.IdleNudgeFiredEpoch == 1
	})
	// The reset source minted seq 5 into the record; its epoch commit has
	// not landed yet when the daemon restarts.
	f.c.do(func() {
		if err := f.c.update(func(rec *Record) { rec.CompactionResetPendingSeq = 5 }); err != nil {
			t.Error(err)
		}
	})

	f2 := windowRestartRig(t, f)
	f2.c.do(func() {
		if !f2.c.idleNudge.boundaryBlocked || f2.c.idleNudge.pendingResetSeq != 5 || f2.c.idleNudge.pendingEpochTarget != 1 {
			t.Errorf("restored pending reset not staged: %+v", f2.c.idleNudge)
		}
		if f2.c.rec.CompactionEpoch != 0 || f2.c.rec.CompactionResetSeq != 0 {
			t.Error("restore advanced epoch before retry")
		}
	})
	waitWindowRecord(t, f2.h, f2.id, "pending reset survives restart uncommitted", func(rec Record) bool {
		return rec.CompactionEpoch == 0 && rec.CompactionResetSeq == 0 && rec.CompactionResetPendingSeq == 5
	})

	// Real work's turn end retries the same source identity (never a
	// freshly minted one) and opens the fresh window.
	f2.h.send(f2.id, "after restart real work")
	eventually(t, "post-restart turn running", func() bool { return f2.h.state(f2.id).Status == StatusRunning })
	f2.end(120_000)
	waitWindowRecord(t, f2.h, f2.id, "source reset retry persisted", func(rec Record) bool {
		return rec.CompactionEpoch == 1 && rec.CompactionResetSeq == 5 && rec.CompactionResetPendingSeq == 0 && rec.IdleNudgeFiredEpoch == 1
	})
	f2.assertArmed(true)
	f2.fire()
	if inputs := f2.h.userInputs(f2.holder); windowSuggestions(inputs) != 2 {
		t.Fatalf("retried reset window did not earn its nudge: %q", inputs)
	}
	waitWindowRecord(t, f2.h, f2.id, "fresh window fired marker persisted", func(rec Record) bool {
		return rec.CompactionEpoch == 1 && rec.IdleNudgeFiredEpoch == 2 && rec.CompactionResetSeq == 5
	})

	// Duplicate delivery after restart stays idempotent.
	f2.c.do(func() {
		f2.c.apply(wslive.Event{Kind: wslive.KindReset, ResetSeq: 5})
		if f2.c.rec.CompactionEpoch != 1 || f2.c.rec.CompactionResetSeq != 5 {
			t.Error("post-restart duplicate reset re-advanced epoch")
		}
	})
}
