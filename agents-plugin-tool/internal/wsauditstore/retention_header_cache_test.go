package wsauditstore

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func seedMultiSegmentSession(t *testing.T, count int, mutate func(*Options)) (*Store, *fakeClock) {
	t.Helper()
	clock := &fakeClock{now: time.Date(2026, 12, 9, 1, 0, 0, 0, time.UTC)}
	s, _ := openTest(t, tempRoot(t), func(o *Options) {
		o.Now = clock.Now
		o.DeferFirstSweep = true
		o.IdleCheckInterval = -1
		o.Limits = Limits{
			SessionBytes: 64 << 20,
			TotalBytes:   64 << 20,
			RawBytes:     64 << 20,
			Retention:    7 * 24 * time.Hour,
			BodyBytes:    4096,
		}
		if mutate != nil {
			mutate(o)
		}
	})
	for i := 1; i <= count; i++ {
		clock.Advance(time.Second)
		kind := wsaudit.KindToolResult
		if i > 1 {
			kind = wsaudit.KindCompaction
		}
		ev := sourced("sess", uint64(i), kind)
		ev.Out = fmt.Sprintf("segment-%02d-payload", i)
		mustAppend(t, s, ev)
		flush(t, s)
	}
	return s, clock
}

func diffIOCounters(before, after map[string]int64) map[string]int64 {
	out := make(map[string]int64, len(after))
	for k, v := range after {
		if d := v - before[k]; d > 0 {
			out[k] = d
		}
	}
	return out
}

func TestRetentionHeaderCacheLinearProbesAcrossFreezes(t *testing.T) {
	for _, tc := range []struct {
		name           string
		cold           bool
		prewarmCold    bool
		maxHeadProbes  int
		maxDirReads    int
		maxTailReads   int
		maxFileIOTotal int64
		maxFileOpens   int64
		maxFileReads   int64
	}{
		{
			// 17 segments: 16 sealed + 1 active tail. Each RAW segment header
			// is validated once across all 16 freezes (was 168 readHead, 608 total I/O).
			name:           "loaded",
			cold:           false,
			maxHeadProbes:  17,
			maxDirReads:    0,
			maxTailReads:   0,
			maxFileIOTotal: 250,
			maxFileOpens:   60,
			maxFileReads:   35,
		},
		{
			// Cold unload without pre-warmed retentionMetadata: retentionRecoveryPoint
			// runs once (2 readDir + 18 head scans + 1 tail read), freeze #1 checkpoints
			// unrecorded cold history once (1 tail read, 0 readDir), and freezes #2..#16
			// take the cold fast-path (0 readDir, 0 tail reads, O(N) header probes = 17)
			// (was 338 readHead, 34 readDir, 17 readFile, 983 total I/O).
			name:           "cold",
			cold:           true,
			maxHeadProbes:  35,
			maxDirReads:    2,
			maxTailReads:   2,
			maxFileIOTotal: 270,
			maxFileOpens:   70,
			maxFileReads:   35,
		},
		{
			// Cold session whose retentionMetadata was validated before unload:
			// all 16 cold freezes run with 0 readDir, 1 initial tail read (0 on freezes
			// #2..#16), and exactly 17 readHead probes (1 per RAW segment).
			name:           "cold_prewarmed",
			cold:           true,
			prewarmCold:    true,
			maxHeadProbes:  17,
			maxDirReads:    0,
			maxTailReads:   1,
			maxFileIOTotal: 235,
			maxFileOpens:   52,
			maxFileReads:   35,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const totalSegs = 17 // 16 sealed + 1 active tail
			const wantFrozen = totalSegs - 1
			s, _ := seedMultiSegmentSession(t, totalSegs, nil)
			windowWriter(t, s, func() error {
				info := s.sessions["sess"]
				s.retentionStarted = true
				s.limits.RawBytes = 1
				if tc.prewarmCold {
					// Populate retentionMetadata while loaded for these limits, then unload with empty header cache.
					if _, err := s.retentionState(info); err != nil {
						return err
					}
					info.retentionHeaders = nil
				}
				if tc.cold {
					s.unloadRing(info, false, s.opts.Now(), nil)
				}

				origReadHead := readHead
				origReadDir := readDir
				origReadFile := readFile
				defer func() {
					readHead = origReadHead
					readDir = origReadDir
					readFile = origReadFile
				}()
				var headProbes, dirReads, tailReads int
				readHead = func(path string, n int) ([]byte, error) {
					headProbes++
					return origReadHead(path, n)
				}
				readDir = func(dir string) ([]fs.DirEntry, error) {
					dirReads++
					return origReadDir(dir)
				}
				readFile = func(path string) ([]byte, error) {
					tailReads++
					return origReadFile(path)
				}

				before := wsstate.FileIOCounters()
				s.retentionPass()
				after := wsstate.FileIOCounters()
				diff := diffIOCounters(before, after)

				entries, _ := s.segments.snapshot("sess")
				var rawCount, archCount int
				for _, seg := range entries {
					if seg.raw {
						rawCount++
					}
					if seg.archiveName != "" {
						archCount++
					}
				}
				t.Logf("AFTER %s (N=%d freezes of %d segs): rawLeft=%d archived=%d readHead=%d readDir=%d readFile=%d file_io_total=%d open=%d read=%d stat=%d write=%d remove=%d rename=%d",
					tc.name, wantFrozen, totalSegs, rawCount, archCount, headProbes, dirReads, tailReads,
					diff["file_io_total"], diff["file_io_open_file"], diff["file_io_read"],
					diff["file_io_stat"], diff["file_io_write"], diff["file_io_remove"], diff["file_io_rename"])

				if rawCount != 1 || archCount != wantFrozen {
					return fmt.Errorf("unexpected segment state: raw=%d archived=%d", rawCount, archCount)
				}
				if headProbes > tc.maxHeadProbes {
					return fmt.Errorf("readHead=%d exceeds O(N) bound %d", headProbes, tc.maxHeadProbes)
				}
				if dirReads > tc.maxDirReads {
					return fmt.Errorf("readDir=%d exceeds bound %d", dirReads, tc.maxDirReads)
				}
				if tailReads > tc.maxTailReads {
					return fmt.Errorf("readFile=%d exceeds bound %d", tailReads, tc.maxTailReads)
				}
				if diff["file_io_total"] > tc.maxFileIOTotal {
					return fmt.Errorf("file_io_total=%d exceeds bound %d", diff["file_io_total"], tc.maxFileIOTotal)
				}
				if diff["file_io_open_file"] > tc.maxFileOpens {
					return fmt.Errorf("file_io_open_file=%d exceeds bound %d", diff["file_io_open_file"], tc.maxFileOpens)
				}
				if diff["file_io_read"] > tc.maxFileReads {
					return fmt.Errorf("file_io_read=%d exceeds bound %d", diff["file_io_read"], tc.maxFileReads)
				}
				// Pass-scoped header cache must be cleared once retentionPass exits.
				if info.retentionHeaders != nil {
					return fmt.Errorf("pass-scoped header cache leaked after retentionPass: %+v", info.retentionHeaders)
				}
				return nil
			})
			state := s.historyState("sess")
			if !state.Known || !state.ArchivedPrefix || state.ArchiveSegments != wantFrozen || state.Cut || !state.WindowKnown || state.WindowSeq != totalSegs {
				t.Fatalf("historyState after N freezes: %+v", state)
			}
			retentionAccounting(t, s)
		})
	}
}

func TestRetentionHeaderCacheKeyInvalidationAndRestart(t *testing.T) {
	s, _ := seedMultiSegmentSession(t, 3, nil)
	windowWriter(t, s, func() error {
		info := s.sessions["sess"]
		s.retentionStarted = true

		// Within one active validation pass, unchanged siblings stay memoized while
		// key mutations and unlinks invalidate only the affected segment.
		endPass := info.beginValidationPass()
		if err := s.freezeRingReadable(info); err != nil {
			endPass()
			return err
		}
		entries, _ := s.segments.snapshot("sess")
		bySeq := make(map[uint64]retainedSegment, len(entries))
		for _, seg := range entries {
			if seg.raw {
				bySeq[seg.id.seq] = seg
			}
		}
		if len(bySeq) != 3 {
			endPass()
			return fmt.Errorf("expected 3 RAW segments, got %d", len(bySeq))
		}

		origReadHead := readHead
		defer func() { readHead = origReadHead }()
		var probed []string
		readHead = func(path string, n int) ([]byte, error) {
			probed = append(probed, filepath.Base(path))
			return origReadHead(path, n)
		}

		// Nested freezeRingReadable within the same pass: 0 probes.
		if err := s.freezeRingReadable(info); err != nil {
			endPass()
			return err
		}
		if len(probed) != 0 {
			endPass()
			return fmt.Errorf("unchanged segments reprobed within pass: %v", probed)
		}

		// Mutating each immutable key component of seg 2 misses ONLY seg 2; siblings 1 & 3 stay cached.
		seg2 := bySeq[2]
		variants := []retainedSegment{
			func() retainedSegment { c := seg2; c.rawSize++; return c }(),
			func() retainedSegment { c := seg2; c.id.seal++; return c }(),
			func() retainedSegment { c := seg2; c.sealed = !c.sealed; return c }(),
		}
		for i, mutated := range variants {
			if _, ok := info.cachedRawHeader(mutated); ok {
				endPass()
				return fmt.Errorf("variant %d unexpectedly hit cache", i)
			}
			if _, ok := info.cachedRawHeader(bySeq[1]); !ok {
				endPass()
				return fmt.Errorf("variant %d invalidated sibling seg 1", i)
			}
			if _, ok := info.cachedRawHeader(bySeq[3]); !ok {
				endPass()
				return fmt.Errorf("variant %d invalidated sibling seg 3", i)
			}
		}

		// Appending to active tail (seg 3) invalidates only seg 3, not sealed siblings 1 & 2.
		if err := s.appendEvent(sourced("sess", 4, wsaudit.KindToolResult).Envelope, nil, wsaudit.SourceID{}, false); err != nil {
			endPass()
			return err
		}
		probed = nil
		if err := s.freezeRingReadable(info); err != nil {
			endPass()
			return err
		}
		if len(probed) != 1 || probed[0] != segmentName(3) {
			endPass()
			return fmt.Errorf("tail append probed %v, want only [%s]", probed, segmentName(3))
		}

		// Freezing seg 1 inside the same pass forgets seg 1 and keeps seg 2 & seg 3 memoized.
		probed = nil
		if err := s.freezeSegment(bySeq[1].id); err != nil {
			endPass()
			return err
		}
		if len(probed) != 0 {
			endPass()
			return fmt.Errorf("freezeSegment of cached seg 1 within pass probed %v", probed)
		}
		if _, ok := info.retentionHeaders.raw[1]; ok {
			endPass()
			return fmt.Errorf("unlinked seg 1 still in rawHeaderCache")
		}
		if _, ok := info.retentionHeaders.raw[2]; !ok {
			endPass()
			return fmt.Errorf("unchanged sibling seg 2 missing from rawHeaderCache")
		}
		if _, ok := info.retentionHeaders.raw[3]; !ok {
			endPass()
			return fmt.Errorf("unchanged sibling seg 3 missing from rawHeaderCache")
		}

		// Closing the outermost pass clears all proofs so the next standalone call
		// always revalidates fresh from disk.
		endPass()
		if info.retentionHeaders != nil {
			return fmt.Errorf("header cache not cleared on pass exit")
		}
		probed = nil
		if err := s.freezeRingReadable(info); err != nil {
			return err
		}
		if len(probed) != 2 {
			return fmt.Errorf("fresh standalone freezeRingReadable probed %v, want 2 RAW segments", probed)
		}
		if info.retentionHeaders != nil {
			return fmt.Errorf("standalone freezeRingReadable leaked header cache")
		}
		return nil
	})

	// Restart starts with an empty RAM-only cache and revalidates from disk.
	root := s.opts.Root
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, _ := openTest(t, root, func(o *Options) {
		o.DeferFirstSweep = true
		o.IdleCheckInterval = -1
	})
	windowWriter(t, reopened, func() error {
		info := reopened.sessions["sess"]
		if info.retentionHeaders != nil {
			return fmt.Errorf("RAM header cache survived restart")
		}
		origReadHead := readHead
		defer func() { readHead = origReadHead }()
		probes := 0
		readHead = func(path string, n int) ([]byte, error) {
			probes++
			return origReadHead(path, n)
		}
		if err := reopened.freezeRingReadable(info); err != nil {
			return err
		}
		if probes != 2 {
			return fmt.Errorf("restart revalidated %d RAW segments, want 2", probes)
		}
		if info.retentionHeaders != nil {
			return fmt.Errorf("restarted standalone freezeRingReadable leaked header cache")
		}
		return nil
	})
}

func TestRetentionHeaderCacheFailsClosedCorruptAndNewer(t *testing.T) {
	cases := []struct {
		name      string
		content   string
		wantNewer bool
	}{
		{name: "newer_v2", content: `{"t":"h","v":2,"session":"sess","state":{}}` + "\n", wantNewer: true},
		{name: "newer_v2_reordered", content: `{"v":2,"t":"h","session":"sess"}` + "\n", wantNewer: true},
		{name: "newer_v2_torn", content: `{"v":2,"t":"h","session":"sess"`, wantNewer: true},
		{name: "corrupt_json", content: "not json at all\n"},
		{name: "torn_v1_no_newline", content: `{"t":"h","v":1,"session":"sess"`},
		{name: "bad_state_type", content: `{"t":"h","v":1,"session":"sess","state":"broken"}` + "\n"},
		{name: "wrong_session", content: `{"t":"h","v":1,"session":"other","state":{}}` + "\n"},
		{name: "missing_state", content: `{"t":"h","v":1,"session":"sess"}` + "\n"},
		{name: "zero_version", content: `{"t":"h","v":0,"session":"sess","state":{}}` + "\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, first, _ := archiveSeed(t, nil)
			windowWriter(t, s, func() error {
				info := s.sessions["sess"]
				path := filepath.Join(s.opts.Root, "sess", segmentName(1))
				if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
					return err
				}
				origReadHead := readHead
				defer func() { readHead = origReadHead }()
				probes := 0
				readHead = func(p string, n int) ([]byte, error) {
					if p == path {
						probes++
					}
					return origReadHead(p, n)
				}

				_, err := s.validateRawHeader(info, first)
				if err == nil {
					return fmt.Errorf("expected validation failure for %s", tc.name)
				}
				if tc.wantNewer {
					if !errors.Is(err, ErrNewerFormat) || !info.newer {
						return fmt.Errorf("newer header: err=%v info.newer=%v", err, info.newer)
					}
				} else if info.newer {
					return fmt.Errorf("corrupt non-newer header set info.newer=true")
				}
				if info.retentionHeaders != nil {
					if _, cached := info.retentionHeaders.raw[first.id.seq]; cached {
						return fmt.Errorf("failed header was cached")
					}
				}
				// Re-probing must hit disk again (failures are never cached).
				if _, err := s.validateRawHeader(info, first); err == nil {
					return fmt.Errorf("second validateRawHeader unexpectedly succeeded")
				}
				if probes != 2 {
					return fmt.Errorf("probes=%d want 2 (failures must not be cached)", probes)
				}
				if err := s.freezeRingReadable(info); err == nil {
					return fmt.Errorf("freezeRingReadable did not fail closed")
				}
				return nil
			})
		})
	}

	t.Run("cold_read_error_logs_and_recovers_on_sweep", func(t *testing.T) {
		s, first, _ := archiveSeed(t, func(o *Options) {
			o.DeferFirstSweep = true
		})
		root := s.opts.Root
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		reopened, log := openTest(t, root, func(o *Options) {
			o.DeferFirstSweep = true
			o.IdleCheckInterval = -1
		})
		windowWriter(t, reopened, func() error {
			info := reopened.sessions["sess"]
			reopened.retentionStarted = true
			origReadHead := readHead
			defer func() { readHead = origReadHead }()
			fail := true
			readHead = func(path string, n int) ([]byte, error) {
				if fail && filepath.Base(path) == segmentName(1) {
					return nil, fs.ErrPermission
				}
				return origReadHead(path, n)
			}
			if err := reopened.freezeSegment(first.id); !errors.Is(err, fs.ErrPermission) {
				return fmt.Errorf("cold readHead error=%v want ErrPermission", err)
			}
			if !strings.Contains(log.String(), "cannot read its segment headers") {
				return fmt.Errorf("cold header read error missing log line: %s", log.String())
			}
			if !info.evictFailed || info.newer {
				return fmt.Errorf("cold read error state: evictFailed=%v newer=%v", info.evictFailed, info.newer)
			}
			if info.retentionHeaders != nil {
				if _, cached := info.retentionHeaders.raw[1]; cached {
					return fmt.Errorf("read error cached header")
				}
			}
			// Clear transient fault and recover via sweep.
			fail = false
			reopened.sweep()
			if err := reopened.freezeSegment(first.id); err != nil {
				return fmt.Errorf("freeze after transient error cleared: %w", err)
			}
			return nil
		})
	})
}

func TestRetentionHeaderCacheReconcileVerifyCachingAndBuffering(t *testing.T) {
	s, first, raw := archiveSeed(t, nil)
	raw = append(raw, bytes.Repeat([]byte("\n"), (64<<10)+17-len(raw))...)
	archiveFreeze(t, s, first.id)
	seg := archiveEntry(t, s, first.id)
	archiveRestoreRaw(t, s, first, raw)
	var gzBuf bytes.Buffer
	gz := gzip.NewWriter(&gzBuf)
	if _, err := gz.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.opts.ArchiveRoot, "sess", seg.archiveName), gzBuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	root := s.opts.Root
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, log := openTest(t, root, func(o *Options) {
		o.DeferFirstSweep = true
		o.IdleCheckInterval = -1
	})
	windowWriter(t, reopened, func() error {
		reopened.retentionStarted = true
		info := reopened.sessions["sess"]
		origRemove := removeFile
		origReadHead := readHead
		defer func() {
			removeFile = origRemove
			readHead = origReadHead
		}()
		failRemove := true
		removeFile = func(path string) error {
			if failRemove && filepath.Base(path) == segmentName(1) {
				return errors.New("injected unlink lock")
			}
			return origRemove(path)
		}
		var headProbes int
		readHead = func(path string, n int) ([]byte, error) {
			headProbes++
			return origReadHead(path, n)
		}

		// Pass 1: buffered verifyArchive succeeds, unlink fails, and pass closes cleanly.
		before1 := wsstate.FileIOCounters()
		reopened.reconcileArchives()
		after1 := wsstate.FileIOCounters()
		d1 := diffIOCounters(before1, after1)

		if info.retentionHeaders != nil {
			return fmt.Errorf("reconcileArchives leaked pass-scoped cache on exit")
		}
		// 64 KiB buffered RAW + gzip reads must be bounded (<= 6 reads, not 4 KiB unbuffered chunks).
		if d1["file_io_read"] > 6 {
			return fmt.Errorf("reconcile pass1 file_io_read=%d exceeds buffered bound 6", d1["file_io_read"])
		}

		// Within a single active pass, repeated verifyArchiveCached deduplicates (0 opens/reads).
		entries, _ := reopened.segments.snapshot("sess")
		var dual retainedSegment
		for _, e := range entries {
			if e.raw && e.id.seq == 1 && e.archiveName != "" {
				dual = e
			}
		}
		rawPath := filepath.Join(reopened.opts.Root, "sess", segmentName(1))
		endWithin := info.beginValidationPass()
		if err := reopened.verifyArchiveCached(info, dual, rawPath); err != nil {
			endWithin()
			return err
		}
		beforeDedup := wsstate.FileIOCounters()
		if err := reopened.verifyArchiveCached(info, dual, rawPath); err != nil {
			endWithin()
			return err
		}
		dDedup := diffIOCounters(beforeDedup, wsstate.FileIOCounters())
		if dDedup["file_io_open_file"] != 0 || dDedup["file_io_read"] != 0 {
			endWithin()
			return fmt.Errorf("within-pass verifyArchiveCached did not deduplicate: %v", dDedup)
		}
		endWithin()
		if info.retentionHeaders != nil {
			return fmt.Errorf("within-pass verify cache not cleared on exit")
		}

		// Pass 2: a fresh reconcileArchives pass MUST re-probe headers and re-verify
		// the archive from disk before unlinking (no stale cross-pass verified proof).
		info.evictFailed = false
		failRemove = false
		headProbes = 0
		before2 := wsstate.FileIOCounters()
		reopened.reconcileArchives()
		after2 := wsstate.FileIOCounters()
		d2 := diffIOCounters(before2, after2)

		t.Logf("AFTER reconcile_64k_retry: pass1(total=%d open=%d read=%d) pass2(total=%d open=%d read=%d readHead=%d)",
			d1["file_io_total"], d1["file_io_open_file"], d1["file_io_read"],
			d2["file_io_total"], d2["file_io_open_file"], d2["file_io_read"], headProbes)

		if headProbes == 0 {
			return fmt.Errorf("reconcile pass2 skipped fresh header probes across pass boundary")
		}
		if d2["file_io_open_file"] == 0 || d2["file_io_read"] == 0 || d2["file_io_read"] > 6 {
			return fmt.Errorf("reconcile pass2 did not perform fresh buffered verification: open=%d read=%d", d2["file_io_open_file"], d2["file_io_read"])
		}
		if info.retentionHeaders != nil {
			return fmt.Errorf("reconcile pass2 leaked pass-scoped cache")
		}
		return nil
	})
	if strings.Contains(log.String(), "RAW kept") {
		t.Fatalf("unexpected corruption log: %s", log.String())
	}
	if archiveEntry(t, reopened, first.id).raw {
		t.Fatalf("RAW segment still present after retry reconciliation")
	}

	// Verify corrupt gzip is NEVER cached and keeps RAW intact across retries.
	s2, first2, raw2 := archiveSeed(t, nil)
	archiveFreeze(t, s2, first2.id)
	seg2 := archiveEntry(t, s2, first2.id)
	archiveRestoreRaw(t, s2, first2, raw2)
	if err := os.WriteFile(filepath.Join(s2.opts.ArchiveRoot, "sess", seg2.archiveName), []byte("corrupt gzip"), 0o600); err != nil {
		t.Fatal(err)
	}
	root2 := s2.opts.Root
	if err := s2.Close(); err != nil {
		t.Fatal(err)
	}
	reopened2, log2 := openTest(t, root2, func(o *Options) {
		o.DeferFirstSweep = true
		o.IdleCheckInterval = -1
	})
	windowWriter(t, reopened2, func() error {
		reopened2.retentionStarted = true
		info := reopened2.sessions["sess"]
		reopened2.reconcileArchives()
		if !info.evictFailed || !archiveEntry(t, reopened2, first2.id).raw {
			return fmt.Errorf("corrupt gzip did not fail closed")
		}
		if info.retentionHeaders != nil {
			if _, ok := info.retentionHeaders.verified[1]; ok {
				return fmt.Errorf("corrupt archive was cached as verified")
			}
		}
		// Retry must still verify from disk and still fail closed.
		info.evictFailed = false
		before := wsstate.FileIOCounters()["file_io_open_file"]
		reopened2.reconcileArchives()
		if wsstate.FileIOCounters()["file_io_open_file"] == before {
			return fmt.Errorf("corrupt archive retry did not re-open archive")
		}
		if !archiveEntry(t, reopened2, first2.id).raw {
			return fmt.Errorf("corrupt archive retry removed RAW")
		}
		return nil
	})
	if !strings.Contains(log2.String(), "RAW kept") {
		t.Fatalf("corrupt reconciliation missing RAW kept log: %s", log2.String())
	}
}

func rewriteSingleIndexSnapshot(t *testing.T, root string, entry indexEntry) {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "index-") && strings.HasSuffix(e.Name(), ".jsonl") {
			if err := os.Remove(filepath.Join(root, e.Name())); err != nil {
				t.Fatal(err)
			}
		}
	}
	raw, err := json.Marshal(indexLine{Snap: []indexEntry{entry}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, indexName(1)), append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCheckpointColdFreezeFastMemoReadCoverageRev0PreservesTailCompaction(t *testing.T) {
	s, first, _ := archiveSeed(t, nil)
	archiveFreeze(t, s, first.id)
	// Add a newer compaction in seg 3 after seg 1 was frozen at Window=2.
	mustAppend(t, s, sourced("sess", 3, wsaudit.KindCompaction))
	flush(t, s)
	root := s.opts.Root
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Simulate an index snapshot that dropped History and retained stale Window=2.
	staleWindow := uint64(2)
	rewriteSingleIndexSnapshot(t, root, indexEntry{
		Dir:     "sess",
		Session: "sess",
		Seen:    formatTime(first.sealTime()),
		Window:  &staleWindow,
	})

	reopened, _ := openTest(t, root, func(o *Options) {
		o.DeferFirstSweep = true
		o.IdleCheckInterval = -1
		o.IsAlive = closedSession
	})
	// Explicit archive inspection runs memoReadCoverage: sets historyKnown=true
	// with Revision=0 while info.ring remains nil and info.window() stays stale (2).
	p, err := reopened.ReadPage(context.Background(), "sess", EventReadQuery{
		IncludeArchived: true,
		EventID:         "ev-1",
		MaxRecords:      1,
	})
	if err != nil || len(p.Events) != 1 || p.HistoryUnknown {
		t.Fatalf("ReadPage memoReadCoverage failed: page=%+v err=%v", p, err)
	}

	windowWriter(t, reopened, func() error {
		info := reopened.sessions["sess"]
		reopened.retentionStarted = true
		// Cold closed-tail rotation writes recovery header seg 4 carrying Window=3,
		// while info.history still has Revision=0 and info.window() is stale (2).
		if err := reopened.sealClosedTail(info); err != nil {
			return err
		}
		if info.ring != nil || !info.historyKnown.Load() {
			return fmt.Errorf("unexpected state before freeze: ring=%v historyKnown=%v", info.ring != nil, info.historyKnown.Load())
		}
		if h := info.history.Load(); h == nil || h.Revision != 0 {
			return fmt.Errorf("expected Revision=0 from memoReadCoverage, got %+v", h)
		}
		if w, ok := info.window(); !ok || w != 2 {
			return fmt.Errorf("expected stale info.window()=2, got (%d, %v)", w, ok)
		}

		entries, _ := reopened.segments.snapshot("sess")
		var seg2, seg3 retainedSegment
		for _, seg := range entries {
			if seg.raw && seg.id.seq == 2 {
				seg2 = seg
			}
			if seg.raw && seg.id.seq == 3 {
				seg3 = seg
			}
		}
		if !seg2.raw || !seg3.raw {
			return fmt.Errorf("missing expected RAW segments 2 and 3: %+v", entries)
		}

		origReadFile := readFile
		defer func() { readFile = origReadFile }()
		var tailReads int
		readFile = func(path string) ([]byte, error) {
			tailReads++
			return origReadFile(path)
		}

		// First freeze (Revision==0) must bail to slow path and recover Window=3.
		if err := reopened.freezeSegment(seg2.id); err != nil {
			return err
		}
		if tailReads == 0 {
			return fmt.Errorf("Revision==0 freeze unexpectedly skipped slow tail recovery")
		}
		h := info.history.Load()
		if h == nil || h.Revision == 0 || h.Window == nil || *h.Window != 3 {
			return fmt.Errorf("first freeze lost tail compaction window: %+v", h)
		}
		revAfterFirst := h.Revision

		// Second freeze (Revision>0) takes checkpointColdFreezeFast with 0 tail reads
		// and preserves Window=3.
		tailReads = 0
		if err := reopened.freezeSegment(seg3.id); err != nil {
			return err
		}
		if tailReads != 0 {
			return fmt.Errorf("second cold freeze (Revision>0) did %d tail reads, want 0", tailReads)
		}
		h = info.history.Load()
		if h == nil || h.Revision != revAfterFirst+1 || h.Window == nil || *h.Window != 3 {
			return fmt.Errorf("second freeze regressed window: %+v", h)
		}
		return nil
	})
	if state := reopened.historyState("sess"); !state.Known || state.Cut || state.WindowSeq != 3 {
		t.Fatalf("historyState after rev0->rev2 cold freezes: %+v", state)
	}
	retentionAccounting(t, reopened)
}

func TestCheckpointColdFreezeFastFoldsNewestHeaderWindowWhenRevisionPositive(t *testing.T) {
	s, first, _ := archiveSeed(t, nil)
	archiveFreeze(t, s, first.id)
	gen := s.historyState("sess").Generation
	// Append newer compaction in seg 3 after seg 1 was frozen at Revision=1, Window=2.
	mustAppend(t, s, sourced("sess", 3, wsaudit.KindCompaction))
	flush(t, s)
	root := s.opts.Root
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Simulate stale Window=2 persisted with Revision=1 before seg 3's window landed in index.
	staleWindow := uint64(2)
	rewriteSingleIndexSnapshot(t, root, indexEntry{
		Dir:     "sess",
		Session: "sess",
		Seen:    formatTime(first.sealTime()),
		Window:  &staleWindow,
		History: &historyEvidence{
			Revision:   1,
			Generation: gen,
			Frozen:     []historyRange{{First: 1, Last: 1}},
			Window:     &staleWindow,
		},
	})

	reopened, _ := openTest(t, root, func(o *Options) {
		o.DeferFirstSweep = true
		o.IdleCheckInterval = -1
		o.IsAlive = closedSession
	})
	windowWriter(t, reopened, func() error {
		info := reopened.sessions["sess"]
		reopened.retentionStarted = true
		// Cold closed-tail rotation replays seg 3 (Window=3) and writes seg 4's header
		// with History{Revision: 1, Generation: gen, Window: &3}, while info.history
		// and info.window() still carry stale Window=2.
		if err := reopened.sealClosedTail(info); err != nil {
			return err
		}
		info.historyKnown.Store(true)
		if err := reopened.freezeRingReadable(info); err != nil {
			return err
		}
		entries, _ := reopened.segments.snapshot("sess")
		var seg2, seg4 retainedSegment
		for _, seg := range entries {
			if seg.raw && seg.id.seq == 2 {
				seg2 = seg
			}
			if seg.raw && seg.id.seq == 4 {
				seg4 = seg
			}
		}
		if !seg2.raw || !seg4.raw {
			return fmt.Errorf("missing expected RAW segments 2 and 4: %+v", entries)
		}
		newestHdr, err := reopened.validateRawHeader(info, seg4)
		if err != nil || newestHdr.history == nil || newestHdr.history.Window == nil || *newestHdr.history.Window != 3 {
			return fmt.Errorf("newest header did not record Window=3: err=%v hdr=%+v", err, newestHdr)
		}

		origReadFile := readFile
		defer func() { readFile = origReadFile }()
		var tailReads int
		readFile = func(path string) ([]byte, error) {
			tailReads++
			return origReadFile(path)
		}

		// Fast path runs (0 tail reads) and MUST fold newestEntry.history.Window (3) into seq.
		if err := reopened.freezeSegment(seg2.id); err != nil {
			return err
		}
		if tailReads != 0 {
			return fmt.Errorf("expected checkpointColdFreezeFast (0 tail reads), got %d", tailReads)
		}
		h := info.history.Load()
		if h == nil || h.Revision != 2 || h.Window == nil || *h.Window != 3 {
			return fmt.Errorf("fast path did not fold newest header window=3: %+v", h)
		}
		return nil
	})
	if state := reopened.historyState("sess"); !state.Known || state.Cut || state.WindowSeq != 3 {
		t.Fatalf("historyState after rev>0 fast-path fold: %+v", state)
	}
	retentionAccounting(t, reopened)
}
