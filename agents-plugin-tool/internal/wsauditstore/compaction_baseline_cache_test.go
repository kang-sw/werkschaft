package wsauditstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func manualCutItem(session string, seq uint64, source string, boundary, counter uint64) item {
	cut := sourced(session, seq, wsaudit.KindCompaction)
	cut.id = wsaudit.SourceID{Source: source, Key: fmt.Sprintf("inferred.compaction.%d.%d", boundary, counter)}
	cut.Meta = map[string]any{"inferred_by": "command_end"}
	return cut
}

func unloadSession(t *testing.T, s *Store, session string) {
	t.Helper()
	dir := sessionDirName(wsaudit.NormalizeID(session))
	windowWriter(t, s, func() error {
		info := s.sessions[dir]
		if info == nil || !s.unloadRing(info, false, s.opts.Now(), nil) {
			return fmt.Errorf("did not unload %s", session)
		}
		return nil
	})
}

func stripBaselineHeaders(t *testing.T, root, session string) {
	t.Helper()
	dir := filepath.Join(root, sessionDirName(wsaudit.NormalizeID(session)))
	segs, _, err := listSegments(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, seg := range segs {
		path := filepath.Join(dir, segmentName(seg.seq))
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var rewritten []byte
		for _, b := range bytes.Split(bytes.TrimSuffix(raw, []byte{'\n'}), []byte{'\n'}) {
			var ln line
			if err := json.Unmarshal(b, &ln); err != nil {
				t.Fatal(err)
			}
			if ln.State != nil {
				ln.State.Baselines = nil
			}
			b, err = encodeLine(ln)
			if err != nil {
				t.Fatal(err)
			}
			rewritten = append(rewritten, b...)
		}
		if err := os.WriteFile(path, rewritten, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func measureFileIO(fn func()) map[string]int64 {
	before := wsstate.FileIOCounters()
	fn()
	after := wsstate.FileIOCounters()
	delta := map[string]int64{}
	for k, v := range after {
		if d := v - before[k]; d != 0 || k == "file_io_total" {
			delta[k] = d
		}
	}
	return delta
}

func assertZeroFileIO(t *testing.T, delta map[string]int64, label string) {
	t.Helper()
	if delta["file_io_total"] != 0 {
		t.Fatalf("%s: expected 0 file I/O, got %v", label, delta)
	}
	for k, v := range delta {
		if v != 0 {
			t.Fatalf("%s: non-zero counter %s=%d (%v)", label, k, v, delta)
		}
	}
}

func TestCompactionBaselineFallbackCacheFileIO(t *testing.T) {
	ctx := context.Background()
	t.Run("cold_present_and_authoritative_absence", func(t *testing.T) {
		s := windowStore(t)
		mustAppend(t, s, manualCutItem("sess", 1, "holder:one", 42, 3))
		mustAppend(t, s, manualCutItem("sess", 2, "holder:two", 44, 4))
		mustAppend(t, s, sourced("sess", 3, wsaudit.KindCompaction))
		flush(t, s)
		unloadSession(t, s, "sess")

		var b, n uint64
		var err error
		missPresent := measureFileIO(func() {
			b, n, err = s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
		})
		if err != nil || b != 42 || n != 3 {
			t.Fatalf("cold present=(%d,%d,%v)", b, n, err)
		}
		if missPresent["file_io_open_file"] == 0 || missPresent["file_io_read"] == 0 || missPresent["file_io_close"] == 0 {
			t.Fatalf("expected cold scan file I/O on first call, got %v", missPresent)
		}
		hitPresent := measureFileIO(func() {
			for i := 0; i < 5; i++ {
				b, n, err = s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
				if err != nil || b != 42 || n != 3 {
					t.Fatalf("warm present[%d]=(%d,%d,%v)", i, b, n, err)
				}
			}
		})
		assertZeroFileIO(t, hitPresent, "warm present repeat")

		missAbsent := measureFileIO(func() {
			b, n, err = s.RecoverCompactionBaseline(ctx, "sess", "unrelated")
		})
		if err != nil || b != 0 || n != 0 {
			t.Fatalf("cold absent=(%d,%d,%v)", b, n, err)
		}
		if missAbsent["file_io_open_file"] == 0 || missAbsent["file_io_read"] == 0 {
			t.Fatalf("expected cold scan file I/O on first absent call, got %v", missAbsent)
		}
		hitAbsent := measureFileIO(func() {
			for i := 0; i < 5; i++ {
				b, n, err = s.RecoverCompactionBaseline(ctx, "sess", "unrelated")
				if err != nil || b != 0 || n != 0 {
					t.Fatalf("warm absent[%d]=(%d,%d,%v)", i, b, n, err)
				}
			}
		})
		assertZeroFileIO(t, hitAbsent, "warm absent repeat")
		t.Logf("cold_present before_total=%d (open=%d read=%d close=%d) after_5x=%d; cold_absent before_total=%d (open=%d read=%d close=%d) after_5x=%d",
			missPresent["file_io_total"], missPresent["file_io_open_file"], missPresent["file_io_read"], missPresent["file_io_close"], hitPresent["file_io_total"],
			missAbsent["file_io_total"], missAbsent["file_io_open_file"], missAbsent["file_io_read"], missAbsent["file_io_close"], hitAbsent["file_io_total"])
	})

	t.Run("legacy_multi_segment_absent_and_present", func(t *testing.T) {
		root := tempRoot(t)
		s, _ := openTest(t, root, func(o *Options) { o.IdleCheckInterval = -1 })
		mustAppend(t, s, manualCutItem("sess", 1, "holder:one", 42, 3))
		mustAppend(t, s, sourced("sess", 2, wsaudit.KindCompaction))
		mustAppend(t, s, sourced("sess", 3, wsaudit.KindCompaction))
		flush(t, s)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		stripBaselineHeaders(t, root, "sess")
		s, _ = openTest(t, root, func(o *Options) { o.IdleCheckInterval = -1 })

		var b, n uint64
		var err error
		missAbsent := measureFileIO(func() {
			b, n, err = s.RecoverCompactionBaseline(ctx, "sess", "absent-src")
		})
		if err != nil || b != 0 || n != 0 {
			t.Fatalf("legacy absent=(%d,%d,%v)", b, n, err)
		}
		if missAbsent["file_io_open_file"] != 4 {
			t.Fatalf("legacy 3-seg absent expected 4 opens (tail + 2 older + tail), got %v", missAbsent)
		}
		hitAbsent := measureFileIO(func() {
			for i := 0; i < 5; i++ {
				b, n, err = s.RecoverCompactionBaseline(ctx, "sess", "absent-src")
				if err != nil || b != 0 || n != 0 {
					t.Fatalf("legacy warm absent[%d]=(%d,%d,%v)", i, b, n, err)
				}
			}
		})
		assertZeroFileIO(t, hitAbsent, "legacy warm absent repeat")

		missPresent := measureFileIO(func() {
			b, n, err = s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
		})
		if err != nil || b != 42 || n != 3 {
			t.Fatalf("legacy present=(%d,%d,%v)", b, n, err)
		}
		if missPresent["file_io_open_file"] != 4 {
			t.Fatalf("legacy 3-seg present expected 4 opens, got %v", missPresent)
		}
		hitPresent := measureFileIO(func() {
			for i := 0; i < 5; i++ {
				b, n, err = s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
				if err != nil || b != 42 || n != 3 {
					t.Fatalf("legacy warm present[%d]=(%d,%d,%v)", i, b, n, err)
				}
			}
		})
		assertZeroFileIO(t, hitPresent, "legacy warm present repeat")
		t.Logf("legacy_3seg_absent before_total=%d (open=%d) after_5x=%d; legacy_3seg_present before_total=%d (open=%d) after_5x=%d",
			missAbsent["file_io_total"], missAbsent["file_io_open_file"], hitAbsent["file_io_total"],
			missPresent["file_io_total"], missPresent["file_io_open_file"], hitPresent["file_io_total"])
	})

	t.Run("loaded_incomplete_projection_memoizes", func(t *testing.T) {
		s := windowStore(t)
		mustAppend(t, s, manualCutItem("sess", 1, "holder:one", 42, 3))
		mustAppend(t, s, sourced("sess", 2, wsaudit.KindCompaction))
		flush(t, s)
		windowWriter(t, s, func() error {
			r := s.sessions["sess"].ring
			r.view.Lock()
			r.baselines = compactionBaselines{Complete: false}
			r.view.Unlock()
			return nil
		})

		var b, n uint64
		var err error
		missPresent := measureFileIO(func() {
			b, n, err = s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
		})
		if err != nil || b != 42 || n != 3 || missPresent["file_io_open_file"] == 0 {
			t.Fatalf("loaded incomplete present=(%d,%d,%v) io=%v", b, n, err, missPresent)
		}
		hitPresent := measureFileIO(func() {
			for i := 0; i < 5; i++ {
				b, n, err = s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
				if err != nil || b != 42 || n != 3 {
					t.Fatalf("loaded incomplete warm[%d]=(%d,%d,%v)", i, b, n, err)
				}
			}
		})
		assertZeroFileIO(t, hitPresent, "loaded incomplete warm present")

		missAbsent := measureFileIO(func() {
			b, n, err = s.RecoverCompactionBaseline(ctx, "sess", "absent-loaded")
		})
		if err != nil || b != 0 || n != 0 || missAbsent["file_io_open_file"] == 0 {
			t.Fatalf("loaded incomplete absent=(%d,%d,%v) io=%v", b, n, err, missAbsent)
		}
		hitAbsent := measureFileIO(func() {
			for i := 0; i < 5; i++ {
				b, n, err = s.RecoverCompactionBaseline(ctx, "sess", "absent-loaded")
				if err != nil || b != 0 || n != 0 {
					t.Fatalf("loaded incomplete warm absent[%d]=(%d,%d,%v)", i, b, n, err)
				}
			}
		})
		assertZeroFileIO(t, hitAbsent, "loaded incomplete warm absent")
	})
}

func TestCompactionBaselineCacheInvalidation(t *testing.T) {
	ctx := context.Background()

	t.Run("append_cut_invalidates_present_and_absent", func(t *testing.T) {
		s := windowStore(t)
		mustAppend(t, s, manualCutItem("sess", 1, "holder:one", 42, 3))
		flush(t, s)
		unloadSession(t, s, "sess")

		if b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one"); err != nil || b != 42 || n != 3 {
			t.Fatal(b, n, err)
		}
		if b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "later-src"); err != nil || b != 0 || n != 0 {
			t.Fatal(b, n, err)
		}
		assertZeroFileIO(t, measureFileIO(func() {
			_, _, _ = s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
			_, _, _ = s.RecoverCompactionBaseline(ctx, "sess", "later-src")
		}), "before new cut")

		mustAppend(t, s, manualCutItem("sess", 2, "holder:one", 99, 7))
		mustAppend(t, s, manualCutItem("sess", 3, "later-src", 11, 2))
		flush(t, s)
		unloadSession(t, s, "sess")

		if b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one"); err != nil || b != 99 || n != 7 {
			t.Fatalf("after new cut holder:one=(%d,%d,%v)", b, n, err)
		}
		if b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "later-src"); err != nil || b != 11 || n != 2 {
			t.Fatalf("after new cut later-src=(%d,%d,%v)", b, n, err)
		}
		assertZeroFileIO(t, measureFileIO(func() {
			b1, n1, e1 := s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
			b2, n2, e2 := s.RecoverCompactionBaseline(ctx, "sess", "later-src")
			if e1 != nil || b1 != 99 || n1 != 7 || e2 != nil || b2 != 11 || n2 != 2 {
				t.Fatalf("warm after new cut: (%d,%d,%v) (%d,%d,%v)", b1, n1, e1, b2, n2, e2)
			}
		}), "warm after new cut")
	})

	t.Run("non_cut_append_advances_generation_on_incomplete_ring", func(t *testing.T) {
		s := windowStore(t)
		mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
		flush(t, s)
		windowWriter(t, s, func() error {
			r := s.sessions["sess"].ring
			r.view.Lock()
			r.baselines = compactionBaselines{Complete: false}
			r.view.Unlock()
			return nil
		})
		if b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "absent"); err != nil || b != 0 || n != 0 {
			t.Fatal(b, n, err)
		}
		assertZeroFileIO(t, measureFileIO(func() {
			_, _, _ = s.RecoverCompactionBaseline(ctx, "sess", "absent")
		}), "warm before non-cut append")

		mustAppend(t, s, sourced("sess", 2, wsaudit.KindToolResult))
		flush(t, s)

		miss := measureFileIO(func() {
			b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "absent")
			if err != nil || b != 0 || n != 0 {
				t.Fatalf("after non-cut append=(%d,%d,%v)", b, n, err)
			}
		})
		if miss["file_io_open_file"] == 0 {
			t.Fatalf("expected generation invalidation rescan after append, got %v", miss)
		}
		assertZeroFileIO(t, measureFileIO(func() {
			_, _, _ = s.RecoverCompactionBaseline(ctx, "sess", "absent")
		}), "warm after non-cut append")
	})

	t.Run("delete_and_recreate_session", func(t *testing.T) {
		s := windowStore(t)
		mustAppend(t, s, manualCutItem("sess", 1, "holder:one", 42, 3))
		flush(t, s)
		unloadSession(t, s, "sess")
		if b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one"); err != nil || b != 42 || n != 3 {
			t.Fatal(b, n, err)
		}
		if err := s.DeleteSession(ctx, "sess"); err != nil {
			t.Fatal(err)
		}
		delIO := measureFileIO(func() {
			b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
			if err != nil || b != 0 || n != 0 {
				t.Fatalf("deleted session=(%d,%d,%v)", b, n, err)
			}
		})
		assertZeroFileIO(t, delIO, "deleted session")

		mustAppend(t, s, manualCutItem("sess", 1, "holder:one", 77, 5))
		flush(t, s)
		unloadSession(t, s, "sess")
		if b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one"); err != nil || b != 77 || n != 5 {
			t.Fatalf("recreated session=(%d,%d,%v)", b, n, err)
		}
	})

	t.Run("trim_invalidates_inventory_fence", func(t *testing.T) {
		root := tempRoot(t)
		s, _ := openTest(t, root, func(o *Options) { o.IdleCheckInterval = -1 })
		mustAppend(t, s, manualCutItem("sess", 1, "holder:one", 42, 3))
		mustAppend(t, s, sourced("sess", 2, wsaudit.KindCompaction))
		flush(t, s)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		stripBaselineHeaders(t, root, "sess")
		s, _ = openTest(t, root, func(o *Options) { o.IdleCheckInterval = -1 })

		if b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one"); err != nil || b != 42 || n != 3 {
			t.Fatal(b, n, err)
		}
		windowWriter(t, s, func() error {
			info := s.sessions["sess"]
			info.mu.Lock()
			s.trimRingLocked(info, 1)
			info.mu.Unlock()
			return nil
		})
		if b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one"); err != nil || b != 0 || n != 0 {
			t.Fatalf("after trim=(%d,%d,%v), want (0,0,nil)", b, n, err)
		}
	})

	t.Run("cross_session_isolation", func(t *testing.T) {
		s := windowStore(t)
		mustAppend(t, s, manualCutItem("sess-a", 1, "holder:one", 42, 3))
		flush(t, s)
		unloadSession(t, s, "sess-a")
		if b, n, err := s.RecoverCompactionBaseline(ctx, "sess-a", "holder:one"); err != nil || b != 42 || n != 3 {
			t.Fatal(b, n, err)
		}
		if b, n, err := s.RecoverCompactionBaseline(ctx, "sess-a", "absent"); err != nil || b != 0 || n != 0 {
			t.Fatal(b, n, err)
		}

		// Rotate segments on an unrelated session, advancing Store.InventoryRevision().
		for i := uint64(1); i <= 4; i++ {
			mustAppend(t, s, sourced("sess-b", i, wsaudit.KindCompaction))
		}
		flush(t, s)

		assertZeroFileIO(t, measureFileIO(func() {
			b1, n1, e1 := s.RecoverCompactionBaseline(ctx, "sess-a", "holder:one")
			b2, n2, e2 := s.RecoverCompactionBaseline(ctx, "sess-a", "absent")
			if e1 != nil || b1 != 42 || n1 != 3 || e2 != nil || b2 != 0 || n2 != 0 {
				t.Fatalf("sess-a invalidated by sess-b: (%d,%d,%v) (%d,%d,%v)", b1, n1, e1, b2, n2, e2)
			}
		}), "cross-session isolation")
	})

	t.Run("pre_scan_not_cached_and_post_scan_discovers", func(t *testing.T) {
		root := tempRoot(t)
		s, _ := openTest(t, root, func(o *Options) { o.IdleCheckInterval = -1 })
		mustAppend(t, s, manualCutItem("sess", 1, "holder:one", 55, 4))
		flush(t, s)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}

		entered, release := make(chan struct{}), make(chan struct{})
		var once, free sync.Once
		s, err := Open(Options{
			Root:          root,
			SweepInterval: -1,
			scanBefore: func(ctx context.Context, dir string) error {
				if dir == "sess" {
					once.Do(func() { close(entered) })
					select {
					case <-release:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				return nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			free.Do(func() { close(release) })
			_ = s.Close()
		})

		wstestutil.WaitSignal(t, "inventory scan blocked on sess", entered)
		if b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one"); err != nil || b != 0 || n != 0 {
			t.Fatalf("pre-scan=(%d,%d,%v)", b, n, err)
		}
		free.Do(func() { close(release) })
		if err := s.WaitInventory(ctx); err != nil {
			t.Fatal(err)
		}
		if b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one"); err != nil || b != 55 || n != 4 {
			t.Fatalf("post-scan=(%d,%d,%v), want (55,4,nil)", b, n, err)
		}
		assertZeroFileIO(t, measureFileIO(func() {
			b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
			if err != nil || b != 55 || n != 4 {
				t.Fatalf("post-scan warm=(%d,%d,%v)", b, n, err)
			}
		}), "post-scan warm")
	})

	t.Run("unavailable_error_not_memoized", func(t *testing.T) {
		s := windowStore(t)
		mustAppend(t, s, manualCutItem("sess", 1, "holder:one", 42, 3))
		flush(t, s)
		unloadSession(t, s, "sess")

		segPath := filepath.Join(s.opts.Root, "sess", segmentName(1))
		backupPath := segPath + ".bak"
		if err := os.Rename(segPath, backupPath); err != nil {
			t.Fatal(err)
		}
		_, _, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
		if !errors.Is(err, ErrUnavailable) {
			t.Fatalf("expected ErrUnavailable, got %v", err)
		}
		info := s.sessions["sess"]
		info.baselineCache.mu.Lock()
		cachedCount := len(info.baselineCache.entries)
		info.baselineCache.mu.Unlock()
		if cachedCount != 0 {
			t.Fatalf("error poisoned cache: entries=%d", cachedCount)
		}

		if err := os.Rename(backupPath, segPath); err != nil {
			t.Fatal(err)
		}
		if b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one"); err != nil || b != 42 || n != 3 {
			t.Fatalf("after restore=(%d,%d,%v)", b, n, err)
		}
		assertZeroFileIO(t, measureFileIO(func() {
			b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
			if err != nil || b != 42 || n != 3 {
				t.Fatalf("warm after restore=(%d,%d,%v)", b, n, err)
			}
		}), "warm after restore")
	})

	t.Run("normalized_keys_share_cache", func(t *testing.T) {
		longSource := "src-" + strings.Repeat("x", wsaudit.IdentifierMaxBytes+16)
		normSource := wsaudit.NormalizeID(longSource)
		if longSource == normSource {
			t.Fatal("fixture did not normalize long source")
		}
		s := windowStore(t)
		mustAppend(t, s, manualCutItem("sess", 1, longSource, 31, 9))
		flush(t, s)
		unloadSession(t, s, "sess")

		if b, n, err := s.RecoverCompactionBaseline(ctx, "sess", longSource); err != nil || b != 31 || n != 9 {
			t.Fatal(b, n, err)
		}
		info := s.sessions["sess"]
		info.baselineCache.mu.Lock()
		_, hasNorm := info.baselineCache.entries[normSource]
		_, hasRaw := info.baselineCache.entries[longSource]
		info.baselineCache.mu.Unlock()
		if !hasNorm || hasRaw {
			t.Fatalf("cache keyed unexpectedly: hasNorm=%v hasRaw=%v", hasNorm, hasRaw)
		}
		assertZeroFileIO(t, measureFileIO(func() {
			b, n, err := s.RecoverCompactionBaseline(ctx, "sess", longSource)
			if err != nil || b != 31 || n != 9 {
				t.Fatalf("normalized key miss: (%d,%d,%v)", b, n, err)
			}
		}), "normalized key hit")
	})
}

func TestCompactionBaselineCacheCoalescingAndBounds(t *testing.T) {
	ctx := context.Background()

	t.Run("concurrent_cold_misses_coalesce", func(t *testing.T) {
		s := windowStore(t)
		mustAppend(t, s, manualCutItem("sess", 1, "holder:one", 42, 3))
		flush(t, s)
		unloadSession(t, s, "sess")

		entered, release := make(chan struct{}), make(chan struct{})
		origGap := compactionBaselineScanGap
		var once, free sync.Once
		compactionBaselineScanGap = func() {
			once.Do(func() {
				close(entered)
				<-release
			})
		}
		t.Cleanup(func() {
			free.Do(func() { close(release) })
			compactionBaselineScanGap = origGap
		})

		type res struct {
			b, n uint64
			err  error
		}
		results := make(chan res, 4)
		var wg sync.WaitGroup
		var ioDelta map[string]int64
		ioDelta = measureFileIO(func() {
			wg.Add(1)
			go func() {
				defer wg.Done()
				b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
				results <- res{b, n, err}
			}()
			wstestutil.WaitSignal(t, "leader paused in scan gap", entered)
			for i := 0; i < 3; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
					results <- res{b, n, err}
				}()
			}
			info := s.sessions["sess"]
			wstestutil.Wait(t, "flight registered", func() (bool, string) {
				info.baselineCache.mu.Lock()
				f := info.baselineCache.flights["holder:one"]
				info.baselineCache.mu.Unlock()
				return f != nil, "waiting for leader flight"
			})
			free.Do(func() { close(release) })
			wg.Wait()
		})
		close(results)
		for r := range results {
			if r.err != nil || r.b != 42 || r.n != 3 {
				t.Fatalf("coalesced result=%+v", r)
			}
		}
		if ioDelta["file_io_open_file"] != 1 {
			t.Fatalf("expected 1 open_file across 4 concurrent readers, got %v", ioDelta)
		}
	})

	t.Run("leader_cancel_does_not_fail_waiter", func(t *testing.T) {
		s := windowStore(t)
		mustAppend(t, s, manualCutItem("sess", 1, "holder:one", 42, 3))
		flush(t, s)
		unloadSession(t, s, "sess")

		entered, release := make(chan struct{}), make(chan struct{})
		origGap, origWait := compactionBaselineScanGap, compactionBaselineWaitGap
		joined := make(chan struct{})
		var joinedOnce sync.Once
		var workers sync.WaitGroup
		compactionBaselineWaitGap = func() { joinedOnce.Do(func() { close(joined) }) }
		var once, free sync.Once
		compactionBaselineScanGap = func() {
			once.Do(func() {
				close(entered)
				<-release
			})
		}
		t.Cleanup(func() {
			free.Do(func() { close(release) })
			workers.Wait()
			compactionBaselineScanGap = origGap
			compactionBaselineWaitGap = origWait
		})

		ctxLeader, cancelLeader := context.WithCancel(ctx)
		t.Cleanup(cancelLeader)
		leaderDone := make(chan error, 1)
		waiterDone := make(chan error, 1)
		workers.Add(1)
		go func() {
			defer workers.Done()
			_, _, err := s.RecoverCompactionBaseline(ctxLeader, "sess", "holder:one")
			leaderDone <- err
		}()
		wstestutil.WaitSignal(t, "leader entered scan gap", entered)
		workers.Add(1)
		go func() {
			defer workers.Done()
			b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
			if err == nil && (b != 42 || n != 3) {
				err = fmt.Errorf("got (%d,%d)", b, n)
			}
			waiterDone <- err
		}()
		wstestutil.WaitSignal(t, "waiter joined leader flight", joined)
		cancelLeader()
		free.Do(func() { close(release) })
		var lErr, wErr error
		wstestutil.Wait(t, "leader finished", func() (bool, string) {
			select {
			case lErr = <-leaderDone:
				return true, ""
			default:
				return false, "waiting"
			}
		})
		wstestutil.Wait(t, "waiter finished", func() (bool, string) {
			select {
			case wErr = <-waiterDone:
				return true, ""
			default:
				return false, "waiting"
			}
		})
		if !errors.Is(lErr, context.Canceled) {
			t.Fatalf("leader err=%v, want context.Canceled", lErr)
		}
		if wErr != nil {
			t.Fatalf("waiter failed after leader cancel: %v", wErr)
		}
	})

	t.Run("delayed_flight_cannot_displace_newer_cache", func(t *testing.T) {
		s := windowStore(t)
		mustAppend(t, s, manualCutItem("sess", 1, "holder:one", 42, 3))
		flush(t, s)
		unloadSession(t, s, "sess")

		entered, release := make(chan struct{}), make(chan struct{})
		origPub := compactionBaselinePublishGap
		var triggered atomic.Bool
		var free sync.Once
		compactionBaselinePublishGap = func() {
			if triggered.CompareAndSwap(false, true) {
				close(entered)
				<-release
			}
		}
		t.Cleanup(func() {
			free.Do(func() { close(release) })
			compactionBaselinePublishGap = origPub
		})

		type res struct {
			b, n uint64
			err  error
		}
		delayedDone := make(chan res, 1)
		go func() {
			b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
			delayedDone <- res{b, n, err}
		}()
		wstestutil.WaitSignal(t, "delayed flight paused before publish", entered)

		// Advance generation and populate newer cache at G2 while Leader 1 is paused.
		mustAppend(t, s, manualCutItem("sess", 2, "holder:one", 99, 7))
		flush(t, s)
		unloadSession(t, s, "sess")
		if b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one"); err != nil || b != 99 || n != 7 {
			t.Fatalf("newer generation=(%d,%d,%v)", b, n, err)
		}

		// Release delayed flight from G1: it must not clear or overwrite G2 cache.
		free.Do(func() { close(release) })
		var dRes res
		wstestutil.Wait(t, "delayed flight completed", func() (bool, string) {
			select {
			case dRes = <-delayedDone:
				return true, ""
			default:
				return false, "waiting"
			}
		})
		if dRes.err != nil || dRes.b != 99 || dRes.n != 7 {
			t.Fatalf("delayed flight returned stale=%+v, want (99,7)", dRes)
		}
		assertZeroFileIO(t, measureFileIO(func() {
			b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
			if err != nil || b != 99 || n != 7 {
				t.Fatalf("cache displaced by delayed flight: (%d,%d,%v)", b, n, err)
			}
		}), "newer cache intact after delayed flight")
	})

	t.Run("entry_count_bounded", func(t *testing.T) {
		s := windowStore(t)
		mustAppend(t, s, manualCutItem("sess", 1, "holder:one", 42, 3))
		flush(t, s)
		unloadSession(t, s, "sess")

		for i := 0; i < maxCompactionBaselineCacheEntries+30; i++ {
			b, n, err := s.RecoverCompactionBaseline(ctx, "sess", fmt.Sprintf("absent-%d", i))
			if err != nil || b != 0 || n != 0 {
				t.Fatalf("query %d=(%d,%d,%v)", i, b, n, err)
			}
		}
		info := s.sessions["sess"]
		info.baselineCache.mu.Lock()
		nEntries := len(info.baselineCache.entries)
		info.baselineCache.mu.Unlock()
		if nEntries > maxCompactionBaselineCacheEntries {
			t.Fatalf("cache entries=%d exceeds bound %d", nEntries, maxCompactionBaselineCacheEntries)
		}
	})

	t.Run("error_publish_mutation_retries_leader_and_waiter", func(t *testing.T) {
		s := windowStore(t)
		mustAppend(t, s, manualCutItem("sess", 1, "holder:one", 42, 3))
		flush(t, s)
		unloadSession(t, s, "sess")

		segs, _, err := listSegments(filepath.Join(s.opts.Root, "sess"))
		if err != nil || len(segs) != 1 {
			t.Fatalf("segs=%+v err=%v", segs, err)
		}
		segPath := filepath.Join(s.opts.Root, "sess", segmentName(segs[0].seq))
		backupPath := segPath + ".bak"
		if err := os.Rename(segPath, backupPath); err != nil {
			t.Fatal(err)
		}
		restored := false
		t.Cleanup(func() {
			if !restored {
				_ = os.Rename(backupPath, segPath)
			}
		})

		pubEntered, pubRelease := make(chan struct{}), make(chan struct{})
		waitEntered := make(chan struct{})
		origPub, origWait := compactionBaselinePublishGap, compactionBaselineWaitGap
		var pubTriggered, waitTriggered atomic.Bool
		var freePub sync.Once
		compactionBaselinePublishGap = func() {
			if pubTriggered.CompareAndSwap(false, true) {
				close(pubEntered)
				<-pubRelease
			}
		}
		compactionBaselineWaitGap = func() {
			if waitTriggered.CompareAndSwap(false, true) {
				close(waitEntered)
			}
		}
		t.Cleanup(func() {
			freePub.Do(func() { close(pubRelease) })
			compactionBaselinePublishGap = origPub
			compactionBaselineWaitGap = origWait
		})

		type res struct {
			b, n uint64
			err  error
		}
		leaderDone, waiterDone := make(chan res, 1), make(chan res, 1)
		go func() {
			b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
			leaderDone <- res{b, n, err}
		}()
		wstestutil.WaitSignal(t, "leader failed scan paused before publish", pubEntered)

		go func() {
			b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
			waiterDone <- res{b, n, err}
		}()
		wstestutil.WaitSignal(t, "waiter joined failing flight", waitEntered)

		if err := os.Rename(backupPath, segPath); err != nil {
			t.Fatal(err)
		}
		restored = true
		mustAppend(t, s, manualCutItem("sess", 2, "holder:one", 99, 7))
		flush(t, s)
		unloadSession(t, s, "sess")

		freePub.Do(func() { close(pubRelease) })
		for name, ch := range map[string]chan res{"leader": leaderDone, "waiter": waiterDone} {
			var got res
			wstestutil.Wait(t, name+" completed", func() (bool, string) {
				select {
				case got = <-ch:
					return true, ""
				default:
					return false, "waiting"
				}
			})
			if got.err != nil || got.b != 99 || got.n != 7 {
				t.Fatalf("%s=%+v, want (99,7,nil)", name, got)
			}
		}
	})

	t.Run("error_publish_inventory_mutation_retries", func(t *testing.T) {
		s := windowStore(t)
		mustAppend(t, s, manualCutItem("sess", 1, "holder:one", 42, 3))
		flush(t, s)
		unloadSession(t, s, "sess")

		segs, _, err := listSegments(filepath.Join(s.opts.Root, "sess"))
		if err != nil || len(segs) != 1 {
			t.Fatalf("segs=%+v err=%v", segs, err)
		}
		segPath := filepath.Join(s.opts.Root, "sess", segmentName(segs[0].seq))
		backupPath := segPath + ".bak"
		if err := os.Rename(segPath, backupPath); err != nil {
			t.Fatal(err)
		}
		restored := false
		t.Cleanup(func() {
			if !restored {
				_ = os.Rename(backupPath, segPath)
			}
		})

		pubEntered, pubRelease := make(chan struct{}), make(chan struct{})
		origPub := compactionBaselinePublishGap
		var pubTriggered atomic.Bool
		var freePub sync.Once
		compactionBaselinePublishGap = func() {
			if pubTriggered.CompareAndSwap(false, true) {
				close(pubEntered)
				<-pubRelease
			}
		}
		t.Cleanup(func() {
			freePub.Do(func() { close(pubRelease) })
			compactionBaselinePublishGap = origPub
		})

		type res struct {
			b, n uint64
			err  error
		}
		leaderDone := make(chan res, 1)
		go func() {
			b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
			leaderDone <- res{b, n, err}
		}()
		wstestutil.WaitSignal(t, "leader failed scan paused before publish", pubEntered)

		if err := os.Rename(backupPath, segPath); err != nil {
			t.Fatal(err)
		}
		restored = true
		s.segments.changed("sess")

		freePub.Do(func() { close(pubRelease) })
		var got res
		wstestutil.Wait(t, "leader retried after inventory mutation", func() (bool, string) {
			select {
			case got = <-leaderDone:
				return true, ""
			default:
				return false, "waiting"
			}
		})
		if got.err != nil || got.b != 42 || got.n != 3 {
			t.Fatalf("leader=%+v, want (42,3,nil)", got)
		}
	})

	t.Run("error_publish_close_returns_err_closed", func(t *testing.T) {
		s := windowStore(t)
		mustAppend(t, s, manualCutItem("sess", 1, "holder:one", 42, 3))
		flush(t, s)
		unloadSession(t, s, "sess")

		segs, _, err := listSegments(filepath.Join(s.opts.Root, "sess"))
		if err != nil || len(segs) != 1 {
			t.Fatalf("segs=%+v err=%v", segs, err)
		}
		segPath := filepath.Join(s.opts.Root, "sess", segmentName(segs[0].seq))
		backupPath := segPath + ".bak"
		if err := os.Rename(segPath, backupPath); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Rename(backupPath, segPath) })

		pubEntered, pubRelease := make(chan struct{}), make(chan struct{})
		waitEntered := make(chan struct{})
		origPub, origWait := compactionBaselinePublishGap, compactionBaselineWaitGap
		var pubTriggered, waitTriggered atomic.Bool
		var freePub sync.Once
		compactionBaselinePublishGap = func() {
			if pubTriggered.CompareAndSwap(false, true) {
				close(pubEntered)
				<-pubRelease
			}
		}
		compactionBaselineWaitGap = func() {
			if waitTriggered.CompareAndSwap(false, true) {
				close(waitEntered)
			}
		}
		t.Cleanup(func() {
			freePub.Do(func() { close(pubRelease) })
			compactionBaselinePublishGap = origPub
			compactionBaselineWaitGap = origWait
		})

		leaderDone, waiterDone := make(chan error, 1), make(chan error, 1)
		go func() {
			_, _, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
			leaderDone <- err
		}()
		wstestutil.WaitSignal(t, "leader failed scan paused before publish", pubEntered)

		go func() {
			_, _, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
			waiterDone <- err
		}()
		wstestutil.WaitSignal(t, "waiter joined failing flight", waitEntered)

		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		freePub.Do(func() { close(pubRelease) })

		for name, ch := range map[string]chan error{"leader": leaderDone, "waiter": waiterDone} {
			var got error
			wstestutil.Wait(t, name+" returned on Close", func() (bool, string) {
				select {
				case got = <-ch:
					return true, ""
				default:
					return false, "waiting"
				}
			})
			if !errors.Is(got, ErrClosed) {
				t.Fatalf("%s err=%v, want ErrClosed", name, got)
			}
		}
	})

	t.Run("post_finish_waiter_error_revalidation", func(t *testing.T) {
		s := windowStore(t)
		mustAppend(t, s, manualCutItem("sess", 1, "holder:one", 42, 3))
		flush(t, s)
		unloadSession(t, s, "sess")

		segs, _, err := listSegments(filepath.Join(s.opts.Root, "sess"))
		if err != nil || len(segs) != 1 {
			t.Fatalf("segs=%+v err=%v", segs, err)
		}
		segPath := filepath.Join(s.opts.Root, "sess", segmentName(segs[0].seq))
		backupPath := segPath + ".bak"
		if err := os.Rename(segPath, backupPath); err != nil {
			t.Fatal(err)
		}
		restored := false
		t.Cleanup(func() {
			if !restored {
				_ = os.Rename(backupPath, segPath)
			}
		})

		scanEntered, scanRelease := make(chan struct{}), make(chan struct{})
		waitEntered := make(chan struct{})
		doneEntered, doneRelease := make(chan struct{}), make(chan struct{})
		origScan, origWait, origDone := compactionBaselineScanGap, compactionBaselineWaitGap, compactionBaselineWaitDoneGap
		var scanTrig, waitTrig, doneTrig atomic.Bool
		var freeScan, freeDone sync.Once
		compactionBaselineScanGap = func() {
			if scanTrig.CompareAndSwap(false, true) {
				close(scanEntered)
				<-scanRelease
			}
		}
		compactionBaselineWaitGap = func() {
			if waitTrig.CompareAndSwap(false, true) {
				close(waitEntered)
			}
		}
		compactionBaselineWaitDoneGap = func() {
			if doneTrig.CompareAndSwap(false, true) {
				close(doneEntered)
				<-doneRelease
			}
		}
		t.Cleanup(func() {
			freeScan.Do(func() { close(scanRelease) })
			freeDone.Do(func() { close(doneRelease) })
			compactionBaselineScanGap = origScan
			compactionBaselineWaitGap = origWait
			compactionBaselineWaitDoneGap = origDone
		})

		type res struct {
			b, n uint64
			err  error
		}
		leaderDone, waiterDone := make(chan res, 1), make(chan res, 1)
		go func() {
			b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
			leaderDone <- res{b, n, err}
		}()
		wstestutil.WaitSignal(t, "leader entered failing scan", scanEntered)

		go func() {
			b, n, err := s.RecoverCompactionBaseline(ctx, "sess", "holder:one")
			waiterDone <- res{b, n, err}
		}()
		wstestutil.WaitSignal(t, "waiter joined failing flight", waitEntered)

		// Finish leader scan with valid fence so flight.err is published as ErrUnavailable,
		// then pause waiter at doneEntered before checking flight.err.
		freeScan.Do(func() { close(scanRelease) })
		wstestutil.WaitSignal(t, "waiter woke from finished error flight", doneEntered)
		var lRes res
		wstestutil.Wait(t, "leader returned ErrUnavailable", func() (bool, string) {
			select {
			case lRes = <-leaderDone:
				return true, ""
			default:
				return false, "waiting"
			}
		})
		if !errors.Is(lRes.err, ErrUnavailable) {
			t.Fatalf("leader err=%v, want ErrUnavailable", lRes.err)
		}

		// Restore and advance generation before waiter evaluates flight.err.
		if err := os.Rename(backupPath, segPath); err != nil {
			t.Fatal(err)
		}
		restored = true
		mustAppend(t, s, manualCutItem("sess", 2, "holder:one", 99, 7))
		flush(t, s)
		unloadSession(t, s, "sess")
		freeDone.Do(func() { close(doneRelease) })

		var wRes res
		wstestutil.Wait(t, "waiter retried after post-finish mutation", func() (bool, string) {
			select {
			case wRes = <-waiterDone:
				return true, ""
			default:
				return false, "waiting"
			}
		})
		if wRes.err != nil || wRes.b != 99 || wRes.n != 7 {
			t.Fatalf("waiter=%+v, want (99,7,nil)", wRes)
		}
	})
}
