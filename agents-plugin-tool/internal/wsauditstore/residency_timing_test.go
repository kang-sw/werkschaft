//go:build timing

package wsauditstore

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

// Keep fixture cardinalities and GC policy identical across before/after runs.
// These measurements have no host-dependent pass threshold.
func TestDaemonResidencyMeasurement(t *testing.T) {
	t.Run("segments", func(t *testing.T) {
		clock := &fakeClock{now: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
		s, _ := openTest(t, tempRoot(t), func(o *Options) { o.Now = clock.Now; o.IdleCheckInterval = -1 })
		mustAppend(t, s, sourced("residency", 1, wsaudit.KindToolCall))
		flush(t, s)
		residencyProcessSample(t, "empty_cache")
		info := &sessionInfo{dir: "residency-archive"}
		const segments, events = 8, 4096
		keys := make([]pageSegmentKey, 0, segments)
		start := time.Now()
		for i := range segments {
			key := pageSegmentKey{info: info, id: segmentIdentity{dir: info.dir, seq: uint64(i + 1), seal: int64(i + 1)}, name: fmt.Sprintf("fixture-%04d.audit", i)}
			segment := &pageSegment{header: readMetadata{Session: "residency"}, bytes: 1024 + len(key.name) + len(info.dir)}
			for j := range events {
				e := eventIndex{ID: fmt.Sprintf("event-%04d-%08d", i, j), CallID: fmt.Sprintf("call-%04d-%08d", i, j), Kind: wsaudit.KindToolCall}
				segment.events = append(segment.events, e)
				segment.bytes += 256 + len(e.ID) + len(e.CallID) + len(e.Kind)
			}
			s.cacheSegment(key, segment, 0)
			if s.cachedSegment(key) == nil {
				t.Fatal("representative segment was not admitted")
			}
			keys = append(keys, key)
		}
		t.Logf("action=cache_segments segments=%d events_per_segment=%d latency=%s", segments, events, time.Since(start))
		sample := func(phase string) {
			t.Helper()
			_, _, entries, bytes := assertPageCacheAccounting(t, s)
			t.Logf("phase=%s cache_entries=%d cache_bytes=%d removed_since_warm=%d loaded_rings=%d counters=%+v", phase, entries, bytes, segments-entries, s.LoadedRings(), s.Counters())
			residencyProcessSample(t, phase)
			runtime.KeepAlive(s)
		}
		sample("warm")
		clock.Advance(15*time.Minute + time.Second)
		start = time.Now()
		// UnloadIdle dispatches jobUnloadIdle, the same writer turn as the ticker.
		if err := s.UnloadIdle(context.Background()); err != nil {
			t.Fatal(err)
		}
		t.Logf("action=idle_tick injected_idle=15m1s latency=%s", time.Since(start))
		sample("idle_15m_plus_tick")
		start = time.Now()
		hits := 0
		for _, key := range keys {
			if s.cachedSegment(key) != nil {
				hits++
			}
		}
		t.Logf("action=cache_lookup hits=%d misses=%d latency=%s", hits, len(keys)-hits, time.Since(start))
	})
	t.Run("inventory", func(t *testing.T) {
		const entries = 60000
		// Warm the same code and formatting paths before the retained heap delta.
		warm := newSegmentInventory()
		warm.addArchive(residencyArchive(0))
		runtime.KeepAlive(warm)
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		inventory := newSegmentInventory()
		start := time.Now()
		for i := range entries {
			if !inventory.addArchive(residencyArchive(i)) {
				t.Fatal("duplicate fixture archive")
			}
		}
		latency := time.Since(start)
		runtime.GC()
		runtime.ReadMemStats(&after)
		delta := int64(after.HeapAlloc) - int64(before.HeapAlloc)
		if snapshot, _ := inventory.snapshot(""); len(snapshot) != entries {
			t.Fatalf("inventory entries=%d want=%d", len(snapshot), entries)
		}
		t.Logf("action=inventory_add entries=%d heap_alloc_delta=%d bytes_per_entry=%.2f latency=%s gc=one_each", entries, delta, float64(delta)/entries, latency)
		residencyProcessSample(t, "inventory_warm")
		runtime.KeepAlive(inventory)
	})
}

func residencyArchive(i int) retainedSegment {
	dir := fmt.Sprintf("fixture-session-%04d", i/100)
	id := segmentIdentity{dir: dir, seq: uint64(i%100 + 1), seal: int64(i + 1)}
	return retainedSegment{id: id, session: dir, rawSize: -1, archiveSize: 65536, archiveName: archiveName(id, fmt.Sprintf("%032x", i)), sealed: true}
}

func residencyProcessSample(t *testing.T, phase string) {
	t.Helper()
	runtime.GC()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	collector := wsostelemetry.NewSelfCollector()
	defer collector.Close()
	osSample, err := collector.Read()
	if err != nil {
		t.Fatal(err)
	}
	fdDir := "/dev/fd"
	if runtime.GOOS == "linux" {
		fdDir = "/proc/self/fd"
	}
	fds := -1
	if dir, err := os.Open(fdDir); err == nil {
		names, readErr := dir.Readdirnames(-1)
		if readErr == nil {
			fds = len(names) - 1 // Exclude the enumeration handle itself.
		}
		_ = dir.Close()
	}
	t.Logf("phase=%s rss_supported=%t rss_bytes=%d heap_inuse=%d heap_sys=%d heap_alloc=%d fds=%d gc=one", phase, collector.Capabilities().RSS, osSample.RSSBytes, mem.HeapInuse, mem.HeapSys, mem.HeapAlloc, fds)
}
