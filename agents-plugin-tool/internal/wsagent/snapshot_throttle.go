package wsagent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"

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
	snap := w.st.Snapshot(now.UnixMilli())
	w.publishSnapshot(snap)
	if w.diskHold {
		// Pending output-rate evidence waits too: it goes with the first
		// write after the hold.
		return false
	}
	disk := snap.ForDisk()
	disk.UpdatedAt = 0
	content, err := json.Marshal(disk)
	if err == nil && w.shouldSkipDiskSnapshot(mode, now, content) {
		if w.currentSlot() == nil {
			if bytes.Equal(content, w.lastSnapshot) && w.pendingOutputRate == nil {
				w.streamPending = false
			} else if mode == snapshotFlushStream {
				w.streamPending = true
			}
		}
		return false
	}
	var raw []byte
	if err == nil {
		disk.UpdatedAt = snap.UpdatedAt
		// The covered holder record is not part of content: a write the
		// content skips keeps an older, smaller coverage, which only keeps
		// more rebuilt rows on a rejoin.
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
		raw, err = json.Marshal(disk)
	}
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
			w.lastSnapshot, w.lastDiskAt, w.streamPending = content, now, false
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

func (w *liveWriter) shouldSkipDiskSnapshot(mode snapshotFlushMode, now time.Time, content []byte) bool {
	if mode == snapshotFlushClose {
		return false
	}
	unchanged := bytes.Equal(content, w.lastSnapshot) && w.pendingOutputRate == nil
	if w.currentSlot() != nil {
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
