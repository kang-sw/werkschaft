package wsdashboard

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinsights"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func assertInsightsKnown(t *testing.T, h *insightsHost, ids ...string) {
	t.Helper()
	h.metaMu.RLock()
	defer h.metaMu.RUnlock()
	if h.knownCount != len(ids) || len(h.knownSnapshot) != len(ids) {
		t.Fatalf("published count=%d map=%d want=%d", h.knownCount, len(h.knownSnapshot), len(ids))
	}
	for _, id := range ids {
		if !h.knownSnapshot[id] {
			t.Fatalf("unpublished identity %q", id)
		}
	}
}

func TestInsightsKnownWarmedDrainAllocation(t *testing.T) {
	var smallBytes uint64
	var smallAllocs float64
	for _, size := range []int{8, 32768} {
		h := watermarkHost()
		d := &Daemon{}
		for i := 0; i < size; i++ {
			h.rememberKnown(fmt.Sprintf("history%08d", i))
		}
		d.insightsDrain(h)
		if h.pendingKnown != nil || h.knownCount != size {
			t.Fatalf("startup queue retained: len=%d cap=%d count=%d", len(h.pendingKnown), cap(h.pendingKnown), h.knownCount)
		}
		allocs := testing.AllocsPerRun(16, func() { d.insightsDrain(h) })
		// Counts alone miss a regression that copies the entire map in one
		// allocation. Measure bytes over a fixed warmed burst as well.
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for range 32 {
			d.insightsDrain(h)
		}
		runtime.ReadMemStats(&after)
		bytes := after.TotalAlloc - before.TotalAlloc
		if size == 8 {
			smallBytes, smallAllocs = bytes, allocs
		} else if allocs > smallAllocs+1 || bytes > smallBytes+256*1024 {
			t.Fatalf("history-sized drain work: small=%.1f allocs/%d bytes large=%.1f allocs/%d bytes", smallAllocs, smallBytes, allocs, bytes)
		}
		// Re-observations do not requeue history; the next delta publishes once
		// and releases its queue rather than retaining startup-sized capacity.
		h.rememberKnown("history00000000")
		if h.pendingKnown != nil {
			t.Fatal("duplicate identity queued")
		}
		h.rememberKnown("newidentity")
		h.rememberKnown("newidentity")
		if len(h.pendingKnown) != 1 {
			t.Fatalf("pending new identities=%v", h.pendingKnown)
		}
		d.insightsDrain(h)
		if h.pendingKnown != nil || h.knownCount != size+1 || !h.knownSnapshot["newidentity"] {
			t.Fatal("incremental publication or queue release failed")
		}
		t.Logf("history=%d warmed drain allocs=%.1f; 32 drains allocated %d bytes", size, allocs, bytes)
	}
}

func TestInsightsKnownConcurrentSyncIndexUnion(t *testing.T) {
	h := watermarkHost()
	x := NewIndex(IndexOptions{
		Now:       func() time.Time { panic("identity union called clock") },
		ClosedAt:  func(string) string { panic("identity union called closure") },
		OwnedLive: func(string) bool { panic("identity union called ownership") },
	})
	h.rememberKnown("retained")
	d := &Daemon{insights: h, index: x}
	d.insightsDrain(h)
	const count = 128
	for i := 0; i < count; i++ {
		x.seedSessionForTest(Session{Registration: Registration{ReplyID: fmt.Sprintf("active%06d", i), Project: "/project"}})
	}
	start, entered, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var readers sync.WaitGroup
	for range 4 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			<-start
			for range 256 {
				if got := d.InsightsSync().SessionsKnown; got != count+1 {
					t.Errorf("index/history union=%d want=%d", got, count+1)
					return
				}
				h.metaMu.RLock()
				if h.knownCount != len(h.knownSnapshot) {
					t.Errorf("incoherent known count=%d map=%d", h.knownCount, len(h.knownSnapshot))
				}
				h.metaMu.RUnlock()
			}
		}()
	}
	go func() {
		defer close(done)
		close(entered)
		<-start
		for i := 0; i < count; i++ {
			h.rememberKnown(fmt.Sprintf("active%06d", i))
			d.insightsDrain(h)
		}
	}()
	release := sync.OnceFunc(func() { close(start) })
	t.Cleanup(func() {
		release()
		readers.Wait()
		<-done
	})
	wstestutil.WaitSignal(t, "publication worker ready", entered)
	release()
	// Join even if a later assertion fails, before any fixture can be removed.
	readers.Wait()
	wstestutil.WaitSignal(t, "known publication complete", done)
	if h.pendingKnown != nil || h.knownCount != count+1 || x.sessionsCalls.Load() != 0 {
		t.Fatal("publication retained queue or projected full sessions")
	}
}

func TestInsightsKnownDurableSeedsAndStartupDiscovery(t *testing.T) {
	dir := t.TempDir()
	meta, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer meta.Close()
	if err := meta.ApplyInsights(context.Background(), wsinsights.Batch{State: wsinsights.State{Cursors: []wsinsights.Cursor{{SessionID: "retained", Name: "old.json", Entries: 3}}}}); err != nil {
		t.Fatal(err)
	}
	x := NewIndex(IndexOptions{Now: func() time.Time { return testNow }})
	x.seedSessionForTest(Session{Registration: Registration{ReplyID: "indexed", Project: dir}})
	writeTestReg(t, dir, Registration{ReplyID: "registered", EndedAt: stampFor(testNow)})
	// Discovery itself must publish even a directory with no ring or registry.
	if err := os.MkdirAll(SessionDir(dir, "missingring"), 0700); err != nil {
		t.Fatal(err)
	}
	d := &Daemon{dir: dir, meta: meta, index: x}
	d.openInsights()
	open := true
	defer func() {
		if open {
			d.closeInsights()
		}
	}()
	assertInsightsKnown(t, d.insights, "retained")
	if s := d.InsightsSync(); s.SessionsKnown != 2 || s.LastSyncMs != 0 {
		t.Fatalf("before startup=%+v", s)
	}
	// The loop remains behind its start barrier. Startup discovery publishes
	// before any backfill/drain and does not advance the drain timestamp.
	d.insightsStartupIDs(d.insights)
	assertInsightsKnown(t, d.insights, "retained", "indexed", "registered", "missingring")
	if s := d.InsightsSync(); s.LastSyncMs != 0 || d.insights.ringReads != 0 || d.insights.pendingKnown != nil {
		t.Fatalf("discovery read history, retained its queue or advanced sync: %+v", s)
	}
	for range 2 {
		if err := d.FlushInsights(); err != nil {
			t.Fatal(err)
		}
		assertInsightsKnown(t, d.insights, "retained", "indexed", "registered", "missingring")
		if d.insights.pendingKnown != nil {
			t.Fatal("startup/drain queue retained")
		}
	}
	if c, ok := d.Insights().Cursor("retained"); !ok || c.Entries != 3 || c.Name != "old.json" {
		t.Fatalf("durable cursor changed: %+v found=%v", c, ok)
	}
	d.closeInsights()
	open = false
}

func TestInsightsKnownBackfillAndLivePublication(t *testing.T) {
	h := watermarkHost()
	d := &Daemon{dir: t.TempDir(), insights: h}
	d.insightsBackfill(h, "backfilled")
	assertInsightsKnown(t, h) // Backfill alone retains the drain boundary.
	d.insightsDrain(h)
	assertInsightsKnown(t, h, "backfilled")
	// A session already backfilled can receive its first live notification
	// without rereading history. Its ID must still join the published union.
	h.backfilled["live"] = true
	h.registrations["live"] = Registration{ReplyID: "live"}
	h.enqueueDelta("live", []wslive.RingRecord{{Name: "live.json", At: testNow, RingEntry: wslive.RingEntry{Kind: wslive.RingUser, Text: "input"}}})
	d.insightsDrain(h)
	assertInsightsKnown(t, h, "backfilled", "live")
	if s := d.InsightsSync(); s.SessionsKnown != 2 || s.Entries != 1 || h.pendingKnown != nil || h.ringReads != 1 {
		t.Fatalf("live publication=%+v pending=%v history reads=%d", s, h.pendingKnown, h.ringReads)
	}
}
