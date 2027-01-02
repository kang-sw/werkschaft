package wsdashboard

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/kang-sw/devenv/internal/wsconvidx"
	"github.com/kang-sw/devenv/internal/wsinsights"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

func TestRingObserverSharedSlicesRetainedWithoutCopy(t *testing.T) {
	dir := t.TempDir()
	const id = "ringobs00000001"
	ringDir := wslive.RingDir(SessionDir(dir, id))
	if !ValidReplyID(id) {
		t.Fatalf("test id %q rejected by ValidReplyID", id)
	}

	store, err := wsconvidx.Open(dir, wsconvidx.Options{CheckpointIdle: -1, CheckpointMaxDirtyAge: -1, CheckpointMaxWrites: -1})
	if err != nil {
		t.Fatalf("wsconvidx.Open: %v", err)
	}
	defer store.Close()

	d := &Daemon{
		dir:           dir,
		convIdx:       store,
		convDeltaWake: make(chan struct{}, 1),
	}
	h := &insightsHost{
		aggregate:        wsinsights.New(wsinsights.State{}),
		readRingRecords:  wslive.ReadRingRecords,
		stop:             make(chan struct{}),
		backfilled:       map[string]bool{},
		known:            map[string]bool{},
		registrations:    map[string]Registration{},
		watermarks:       map[string]wsinsights.RingWatermark{},
		evidenceHydrated: map[string]bool{},
		evidenceEpoch:    map[string]uint64{},
		resolveWorkspace: func(s string) string { return s },
	}

	base := time.Date(2027, 1, 2, 16, 0, 0, 0, time.UTC)
	const n = 5 // non-power-of-two length to catch growslice over-allocation
	added := make([]wslive.RingRecord, n)
	evicted := make([]string, n)
	for i := 0; i < n; i++ {
		at := base.Add(time.Duration(i) * time.Millisecond).UTC()
		added[i] = wslive.RingRecord{
			RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: fmt.Sprintf("msg-%d", i)},
			Name:      fmt.Sprintf("%s-%08x.json", at.Format("20060102T150405.000000000Z"), i),
			At:        at,
		}
		evicted[i] = fmt.Sprintf("ev-%d.json", i)
	}
	added = added[:n:n]
	evicted = evicted[:n:n]

	d.onRingDelta(ringDir, added, evicted)
	h.enqueueDelta(id, added)

	d.convDeltaMu.Lock()
	if len(d.convDeltaQueue) != 1 {
		d.convDeltaMu.Unlock()
		t.Fatalf("convDeltaQueue len = %d, want 1", len(d.convDeltaQueue))
	}
	gotConv := d.convDeltaQueue[0]
	d.convDeltaMu.Unlock()

	if unsafe.SliceData(gotConv.added) != unsafe.SliceData(added) {
		t.Fatalf("onRingDelta copied added slice instead of retaining shared read-only slice")
	}
	if unsafe.SliceData(gotConv.evicted) != unsafe.SliceData(evicted) {
		t.Fatalf("onRingDelta copied evicted slice instead of retaining shared read-only slice")
	}
	if cap(gotConv.added) != len(gotConv.added) || cap(gotConv.evicted) != len(gotConv.evicted) {
		t.Fatalf("onRingDelta lost exact-cap invariant: added %d/%d evicted %d/%d",
			len(gotConv.added), cap(gotConv.added), len(gotConv.evicted), cap(gotConv.evicted))
	}

	h.mu.Lock()
	if len(h.queue) != 1 {
		h.mu.Unlock()
		t.Fatalf("insights queue len = %d, want 1", len(h.queue))
	}
	gotIns := h.queue[0]
	h.mu.Unlock()

	if unsafe.SliceData(gotIns.records) != unsafe.SliceData(added) {
		t.Fatalf("enqueueDelta copied added slice instead of retaining shared read-only slice")
	}
	if cap(gotIns.records) != len(gotIns.records) {
		t.Fatalf("enqueueDelta lost exact-cap invariant: %d/%d", len(gotIns.records), cap(gotIns.records))
	}
}

func TestRingObserverConcurrentDrainAndSiblingAppend(t *testing.T) {
	dir := t.TempDir()
	const id = "ringobs00000002"
	ringDir := wslive.RingDir(SessionDir(dir, id))
	if !ValidReplyID(id) {
		t.Fatalf("test id %q rejected by ValidReplyID", id)
	}

	meta, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatalf("wsmeta.Open: %v", err)
	}
	defer meta.Close()

	reg := Registration{ReplyID: id, Project: dir, Harness: "codex"}
	writeTestReg(t, dir, reg)

	idx := NewIndex(IndexOptions{Dir: dir, Source: fakeConvSessionSource{}})
	idx.Refresh()

	d := &Daemon{dir: dir, meta: meta, index: idx}
	d.openConvIndex(nil)
	if d.convIdx == nil {
		t.Fatal("openConvIndex failed")
	}
	defer d.closeConvIndex()
	d.openInsights()
	if d.insights == nil {
		t.Fatal("openInsights failed")
	}
	defer d.closeInsights()

	// Sibling observer verifies exact-cap slices and attempts append (which
	// must reallocate rather than mutate the shared slices retained by
	// conv_host and insightsHost).
	var (
		obsMu      sync.Mutex
		capBad     string
		batchCount int
	)
	unsub := wslive.RegisterRingObserver(func(gotDir string, added []wslive.RingRecord, evicted []string) {
		if filepath.Clean(gotDir) != filepath.Clean(ringDir) {
			return
		}
		obsMu.Lock()
		if cap(added) != len(added) || cap(evicted) != len(evicted) {
			capBad = fmt.Sprintf("added=%d/%d evicted=%d/%d", len(added), cap(added), len(evicted), cap(evicted))
		}
		batchCount++
		obsMu.Unlock()
		if len(added) > 0 {
			_ = append(added, wslive.RingRecord{Name: "mutated.json"})
		}
		if len(evicted) > 0 {
			_ = append(evicted, "mutated.json")
		}
	})
	defer unsub()

	unpin := wslive.PinRing(ringDir)
	defer func() { _ = unpin() }()

	// Write several non-power-of-two batches concurrently with drains.
	const batches = 12
	const batchSize = 5
	expected := batches * batchSize
	for b := 0; b < batches; b++ {
		entries := make([]wslive.RingEntry, batchSize)
		for i := 0; i < batchSize; i++ {
			entries[i] = wslive.RingEntry{
				Kind: wslive.RingUser,
				Text: fmt.Sprintf("shared-batch-%d-item-%d", b, i),
			}
		}
		if err := wslive.AppendRing(ringDir, entries); err != nil {
			t.Fatalf("AppendRing batch %d: %v", b, err)
		}
		if b%3 == 0 {
			d.FlushConvIndexDeltas()
			if err := d.FlushInsights(); err != nil {
				t.Fatalf("FlushInsights batch %d: %v", b, err)
			}
		}
	}

	d.FlushConvIndexDeltas()
	if err := d.FlushInsights(); err != nil {
		t.Fatalf("final FlushInsights: %v", err)
	}

	obsMu.Lock()
	if capBad != "" {
		obsMu.Unlock()
		t.Fatalf("observer saw non-exact-cap slice: %s", capBad)
	}
	if batchCount != batches {
		obsMu.Unlock()
		t.Fatalf("observer batchCount = %d, want %d", batchCount, batches)
	}
	obsMu.Unlock()

	stats, err := d.convIdx.SessionStats(context.Background(), []string{id})
	if err != nil {
		t.Fatalf("SessionStats: %v", err)
	}
	if stats[id].EntryCount != expected {
		t.Fatalf("convIdx EntryCount = %d, want %d", stats[id].EntryCount, expected)
	}
	if c, ok := d.insights.aggregate.Cursor(id); !ok || c.Entries != int64(expected) {
		t.Fatalf("insights cursor = (%+v, %v), want Entries=%d", c, ok, expected)
	}
}
