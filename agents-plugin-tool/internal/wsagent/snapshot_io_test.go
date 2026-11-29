package wsagent

import (
	"fmt"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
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

func TestFileOnlyTrailingStreamFlushWithinWindow(t *testing.T) {
	h := newLeadHarness(t)
	h.opts.Now = time.Now
	h.opts.heartbeat = time.Hour
	h.start()

	id := h.lead(BackendClaude, LeadOptions{}).ID
	h.send(id, "first")
	h.quiesce(id)
	c := h.runner.conv(id)
	dir := wsdashboard.SessionDir(h.dir, id)
	snapPath := wslive.SnapshotPath(dir)

	var writes atomic.Int32
	woken := make(chan struct{}, 16)
	var armed, pendingBefore bool
	var writesBefore int32
	c.do(func() {
		origWake := c.live.wake
		c.live.wake = func() {
			if origWake != nil {
				origWake()
			}
			select {
			case woken <- struct{}{}:
			default:
			}
		}
		origWrite := c.live.writeSnapshotFile
		c.live.writeSnapshotFile = func(path string, raw []byte, mode os.FileMode) error {
			err := origWrite(path, raw, mode)
			if err == nil && path == snapPath {
				writes.Add(1)
			}
			return err
		}

		// Force an idle boundary write so the next events land inside the 1s window.
		c.apply(wslive.Event{Kind: wslive.KindTurnEnd}, false)
		writes.Store(0)
		for len(woken) > 0 {
			<-woken
		}

		tokens := int64(4321)
		c.apply(wslive.Event{Kind: wslive.KindTurnStart}, false)
		c.apply(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens}}, false)
		c.apply(wslive.Event{Kind: wslive.KindReply, Text: "thinking quietly"}, false)

		writesBefore = writes.Load()
		pendingBefore = c.live.streamPending
		armed = c.live.streamTimer != nil
	})
	if writesBefore != 0 {
		t.Fatalf("throttled TurnStart/Status/Reply wrote %d snapshots immediately, want 0", writesBefore)
	}
	if !pendingBefore || !armed {
		t.Fatalf("throttled updates did not arm trailing flush: pending=%v armed=%v", pendingBefore, armed)
	}

	// Without any heartbeat or subsequent event, the trailing timer must flush within the window.
	select {
	case <-woken:
	case <-time.After(3 * time.Second):
		t.Fatal("trailing stream update did not flush within throttle window")
	}

	if got := writes.Load(); got != 1 {
		t.Fatalf("trailing flush writes=%d, want 1", got)
	}
	snap, err := wslive.ReadSnapshot(snapPath)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Lead.TurnStartedAt == 0 {
		t.Fatalf("disk snapshot remained idle after trailing flush: %+v", snap.Lead)
	}
	if snap.Usage == nil || snap.Usage.Context == nil || snap.Usage.Context.Tokens == nil || *snap.Usage.Context.Tokens != 4321 {
		t.Fatalf("disk snapshot missed Status update: %+v", snap.Usage)
	}
	if snap.Lead.Reply == nil || snap.Lead.Reply.Text != "thinking quietly" {
		t.Fatalf("disk snapshot missed Reply delta: %+v", snap.Lead.Reply)
	}

	var pendingAfter, armedAfter bool
	c.do(func() {
		pendingAfter = c.live.streamPending
		armedAfter = c.live.streamTimer != nil
	})
	if pendingAfter || armedAfter {
		t.Fatalf("trailing flush left pending state: pending=%v armed=%v", pendingAfter, armedAfter)
	}
}

func TestFileOnlyContinuousBurstStaysThrottled(t *testing.T) {
	h := newLeadHarness(t)
	h.opts.Now = time.Now
	h.opts.heartbeat = time.Hour
	h.start()

	id := h.lead(BackendClaude, LeadOptions{}).ID
	h.send(id, "first")
	h.quiesce(id)
	c := h.runner.conv(id)
	dir := wsdashboard.SessionDir(h.dir, id)
	snapPath := wslive.SnapshotPath(dir)

	var writes atomic.Int32
	woken := make(chan struct{}, 16)
	var writesDuringBurst int32
	c.do(func() {
		origWake := c.live.wake
		c.live.wake = func() {
			if origWake != nil {
				origWake()
			}
			select {
			case woken <- struct{}{}:
			default:
			}
		}
		origWrite := c.live.writeSnapshotFile
		c.live.writeSnapshotFile = func(path string, raw []byte, mode os.FileMode) error {
			err := origWrite(path, raw, mode)
			if err == nil && path == snapPath {
				writes.Add(1)
			}
			return err
		}

		c.apply(wslive.Event{Kind: wslive.KindTurnEnd}, false)
		writes.Store(0)
		for len(woken) > 0 {
			<-woken
		}

		c.apply(wslive.Event{Kind: wslive.KindTurnStart}, false)
		for i := range 25 {
			tokens := int64(1000 + i)
			c.apply(wslive.Event{Kind: wslive.KindStatus, Context: &wslive.UsageContext{Tokens: &tokens}}, false)
			c.apply(wslive.Event{Kind: wslive.KindReply, Text: fmt.Sprintf("burst %d", i)}, false)
		}
		writesDuringBurst = writes.Load()
	})
	if writesDuringBurst != 0 {
		t.Fatalf("in-window burst wrote %d snapshots, want 0", writesDuringBurst)
	}

	select {
	case <-woken:
	case <-time.After(3 * time.Second):
		t.Fatal("trailing burst update did not flush within throttle window")
	}

	if got := writes.Load(); got != 1 {
		t.Fatalf("burst trailing flush writes=%d, want 1", got)
	}
	snap, err := wslive.ReadSnapshot(snapPath)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Lead.Reply == nil || snap.Lead.Reply.Text != "burst 24" {
		t.Fatalf("trailing burst snapshot = %+v, want burst 24", snap.Lead.Reply)
	}
	if snap.Usage == nil || snap.Usage.Context == nil || snap.Usage.Context.Tokens == nil || *snap.Usage.Context.Tokens != 1024 {
		t.Fatalf("trailing burst usage = %+v, want 1024", snap.Usage)
	}
}

func TestFileOnlyTrailingStreamCloseCancelsCleanly(t *testing.T) {
	// Standalone writer: closeSlot stops the pending timer and flushes once.
	dir := t.TempDir()
	w := newLiveWriter(dir, "close-cancel", "pi", time.Now, io.Discard)
	writes := 0
	w.writeSnapshotFile = func(path string, raw []byte, mode os.FileMode) error {
		if path == wslive.SnapshotPath(dir) {
			writes++
		}
		return writeFileAtomic(path, raw, mode)
	}
	w.writeSnapshot()
	w.apply(wslive.Event{Kind: wslive.KindTurnStart})
	w.apply(wslive.Event{Kind: wslive.KindReply, Text: "pending on close"})
	if !w.streamPending || w.streamTimer == nil || writes != 1 {
		t.Fatalf("before closeSlot: pending=%v timer=%v writes=%d", w.streamPending, w.streamTimer != nil, writes)
	}
	w.closeSlot()
	if w.streamPending || w.streamTimer != nil || writes != 2 {
		t.Fatalf("after closeSlot: pending=%v timer=%v writes=%d", w.streamPending, w.streamTimer != nil, writes)
	}
	if w.flushPendingStream() || writes != 2 {
		t.Fatalf("flushPendingStream after closeSlot wrote disk: writes=%d", writes)
	}

	// Live runner loop: closing while a trailing flush timer is armed and
	// concurrent wake calls run must complete cleanly with zero data race.
	for range 5 {
		h := newLeadHarness(t)
		h.opts.Now = time.Now
		h.opts.heartbeat = time.Hour
		h.start()

		id := h.lead(BackendClaude, LeadOptions{}).ID
		h.send(id, "first")
		h.quiesce(id)
		c := h.runner.conv(id)
		cDir := wsdashboard.SessionDir(h.dir, id)

		c.do(func() {
			c.apply(wslive.Event{Kind: wslive.KindTurnEnd}, false)
			c.apply(wslive.Event{Kind: wslive.KindTurnStart}, false)
			c.apply(wslive.Event{Kind: wslive.KindReply, Text: "closing before timer"}, false)
		})

		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				c.live.wake()
			}
		}()
		h.runner.Close()
		wg.Wait()

		snap, err := wslive.ReadSnapshot(wslive.SnapshotPath(cDir))
		if err != nil {
			t.Fatal(err)
		}
		if snap.Lead.TurnStartedAt == 0 || snap.Lead.Reply == nil || snap.Lead.Reply.Text != "closing before timer" {
			t.Fatalf("close did not persist pending trailing state: %+v", snap)
		}
	}
}
