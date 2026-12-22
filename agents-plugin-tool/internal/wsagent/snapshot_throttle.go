package wsagent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
)

// fileSnapshotThrottle bounds disk snapshot rewrites during non-ring,
// non-turn-end file-only streaming (no hosted slot).
const fileSnapshotThrottle = time.Second

type snapshotFlushMode uint8

const (
	snapshotFlushImmediate snapshotFlushMode = iota
	snapshotFlushStream
	snapshotFlushHeartbeat
	snapshotFlushForce
	snapshotFlushClose
)

// streamSnapshotEvent reports whether ev is a high-frequency streaming delta
// whose file-only disk snapshot writes may be throttled (unlike structural
// transitions such as subagent lifecycle rows, permission prompts, or turn
// boundaries).
func streamSnapshotEvent(ev wslive.Event) bool {
	return ev.Kind == wslive.KindTurnStart ||
		ev.Kind == wslive.KindReply ||
		ev.Kind == wslive.KindStatus ||
		(ev.Kind == wslive.KindAgent && (ev.AgentID == "" || len(ev.Batches) > 0))
}

// setWorkflowMode installs the lead launch-pin projection in the live
// state and marks the snapshot disk-dirty. Callers flush at their
// boundary: settleWorkflowModeState publishes immediately except at
// registration, where startRegistration's own writeSnapshot carries it,
// so an idle config-only change reaches the slot/disk from the refresh
// itself rather than waiting for unrelated turn I/O. Loop-owned like
// every liveWriter mutator.
func (w *liveWriter) setWorkflowMode(applied, effective string, stale, fallback bool) bool {
	if w == nil || w.st == nil || !w.st.SetWorkflowMode(applied, effective, stale, fallback) {
		return false
	}
	w.stateRev++
	return true
}

func (w *liveWriter) isDiskDirty() bool {
	return w.stateRev != w.diskRev || w.pendingOutputRate != nil
}

func (w *liveWriter) marshalDiskSnapshot(disk wslive.Snapshot) ([]byte, error) {
	if w.marshalSnapshot != nil {
		return w.marshalSnapshot(disk)
	}
	return json.Marshal(disk)
}

func (w *liveWriter) flushSnapshot(mode snapshotFlushMode) bool {
	if w.batch {
		// The batch's closing write goes instead (endBatch).
		w.batchChanged = true
		return false
	}
	if w.beforeSnapshot != nil {
		w.beforeSnapshot()
	}
	now := w.now()
	slot := w.currentSlot()
	hosted := slot != nil
	var snap wslive.Snapshot
	hasSnap := false
	if hosted {
		snap = w.st.Snapshot(now.UnixMilli())
		hasSnap = true
		w.publishSnapshotToSlot(slot, snap)
	}
	if w.diskHold {
		// Pending output-rate evidence waits too: it goes with the first
		// write after the hold.
		return false
	}
	if w.shouldSkipDiskSnapshot(mode, now, hosted) {
		if !hosted {
			if !w.isDiskDirty() {
				w.streamPending = false
				w.stopStreamTimer()
			} else if mode == snapshotFlushStream {
				w.streamPending = true
				w.armStreamTimer(now)
			}
		}
		return false
	}
	if !hasSnap {
		snap = w.st.Snapshot(now.UnixMilli())
	}
	disk := snap.ForDisk()
	// The covered holder record is not part of dirty tracking: a write that
	// state dirty/throttle skips keeps an older, smaller coverage, which only
	// keeps more rebuilt rows on a rejoin.
	if w.coverage != nil {
		// A current writer always names its coverage: a known holder
		// with its seq, 0 included (no record applied yet), and no
		// holder as seq 0 with no holder ID, which covers no record of
		// any holder. Only absent coverage is a writer that predates it.
		id, seq := w.coverage()
		if id == "" {
			seq = 0
		}
		disk.HolderID, disk.HolderSeq = id, &seq
	}
	targetRev := w.stateRev
	raw, err := w.marshalDiskSnapshot(disk)
	wrote := false
	if err == nil {
		err = w.withOwner(func() error {
			// The extra file goes first: a snapshot that names coverage never
			// exists without it.
			if err := w.writeExtra(snap); err != nil {
				return err
			}
			if err := w.writeSnapshotFile(wslive.SnapshotPath(w.dir), raw, 0o644); err != nil {
				return err
			}
			wrote = true
			w.diskRev, w.lastDiskHost, w.lastDiskAt, w.streamPending = targetRev, disk.Host, now, false
			w.stopStreamTimer()
			if w.pendingOutputRate != nil {
				if err := w.outputRates.Append(w.pendingOutputRate); err != nil {
					return err
				}
				w.pendingOutputRate = nil
			}
			return nil
		})
	}
	if err != nil {
		fmt.Fprintf(w.log, "agent %s: snapshot write: %v\n", w.st.ReplyID(), err)
	}
	return wrote
}

func (w *liveWriter) shouldSkipDiskSnapshot(mode snapshotFlushMode, now time.Time, hosted bool) bool {
	if mode == snapshotFlushClose {
		return false
	}
	unchanged := !w.isDiskDirty()
	if hosted {
		if mode == snapshotFlushForce {
			return !w.lastDiskAt.IsZero() && unchanged
		}
		if w.pendingOutputRate != nil && w.lastDiskAt.IsZero() && mode != snapshotFlushHeartbeat {
			if err := w.withOwner(func() error {
				if err := w.outputRates.Append(w.pendingOutputRate); err != nil {
					return err
				}
				w.pendingOutputRate = nil
				return nil
			}); err != nil {
				fmt.Fprintf(w.log, "agent %s: output-rate write: %v\n", w.st.ReplyID(), err)
			}
			return true
		}
		elapsed := now.Sub(w.lastDiskAt)
		throttled := !w.lastDiskAt.IsZero() && elapsed >= 0 && elapsed < wslive.HeartbeatInterval
		return throttled || unchanged
	}
	switch mode {
	case snapshotFlushForce, snapshotFlushHeartbeat:
		return false
	case snapshotFlushStream:
		elapsed := now.Sub(w.lastDiskAt)
		throttled := !w.lastDiskAt.IsZero() && elapsed >= 0 && elapsed < fileSnapshotThrottle
		return throttled || unchanged
	default:
		return unchanged
	}
}

func (w *liveWriter) streamTimerC() <-chan time.Time {
	if w == nil || w.streamTimer == nil {
		return nil
	}
	return w.streamTimer.C
}

func (w *liveWriter) armStreamTimer(now time.Time) {
	if w.streamTimer != nil || w.lastDiskAt.IsZero() {
		return
	}
	rem := fileSnapshotThrottle - now.Sub(w.lastDiskAt)
	if rem <= 0 {
		return
	}
	w.streamTimer = time.NewTimer(rem)
}

func (w *liveWriter) stopStreamTimer() {
	if w.streamTimer != nil {
		w.streamTimer.Stop()
		w.streamTimer = nil
	}
}

// flushPendingStream flushes a file-only streaming delta whose trailing
// throttle window just expired, waking file-only readers when disk changed.
func (w *liveWriter) flushPendingStream() bool {
	w.stopStreamTimer()
	if !w.streamPending || w.currentSlot() != nil {
		return false
	}
	wrote := w.flushSnapshot(snapshotFlushImmediate)
	if wrote && w.wake != nil && w.currentSlot() == nil {
		w.wake()
	}
	return wrote
}

// write writes what an applied change of kind brought; a refused one (err)
// is logged and dropped.
func (w *liveWriter) write(res wslive.Result, err error, kind string, coalesceTurnEnd bool) bool {
	return w.writeWithStream(res, err, kind, coalesceTurnEnd, false)
}

func (w *liveWriter) writeWithStream(res wslive.Result, err error, kind string, coalesceTurnEnd, stream bool) bool {
	if err != nil {
		fmt.Fprintf(w.log, "agent %s: drop %s event: %v\n", w.st.ReplyID(), kind, err)
		return false
	}
	w.writeObserved(res.Observed)
	w.holdOutputRate(res.OutputRate)
	ringAppended := false
	if len(res.Ring) > 0 {
		w.clearRingRetry()
		entries := append(w.unwritten, res.Ring...)
		w.unwritten = nil
		n := 0
		attempted := false
		err := w.withOwner(func() error {
			// Even a partial append fences replay of the committed prefix.
			w.ringDirty = true
			attempted = true
			var err error
			n, err = w.appendRing(wslive.RingDir(w.dir), entries)
			return err
		})
		if err != nil {
			// A refused owner leaves the whole tool suffix pending, just as
			// MCP does. Never write it outside a later successful owner fence.
			for _, entry := range entries[n:] {
				if entry.Kind == wslive.RingTools {
					w.unwritten = append(w.unwritten, entry)
				}
			}
			const retryCap = 256
			if dropped := len(w.unwritten) - retryCap; dropped > 0 {
				w.unwritten = append([]wslive.RingEntry(nil), w.unwritten[dropped:]...)
				fmt.Fprintf(w.log, "agent %s: ring retry dropped: %d\n", w.st.ReplyID(), dropped)
			}
			fmt.Fprintf(w.log, "agent %s: ring write: %v\n", w.st.ReplyID(), err)
		}
		if err != nil && len(w.unwritten) > 0 {
			w.cancelRingRetry = wslive.RegisterRingRetry(wslive.RingDir(w.dir), func() error {
				// A refused ownership attempt has not advanced the loop's
				// replay fence. Leave that retry to the writer's next intake.
				if !attempted {
					return err
				}
				return w.flushRingRetry()
			})
		}
		ringAppended = n > 0
	}
	if !res.Changed && len(res.Ring) == 0 {
		return false
	}
	w.stateRev++
	if w.batch {
		w.batchChanged = true
		w.batchWake = w.batchWake || ringAppended
		return true
	}
	if coalesceTurnEnd {
		if slot := w.currentSlot(); slot != nil {
			w.publishSnapshotToSlot(slot, w.st.Snapshot(w.now().UnixMilli()))
		}
		return true
	}
	wrote := false
	if kind == wslive.KindTurnEnd {
		wrote = w.forceSnapshot()
	} else if !ringAppended && stream {
		wrote = w.writeStreamSnapshot()
	} else {
		wrote = w.writeSnapshot()
	}
	// A file-only reader must see the new snapshot before its ring wake;
	// there is no later Publish wake on that path to correct an early read.
	if w.wake != nil && (ringAppended || (w.currentSlot() == nil && wrote)) {
		w.wake()
	}
	return true
}

// setAdapterQuiet changes the snapshot's adapter name in memory without writing
// immediately; the change reaches disk on the next snapshot flush.
func (w *liveWriter) setAdapterQuiet(name string) {
	if w.st.SetAdapter(name) {
		w.stateRev++
	}
}

// setAdapter changes the snapshot's adapter name ("" for a closed
// conversation, so the page's composer refuses input) and writes it.
func (w *liveWriter) setAdapter(name string) {
	w.setAdapterQuiet(name)
	w.writeSnapshot()
}

func (w *liveWriter) writeObserved(records []wslive.ObservedRecord) {
	if err := w.observedLog.Append(records); err != nil {
		fmt.Fprintf(w.log, "agent %s: model evidence write: %v\n", w.st.ReplyID(), err)
	}
}

func (w *liveWriter) holdOutputRate(rate *wslive.OutputRate) {
	if rate == nil {
		return
	}
	copy := *rate
	w.pendingOutputRate = &copy
}

func (w *liveWriter) writeSnapshot() bool { return w.flushSnapshot(snapshotFlushImmediate) }

func (w *liveWriter) writeStreamSnapshot() bool { return w.flushSnapshot(snapshotFlushStream) }

// Only file-only writers need a disk heartbeat. Hosted liveness stays in RAM.
func (w *liveWriter) heartbeatSnapshot() bool {
	hadPending := w.streamPending
	wrote := w.flushSnapshot(snapshotFlushHeartbeat)
	if wrote && hadPending && w.wake != nil && w.currentSlot() == nil {
		w.wake()
	}
	return wrote
}

// Turn end is a recovery boundary, even inside the disk interval.
func (w *liveWriter) forceSnapshot() bool { return w.flushSnapshot(snapshotFlushForce) }

// writeExtra writes the session's extra file (wslive.SnapshotExtra) when its
// content differs from what the file holds: the coverage mark with a
// coverage writer's first recovery write, and the scale of the rows snap
// shows finished when that set or a scale in it changed. Running rows change
// nothing in it, so a heartbeat or a turn never rewrites the file.
func (w *liveWriter) writeExtra(snap wslive.Snapshot) error {
	extra := wslive.SnapshotExtra{Coverage: w.coverage != nil || w.extra.Coverage, Agents: wslive.AgentScales(snap.Agents)}
	if !extra.Coverage && len(extra.Agents) == 0 && w.extraDisk == nil {
		return nil
	}
	raw, err := json.Marshal(extra)
	if err != nil || bytes.Equal(raw, w.extraDisk) {
		return err
	}
	if err := w.writeSnapshotFile(wslive.SnapshotExtraPath(w.dir), raw, 0o644); err != nil {
		return err
	}
	w.extra, w.extraDisk = extra, raw
	return nil
}

func (w *liveWriter) currentSlot() wsdashboard.HostedSlot {
	w.slotMu.Lock()
	slot := w.slot
	w.slotMu.Unlock()
	return slot
}

func (w *liveWriter) setSlot(slot wsdashboard.HostedSlot) {
	w.slotMu.Lock()
	w.slot = slot
	w.slotMu.Unlock()
	if slot != nil {
		w.stopStreamTimer()
		w.streamPending = false
	}
}

// publishSnapshot retains the full projection only in the daemon's live slot.
// Hold the registration/conversation fence, not the slot mutex: Publish owns it.
func (w *liveWriter) publishSnapshot(snap wslive.Snapshot) {
	slot := w.currentSlot()
	if slot == nil {
		return
	}
	w.publishSnapshotToSlot(slot, snap)
}

func (w *liveWriter) publishSnapshotToSlot(slot wsdashboard.HostedSlot, snap wslive.Snapshot) {
	if w.owner != nil {
		release, ok := w.owner()
		if !ok {
			return
		}
		defer release()
	}
	slot.Publish(snap)
}

func (w *liveWriter) closeSlot() {
	releaseOrder := wslive.LockRingOrder(wslive.RingDir(w.dir))
	w.clearRingRetry()
	releaseOrder()
	w.stopStreamTimer()
	defer func() {
		_ = w.outputRates.Close()
		_ = w.observedLog.Close()
	}()
	slot := w.currentSlot()
	if slot == nil {
		if w.streamPending && w.flushSnapshot(snapshotFlushClose) && w.wake != nil {
			w.wake()
		}
		return
	}
	if w.owner != nil {
		w.flushSummaries()
	}
	w.flushSnapshot(snapshotFlushClose)
	if w.owner != nil {
		w.summaryStore().SetWake(nil)
	}
	w.setSlot(nil)
	slot.Close()
}

// These helpers run under the shared ring order fence, including external
// drains. They touch no reducer or loop-owned snapshot/cursor state.
func (w *liveWriter) clearRingRetry() {
	if w.cancelRingRetry != nil {
		w.cancelRingRetry()
		w.cancelRingRetry = nil
	}
}

func (w *liveWriter) flushRingRetry() error {
	n := 0
	err := w.withOwner(func() error {
		var err error
		n, err = w.appendRing(wslive.RingDir(w.dir), w.unwritten)
		return err
	})
	w.unwritten = w.unwritten[n:]
	if len(w.unwritten) == 0 {
		w.unwritten = nil
		w.clearRingRetry()
	}
	if n > 0 {
		if slot := w.currentSlot(); slot != nil {
			slot.RingAppended()
		} else if w.wake != nil {
			w.wake()
		}
	}
	return err
}

// flushTools is the recovery boundary for completions not followed by TurnEnd.
// Take the same fence as intake before touching either reducer or retry state.
func (w *liveWriter) flushTools() {
	dir := wslive.RingDir(w.dir)
	release := wslive.LockRingOrder(dir)
	defer release()
	if ring := w.st.FlushTools(); len(ring) > 0 {
		w.write(wslive.Result{Ring: ring}, nil, wslive.RingTools, false)
	} else if err := wslive.FlushRingRetry(dir); err != nil {
		fmt.Fprintf(w.log, "agent %s: recovery ring retry: %v\n", w.st.ReplyID(), err)
	}
}
