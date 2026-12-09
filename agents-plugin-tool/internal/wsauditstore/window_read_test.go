package wsauditstore

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func windowIDs(evs []wsaudit.Envelope) []string {
	out := make([]string, len(evs))
	for i, e := range evs {
		out[i] = e.ID
	}
	return out
}
func windowUnload(t *testing.T, s *Store) {
	t.Helper()
	windowWriter(t, s, func() error {
		if !s.unloadRing(s.sessions["sess"], false, s.opts.Now(), nil) {
			return errors.New("did not unload")
		}
		return nil
	})
}
func windowGzipCounter(t *testing.T, s *Store) *atomic.Int64 {
	t.Helper()
	var calls atomic.Int64
	old := openGzip
	windowWriter(t, s, func() error {
		openGzip = func(r io.Reader) (*gzip.Reader, error) { calls.Add(1); return old(r) }
		return nil
	})
	t.Cleanup(func() { _ = s.Close(); openGzip = old })
	return &calls
}

func TestCurrentWindowSelectsNewestBeforeDecoding(t *testing.T) {
	s := windowStore(t)
	for i, k := range []wsaudit.Kind{wsaudit.KindToolResult, wsaudit.KindCompaction, wsaudit.KindToolResult, wsaudit.KindHook, wsaudit.KindToolResult, wsaudit.KindToolResult} {
		mustAppend(t, s, sourced("sess", uint64(i+1), k))
	}
	// No explicit Flush: the query must observe every accepted append.
	for _, cold := range []bool{false, true} {
		t.Run(fmt.Sprintf("cold=%v", cold), func(t *testing.T) {
			if cold {
				windowUnload(t, s)
			}
			original := readRecord
			originalDecode := decodeRecord
			var decoded, reads atomic.Int64
			var records atomic.Int64
			decodeRecord = func(raw []byte) (wsaudit.Envelope, error) {
				records.Add(1)
				return originalDecode(raw)
			}
			readRecord = func(f *os.File, p []byte, off int64) (int, error) {
				decoded.Add(int64(len(p)))
				reads.Add(1)
				return original(f, p, off)
			}
			defer func() { readRecord = original; decodeRecord = originalDecode }()
			lim := WindowReadLimits{Kinds: []wsaudit.Kind{wsaudit.KindToolResult}, MaxRecords: 2}
			got, err := s.CurrentWindow(context.Background(), "sess", lim)
			if err != nil || !got.Available || !got.Cut || got.Compaction == nil || got.Compaction.ID != "ev-2" || !got.Truncated || got.Archived || got.Lost || !reflect.DeepEqual(windowIDs(got.Events), []string{"ev-5", "ev-6"}) {
				t.Fatalf("window=%+v err=%v", got, err)
			}
			n := decoded.Load()
			if records.Load() != 3 || reads.Load() != 1 {
				t.Fatalf("decoded %d lines in %d span reads, want two selected records and cut in one span", records.Load(), reads.Load())
			}
			page, err := s.ReadPage(context.Background(), "sess", EventReadQuery{EventID: "ev-6", MaxRecords: 1})
			if err != nil || len(page.Events) != 1 {
				t.Fatal(page, err)
			}
			var newestSize int64
			if r := s.sessions["sess"].view.Load(); r != nil {
				r.view.RLock()
				newestSize = int64(r.events[len(r.events)-1].size)
				r.view.RUnlock()
			} else {
				entries, _ := s.segments.snapshot("sess")
				for _, seg := range rawSegments(entries) {
					if err := s.inspectRaw(context.Background(), "sess", seg, func(m readMetadata, r recordRef) (bool, error) {
						if r.entry.ID == "ev-6" {
							newestSize = int64(r.entry.size)
						}
						return true, nil
					}); err != nil {
						t.Fatal(err)
					}
				}
			}
			if n > 3*s.limits.MaxRecordBytes() {
				t.Fatalf("decoded unrelated bodies: %d", n)
			}
			got, err = s.CurrentWindow(context.Background(), "sess", WindowReadLimits{MaxBytes: newestSize})
			if err != nil || !got.Truncated || !reflect.DeepEqual(windowIDs(got.Events), []string{"ev-6"}) {
				t.Fatalf("encoded byte bound=%d window=%+v %v", newestSize, got, err)
			}
			got, err = s.CurrentWindow(context.Background(), "sess", WindowReadLimits{MaxBytes: 1})
			if err != nil || !got.Truncated || len(got.Events) != 0 || got.Compaction == nil {
				t.Fatalf("oversize newest: %+v %v", got, err)
			}
		})
	}
}

func TestCurrentWindowBeforeFirstCutAndSizeSegments(t *testing.T) {
	s := windowStore(t)
	for seq := uint64(1); seq <= 6; seq++ {
		if seq == 3 || seq == 5 {
			windowWriter(t, s, func() error { s.sessions["sess"].ring.forceRotate = true; return nil })
		}
		mustAppend(t, s, sourced("sess", seq, wsaudit.KindToolResult))
	}
	for _, cold := range []bool{false, true} {
		if cold {
			windowUnload(t, s)
		}
		got, err := s.CurrentWindow(context.Background(), "sess", WindowReadLimits{MaxRecords: 3})
		if err != nil || !got.Available || got.Cut || got.Compaction != nil || !got.Truncated || got.Lost || !reflect.DeepEqual(windowIDs(got.Events), []string{"ev-4", "ev-5", "ev-6"}) {
			t.Fatalf("precut %+v %v", got, err)
		}
	}
	got, err := s.CurrentWindow(context.Background(), "missing", WindowReadLimits{MaxRecords: 1})
	if err != nil || got.Available {
		t.Fatal(got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.CurrentWindow(ctx, "sess", WindowReadLimits{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestCurrentWindowRawReadsIgnoreThousandsOfArchives(t *testing.T) {
	s, first, _ := archiveSeed(t, nil)
	archiveFreeze(t, s, first.id)
	for i := uint64(10); i < 2010; i++ {
		seg := retainedSegment{id: segmentIdentity{"sess", i, int64(i)}, archiveName: archiveName(segmentIdentity{"sess", i, int64(i)}, strings.Repeat("a", 32)), archiveSize: 1 << 30, rawSize: -1}
		s.segments.addArchive(seg)
	}
	calls := windowGzipCounter(t, s)
	for _, cold := range []bool{false, true} {
		if cold {
			windowUnload(t, s)
		}
		before := wsstate.FileIOCounters()
		w, err := s.CurrentWindow(context.Background(), "sess", WindowReadLimits{MaxRecords: 1, MaxBytes: 1024})
		if err != nil || w.Compaction == nil || w.Archived {
			t.Fatal(w, err)
		}
		if ev, ok, err := s.LatestCompaction(context.Background(), "sess"); err != nil || !ok || ev.ID != "ev-2" {
			t.Fatal(ev, ok, err)
		}
		if _, _, err := s.RecoverCompactionBaseline(context.Background(), "sess", "holder:1"); err != nil {
			t.Fatal(err)
		}
		v, err := s.View(context.Background(), "sess")
		if err != nil || v.ArchivedOmitted != 2001 || len(v.Events) != 1 {
			t.Fatal(v, err)
		}
		after := wsstate.FileIOCounters()
		for _, key := range []string{"file_io_write", "file_io_create_temp", "file_io_rename", "file_io_truncate"} {
			if after[key] != before[key] {
				t.Fatalf("cold read wrote %s", key)
			}
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("RAW paths opened %d gzip streams", calls.Load())
	}
}

func TestCurrentWindowHeldReaderSurvivesFreezeUnloadAndDelete(t *testing.T) {
	s, _, _ := archiveSeed(t, nil)
	mustAppend(t, s, sourced("sess", 3, wsaudit.KindToolResult))
	flush(t, s)
	original := readRecord
	entered, release := make(chan struct{}), make(chan struct{})
	var once, free sync.Once
	readRecord = func(f *os.File, p []byte, off int64) (int, error) {
		once.Do(func() { close(entered); <-release })
		return original(f, p, off)
	}
	type result struct {
		w   CompactionWindow
		err error
	}
	done := make(chan result, 1)
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		w, err := s.CurrentWindow(context.Background(), "sess", WindowReadLimits{MaxRecords: 1})
		done <- result{w, err}
	}()
	t.Cleanup(func() {
		free.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "window reader joined", joined)
		readRecord = original
	})
	wstestutil.WaitSignal(t, "window acquired held reader", entered)
	mustAppend(t, s, sourced("sess", 4, wsaudit.KindCompaction))
	flush(t, s)
	entries, _ := s.segments.snapshot("sess")
	for _, seg := range entries {
		if seg.raw && seg.id.seq == 2 {
			archiveFreeze(t, s, seg.id)
		}
	}
	windowUnload(t, s)
	if err := s.DeleteSession(context.Background(), "sess"); err != nil {
		t.Fatal(err)
	}
	free.Do(func() { close(release) })
	// Join before restoring the seam or store cleanup.
	var out result
	wstestutil.Wait(t, "window snapshot completed", func() (bool, string) {
		select {
		case out = <-done:
			return true, ""
		default:
			return false, "reader held"
		}
	})
	if out.err != nil || out.w.Compaction == nil || out.w.Compaction.ID != "ev-2" || !reflect.DeepEqual(windowIDs(out.w.Events), []string{"ev-3"}) {
		t.Fatal(out)
	}
}

func TestCurrentWindowColdGenerationRetry(t *testing.T) {
	s := windowStore(t)
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
	flush(t, s)
	windowUnload(t, s)
	entered, release := make(chan struct{}), make(chan struct{})
	original := viewColdGap
	var once, free sync.Once
	viewColdGap = func() { once.Do(func() { close(entered); <-release }) }
	t.Cleanup(func() { viewColdGap = original })
	type result struct {
		w   CompactionWindow
		err error
	}
	done := make(chan result, 1)
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		w, err := s.CurrentWindow(context.Background(), "sess", WindowReadLimits{MaxRecords: 1})
		done <- result{w, err}
	}()
	t.Cleanup(func() { free.Do(func() { close(release) }); wstestutil.WaitSignal(t, "cold reader joined", joined) })
	wstestutil.WaitSignal(t, "cold lookup gap", entered)
	mustAppend(t, s, sourced("sess", 2, wsaudit.KindCompaction))
	mustAppend(t, s, sourced("sess", 3, wsaudit.KindToolResult))
	flush(t, s)
	free.Do(func() { close(release) })
	var out result
	wstestutil.Wait(t, "cold reader retried", func() (bool, string) {
		select {
		case out = <-done:
			return true, ""
		default:
			return false, "retry pending"
		}
	})
	if out.err != nil || out.w.Compaction == nil || out.w.Compaction.ID != "ev-2" || !reflect.DeepEqual(windowIDs(out.w.Events), []string{"ev-3"}) {
		t.Fatal(out)
	}
}

func TestCompactionBaselineTailSnapshotAndLegacyFallback(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprint(legacy), func(t *testing.T) {
			s := windowStore(t)
			cut := sourced("sess", 1, wsaudit.KindCompaction)
			cut.id = wsaudit.SourceID{Source: "holder:one", Key: "inferred.compaction.42.3"}
			cut.Meta = map[string]any{"inferred_by": "command_end"}
			mustAppend(t, s, cut)
			other := sourced("sess", 2, wsaudit.KindCompaction)
			other.id = wsaudit.SourceID{Source: "holder:two", Key: "inferred.compaction.44.4"}
			other.Meta = map[string]any{"inferred_by": "command_end"}
			mustAppend(t, s, other)
			mustAppend(t, s, sourced("sess", 3, wsaudit.KindCompaction))
			flush(t, s)
			if legacy {
				root := s.opts.Root
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				segs, _, err := listSegments(filepath.Join(root, "sess"))
				if err != nil {
					t.Fatal(err)
				}
				for _, seg := range segs {
					path := filepath.Join(root, "sess", segmentName(seg.seq))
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
					if err := os.WriteFile(path, rewritten, 0600); err != nil {
						t.Fatal(err)
					}
				}
				s, _ = openTest(t, root, func(o *Options) { o.IdleCheckInterval = -1 })
			} else {
				windowUnload(t, s)
			}

			calls := windowGzipCounter(t, s)
			b, n, err := s.RecoverCompactionBaseline(context.Background(), "sess", "holder:one")
			if err != nil || b != 42 || n != 3 {
				t.Fatal(b, n, err)
			}
			b, n, err = s.RecoverCompactionBaseline(context.Background(), "sess", "unrelated")
			if err != nil || b != 0 || n != 0 || calls.Load() != 0 {
				t.Fatal(b, n, err, calls.Load())
			}
		})
	}
}

func TestCurrentWindowColdDecodeGenerationRetry(t *testing.T) {
	s := windowStore(t)
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
	flush(t, s)
	windowUnload(t, s)
	entered, release := make(chan struct{}), make(chan struct{})
	original := readRecord
	var once, free sync.Once
	readRecord = func(f *os.File, b []byte, offset int64) (int, error) {
		once.Do(func() { close(entered); <-release })
		return original(f, b, offset)
	}
	type result struct {
		w   CompactionWindow
		err error
	}
	done := make(chan result, 1)
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		w, err := s.CurrentWindow(context.Background(), "sess", WindowReadLimits{MaxRecords: 1})
		done <- result{w, err}
	}()
	t.Cleanup(func() {
		free.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "cold decoding reader joined", joined)
		readRecord = original
	})
	wstestutil.WaitSignal(t, "cold reader decoding selected line", entered)
	mustAppend(t, s, sourced("sess", 2, wsaudit.KindCompaction))
	mustAppend(t, s, sourced("sess", 3, wsaudit.KindToolResult))
	flush(t, s)
	free.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "cold reader decoded and retried", joined)
	out := <-done
	if out.err != nil || out.w.Compaction == nil || out.w.Compaction.ID != "ev-2" || !reflect.DeepEqual(windowIDs(out.w.Events), []string{"ev-3"}) {
		t.Fatal(out)
	}
}

func TestCompactionBaselineProjectionStaysBoundedAndIncomplete(t *testing.T) {
	r := newRing("sess", t.TempDir())
	for i := 0; i < 1000; i++ {
		r.indexBaseline(eventIndex{manualCut: true}, &wsaudit.SourceID{Source: fmt.Sprintf("%04d-%s", i, strings.Repeat("s", 128)), Key: "inferred.compaction.42.3"})
	}
	total := 0
	for src := range r.baselines.Sources {
		total += sourceCost(src)
	}
	snap := r.baselineSnapshot()
	raw, err := json.Marshal(snap)
	if err != nil || total > sourceBudget || r.baselines.Complete || snap.Complete || len(raw) > 1024 {
		t.Fatal(total, len(raw), snap.Complete, err)
	}
	old := newRing("sess", t.TempDir())
	old.seedBaselines(nil)
	if old.baselineSnapshot().Complete {
		t.Fatal("old headers claimed complete baseline metadata")
	}
}

func TestCompactionBaselineIncompleteLoadedProjectionFallsBackToRaw(t *testing.T) {
	s := windowStore(t)
	cut := sourced("sess", 1, wsaudit.KindCompaction)
	cut.id = wsaudit.SourceID{Source: "holder:one", Key: "inferred.compaction.42.3"}
	cut.Meta = map[string]any{"inferred_by": "command_end"}
	mustAppend(t, s, cut)
	mustAppend(t, s, sourced("sess", 2, wsaudit.KindCompaction))
	flush(t, s)
	windowWriter(t, s, func() error {
		r := s.sessions["sess"].ring
		r.view.Lock()
		r.baselines = compactionBaselines{Complete: false}
		r.view.Unlock()
		return nil
	})
	b, n, err := s.RecoverCompactionBaseline(context.Background(), "sess", "holder:one")
	if err != nil || b != 42 || n != 3 {
		t.Fatal(b, n, err)
	}
}
