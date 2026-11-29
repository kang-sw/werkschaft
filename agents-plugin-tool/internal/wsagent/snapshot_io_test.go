package wsagent

import (
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestSnapshotBurstAtomicWriteCounts(t *testing.T) {
	for _, hosted := range []bool{false, true} {
		t.Run(fmt.Sprintf("hosted=%v", hosted), func(t *testing.T) {
			now := time.Unix(1000, 0)
			w := newLiveWriter(t.TempDir(), "counted", "pi", func() time.Time { return now }, io.Discard)
			if hosted {
				w.slot = &idleSnapshotSlot{}
			}
			writes := 0
			w.writeSnapshotFile = func(path string, raw []byte, mode os.FileMode) error {
				writes++
				return writeFileAtomic(path, raw, mode)
			}
			w.writeSnapshot()
			wakes := 0
			w.wake = func() { wakes++ }
			w.apply(wslive.Event{Kind: wslive.KindTurnStart})
			for i := range 200 {
				if i > 0 {
					now = now.Add(10 * time.Millisecond)
				}
				w.apply(wslive.Event{Kind: wslive.KindReply, Text: fmt.Sprintf("delta %d", i)})
			}
			want := 2 // initial + 1s stream flush at 1001.000s; delta 199 at 1001.990s stays throttled
			if hosted {
				want = 1
			}
			if writes != want || (!hosted && writes > 4) {
				t.Fatalf("stream atomic writes=%d, want %d (<= 4 for file-only)", writes, want)
			}
			if !hosted {
				if wakes != 1 {
					t.Fatalf("file-only wakes=%d during burst, want 1 (skipped writes must not wake)", wakes)
				}
				if !w.streamPending {
					t.Fatal("trailing throttled delta did not set streamPending")
				}
			} else if w.slot.(*idleSnapshotSlot).snapshot.Lead.Reply == nil || w.slot.(*idleSnapshotSlot).snapshot.Lead.Reply.Text != "delta 199" {
				t.Fatal("disk throttle delayed RAM publication")
			}
			now = now.Add(wslive.HeartbeatInterval)
			w.heartbeatSnapshot()
			if writes != want+1 {
				t.Fatalf("changed heartbeat atomic writes=%d, want %d", writes, want+1)
			}
			if !hosted {
				if wakes != 2 || w.streamPending {
					t.Fatalf("heartbeat flushing streamPending: wakes=%d (want 2) streamPending=%v", wakes, w.streamPending)
				}
				if snap, err := wslive.ReadSnapshot(wslive.SnapshotPath(w.dir)); err != nil || snap.Lead.Reply == nil || snap.Lead.Reply.Text != "delta 199" {
					t.Fatalf("heartbeat did not flush trailing delta: %+v, %v", snap, err)
				}
			}
			w.apply(wslive.Event{Kind: wslive.KindTurnEnd})
			if writes != want+2 {
				t.Fatalf("turn end did not flush inside the disk interval: %d", writes)
			}
			if !hosted && wakes != 3 {
				t.Fatalf("turn end wake=%d, want 3", wakes)
			}
			// Stream a trailing throttled delta right before shutdown; closeSlot
			// must flush it on both file-only (via streamPending) and hosted writers.
			w.apply(wslive.Event{Kind: wslive.KindTurnStart})
			now = now.Add(10 * time.Millisecond)
			w.apply(wslive.Event{Kind: wslive.KindReply, Text: "trailing delta"})
			if writes != want+2 {
				t.Fatalf("trailing delta was not throttled: writes=%d, want %d", writes, want+2)
			}
			if !hosted && (wakes != 3 || !w.streamPending) {
				t.Fatalf("throttled trailing delta woke or dropped pending: wakes=%d pending=%v", wakes, w.streamPending)
			}
			beforeClose := writes
			w.closeSlot()
			if writes != beforeClose+1 {
				t.Fatalf("close writes=%d, want 1", writes-beforeClose)
			}
			if !hosted && (wakes != 4 || w.streamPending) {
				t.Fatalf("closeSlot file-only wake=%d (want 4) pending=%v", wakes, w.streamPending)
			}
			snap, err := wslive.ReadSnapshot(wslive.SnapshotPath(w.dir))
			if err != nil || snap.Lead.Reply == nil || snap.Lead.Reply.Text != "trailing delta" {
				t.Fatalf("close projection = %+v, %v", snap, err)
			}
			t.Logf("200 streamed deltas: %d snapshot replacements (hosted=%v)", want, hosted)
		})
	}
}

func TestHostedSnapshotFailedFlushRetriesWithoutAdvancingClock(t *testing.T) {
	now := time.Unix(1000, 0)
	w := newLiveWriter(t.TempDir(), "retry", "pi", func() time.Time { return now }, io.Discard)
	w.slot = &idleSnapshotSlot{}
	w.writeSnapshot()
	last := w.lastDiskAt
	now = now.Add(wslive.HeartbeatInterval)
	writes, fail := 0, true
	w.writeSnapshotFile = func(path string, raw []byte, mode os.FileMode) error {
		writes++
		if fail {
			return fmt.Errorf("injected write failure")
		}
		return writeFileAtomic(path, raw, mode)
	}
	w.setAdapter("claude")
	if writes != 1 || w.lastDiskAt != last {
		t.Fatal("failed write advanced the disk clock")
	}
	fail = false
	w.writeSnapshot()
	w.writeSnapshot()
	if writes != 2 || w.lastDiskAt != now {
		t.Fatalf("failed change must retry once then deduplicate: writes=%d", writes)
	}
}

func TestFileOnlyRingWakeFollowsSnapshotWrite(t *testing.T) {
	w := newLiveWriter(t.TempDir(), "wake", "pi", time.Now, io.Discard)
	w.apply(wslive.Event{Kind: wslive.KindTurnStart})
	w.apply(wslive.Event{Kind: wslive.KindReply, Text: "streaming"})
	wakes := 0
	w.wake = func() {
		wakes++
		snap, err := wslive.ReadSnapshot(wslive.SnapshotPath(w.dir))
		if err != nil || snap.Lead.Reply != nil {
			t.Fatalf("ring wake raced ahead of the finished snapshot: %+v, %v", snap, err)
		}
		ring, err := wslive.ReadRing(wslive.RingDir(w.dir))
		if err != nil || len(ring) != 1 || ring[0].Text != "finished" {
			t.Fatalf("ring wake preceded the append: %+v, %v", ring, err)
		}
	}
	w.apply(wslive.Event{Kind: wslive.KindReply, Text: "finished", Final: true})
	if wakes != 1 {
		t.Fatalf("ring wakes=%d, want 1", wakes)
	}
}

func TestHostedForceSnapshotDeduplicatesUnchangedContent(t *testing.T) {
	now := time.Unix(1000, 0)
	w := newLiveWriter(t.TempDir(), "force-dedup", "pi", func() time.Time { return now }, io.Discard)
	w.slot = &idleSnapshotSlot{}
	writes := 0
	w.writeSnapshotFile = func(path string, raw []byte, mode os.FileMode) error {
		writes++
		return writeFileAtomic(path, raw, mode)
	}
	w.writeSnapshot()
	if writes != 1 {
		t.Fatalf("initial writes=%d, want 1", writes)
	}
	w.apply(wslive.Event{Kind: wslive.KindTurnStart})
	w.apply(wslive.Event{Kind: wslive.KindReply, Text: "done", Final: true})
	w.apply(wslive.Event{Kind: wslive.KindTurnEnd})
	if writes != 2 {
		t.Fatalf("turn-end writes=%d, want 2", writes)
	}
	// Calling forceSnapshot again (e.g. closeSlot after an idle turn end) with
	// identical content and no pending output rate must not rewrite disk.
	w.forceSnapshot()
	if writes != 2 {
		t.Fatalf("redundant forceSnapshot wrote disk: writes=%d, want 2", writes)
	}
	// Pending output-rate evidence must still flush on forceSnapshot even when
	// snapshot content did not change.
	w.holdOutputRate(&wslive.OutputRate{OutputTps: 12.5, At: now.UnixMilli()})
	w.forceSnapshot()
	if writes != 3 || w.pendingOutputRate != nil {
		t.Fatalf("forceSnapshot with pending output rate: writes=%d pending=%v", writes, w.pendingOutputRate)
	}
	// Adapter/state changes throttled during the interval must flush on closeSlot.
	w.setAdapter("")
	if writes != 3 {
		t.Fatalf("in-interval setAdapter did not throttle: writes=%d", writes)
	}
	w.closeSlot()
	if writes != 4 {
		t.Fatalf("closeSlot did not flush adapter change: writes=%d, want 4", writes)
	}
}

func TestHostedCloseSlotAlwaysWritesFreshUpdatedAt(t *testing.T) {
	now := time.Unix(1000, 0)
	w := newLiveWriter(t.TempDir(), "close-updated-at", "pi", func() time.Time { return now }, io.Discard)
	w.slot = &idleSnapshotSlot{}
	writes := 0
	w.writeSnapshotFile = func(path string, raw []byte, mode os.FileMode) error {
		writes++
		return writeFileAtomic(path, raw, mode)
	}
	w.writeSnapshot()
	w.apply(wslive.Event{Kind: wslive.KindTurnStart})
	w.apply(wslive.Event{Kind: wslive.KindReply, Text: "done", Final: true})
	w.apply(wslive.Event{Kind: wslive.KindTurnEnd})
	if writes != 2 {
		t.Fatalf("turn-end writes=%d, want 2", writes)
	}
	// Advance clock with unchanged content; closeSlot uses snapshotFlushClose
	// and must still write fresh UpdatedAt for agy_native_replay shutdown recovery.
	now = now.Add(5 * time.Second)
	w.closeSlot()
	if writes != 3 {
		t.Fatalf("closeSlot skipped unchanged content write: writes=%d, want 3", writes)
	}
	snap, err := wslive.ReadSnapshot(wslive.SnapshotPath(w.dir))
	if err != nil || snap.UpdatedAt != now.UnixMilli() {
		t.Fatalf("closeSlot UpdatedAt=%d, want %d (err=%v)", snap.UpdatedAt, now.UnixMilli(), err)
	}
}

func TestSnapshotThrottleClockSkewDoesNotStall(t *testing.T) {
	for _, hosted := range []bool{false, true} {
		t.Run(fmt.Sprintf("hosted=%v", hosted), func(t *testing.T) {
			now := time.Unix(1000, 0)
			w := newLiveWriter(t.TempDir(), "skew", "pi", func() time.Time { return now }, io.Discard)
			if hosted {
				w.slot = &idleSnapshotSlot{}
			}
			writes := 0
			w.writeSnapshotFile = func(path string, raw []byte, mode os.FileMode) error {
				writes++
				return writeFileAtomic(path, raw, mode)
			}
			w.writeSnapshot()
			if writes != 1 {
				t.Fatalf("initial writes=%d, want 1", writes)
			}
			w.apply(wslive.Event{Kind: wslive.KindTurnStart})
			// Clock steps backwards: negative elapsed must not stall changed writes,
			// and must reset lastDiskAt to the skewed clock.
			now = now.Add(-10 * time.Minute)
			w.apply(wslive.Event{Kind: wslive.KindReply, Text: "after skew"})
			if writes != 2 || w.lastDiskAt != now {
				t.Fatalf("negative elapsed stalled or failed to reset clock: writes=%d lastDiskAt=%v now=%v", writes, w.lastDiskAt, now)
			}
			// Subsequent delta inside the throttle window relative to the new clock is throttled.
			now = now.Add(500 * time.Millisecond)
			w.apply(wslive.Event{Kind: wslive.KindReply, Text: "throttled after skew"})
			if writes != 2 {
				t.Fatalf("in-interval write after skew was not throttled: writes=%d", writes)
			}
			// Advancing past the interval writes normally without waiting for the pre-skew timestamp.
			if hosted {
				now = now.Add(wslive.HeartbeatInterval)
			} else {
				now = now.Add(fileSnapshotThrottle)
			}
			w.apply(wslive.Event{Kind: wslive.KindReply, Text: "after interval"})
			if writes != 3 {
				t.Fatalf("post-interval write stalled: writes=%d, want 3", writes)
			}
		})
	}
}
