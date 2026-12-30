package wsauditstore

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func lazySegmentStore(t *testing.T) (*Store, *fakeClock) {
	t.Helper()
	root := filepath.Join(wstestutil.CanonicalTempDir(t), "audit")
	var s *Store
	wstestutil.CloseBeforeTempDir(t, func() error {
		if s != nil {
			return s.Close()
		}
		return nil
	})
	clock := &fakeClock{now: time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)}
	s, _ = openTest(t, root, func(o *Options) {
		o.Now = clock.Now
		o.IdleCheckInterval = -1
	})
	return s, clock
}

func lazySegmentFile(rd *segmentReader) *os.File {
	rd.pool.mu.Lock()
	defer rd.pool.mu.Unlock()
	return rd.file
}

func lazySegmentAssertClosed(t *testing.T, f *os.File) {
	t.Helper()
	if f == nil {
		t.Fatal("expected a previously open file")
	}
	if closed, err := handleClosed(f); !closed {
		t.Fatalf("file still open: %v", err)
	}
}

func lazySegmentPoint(t *testing.T, s *Store, session, id string) {
	t.Helper()
	ev, ok, err := s.Event(context.Background(), session, id)
	if err != nil || !ok || ev.ID != id {
		t.Fatalf("Event(%s, %s): id=%s found=%v err=%v", session, id, ev.ID, ok, err)
	}
}

func TestLazySegmentLoadReloadAndRotationStayUnopened(t *testing.T) {
	s, _ := lazySegmentStore(t)
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
	flush(t, s)
	first := s.sessions["sess"].view.Load()
	if lazySegmentFile(first.readers[1]) != nil {
		t.Fatal("initial loaded ring opened a read file")
	}
	windowUnload(t, s)
	loaded(t, s, "sess")
	r := s.sessions["sess"].view.Load()
	if r == first {
		t.Fatal("fixture did not reload the ring")
	}
	forceRotation := func() {
		windowWriter(t, s, func() error {
			r.forceRotate = true // Rotate without a compaction excluding the earlier records.
			return nil
		})
	}
	assertUnopened := func(want int) {
		t.Helper()
		r.view.RLock()
		defer r.view.RUnlock()
		if len(r.readers) != want {
			t.Fatalf("reader identities=%d want %d", len(r.readers), want)
		}
		for seq, rd := range r.readers {
			if lazySegmentFile(rd) != nil {
				t.Fatalf("segment %d eagerly opened a read file", seq)
			}
		}
	}
	assertUnopened(1)
	forceRotation()
	mustAppend(t, s, sourced("sess", 2, wsaudit.KindToolResult))
	flush(t, s)
	assertUnopened(2)

	// Point reads bypass the decoded View and page caches, so the same actual
	// descriptor must serve both calls without another open.
	lazySegmentPoint(t, s, "sess", "ev-1")
	rd := r.readers[1]
	hot := lazySegmentFile(rd)
	if hot == nil {
		t.Fatal("point read did not open its resident reader")
	}
	before := wsstate.FileIOCounters()
	lazySegmentPoint(t, s, "sess", "ev-1")
	after := wsstate.FileIOCounters()
	if lazySegmentFile(rd) != hot || after["file_io_open_file"] != before["file_io_open_file"] {
		t.Fatal("hot point read reopened its segment")
	}
	if after["file_io_read"] <= before["file_io_read"] {
		t.Fatal("point read did not exercise actual record I/O")
	}
}

func TestLazySegmentStoreWideLRURefreshAndTTL(t *testing.T) {
	s, clock := lazySegmentStore(t)
	const count = 9
	readers := make([]*segmentReader, count)
	files := make([]*os.File, count)
	for i := range readers {
		session := fmt.Sprintf("sess-%d", i)
		mustAppend(t, s, sourced(session, 1, wsaudit.KindToolResult))
	}
	flush(t, s)
	for i := range readers {
		session := fmt.Sprintf("sess-%d", i)
		readers[i] = s.sessions[session].view.Load().readers[1]
		if i < 8 {
			lazySegmentPoint(t, s, session, "ev-1")
			files[i] = lazySegmentFile(readers[i])
		}
	}
	clock.Advance(30 * time.Second)
	lazySegmentPoint(t, s, "sess-0", "ev-1") // Refresh the oldest idle entry.
	lazySegmentPoint(t, s, "sess-8", "ev-1")
	files[8] = lazySegmentFile(readers[8])
	if lazySegmentFile(readers[1]) != nil {
		t.Fatal("ninth session did not evict the least recently used idle reader")
	}
	lazySegmentAssertClosed(t, files[1])
	if lazySegmentFile(readers[0]) != files[0] {
		t.Fatal("refresh failed to preserve the oldest hot descriptor")
	}
	s.readers.mu.Lock()
	idle := s.readers.idle.Len()
	s.readers.mu.Unlock()
	if idle != 8 {
		t.Fatalf("store-wide idle readers=%d want 8", idle)
	}
	clock.Advance(30*time.Second - time.Nanosecond)
	if err := s.UnloadIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	for i, rd := range readers {
		if i != 1 && lazySegmentFile(rd) != files[i] {
			t.Fatalf("reader %d expired before one minute", i)
		}
	}
	clock.Advance(time.Nanosecond)
	if err := s.UnloadIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	for i := 2; i < 8; i++ {
		if lazySegmentFile(readers[i]) != nil {
			t.Fatalf("reader %d survived its one-minute TTL", i)
		}
		lazySegmentAssertClosed(t, files[i])
	}
	for _, i := range []int{0, 8} {
		if lazySegmentFile(readers[i]) != files[i] {
			t.Fatalf("refreshed reader %d expired early", i)
		}
	}
	clock.Advance(30 * time.Second)
	if err := s.UnloadIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, i := range []int{0, 8} {
		if lazySegmentFile(readers[i]) != nil {
			t.Fatalf("refreshed reader %d did not expire", i)
		}
		lazySegmentAssertClosed(t, files[i])
	}
	if s.LoadedRings() != count {
		t.Fatal("reader expiry unloaded session rings")
	}
}

func TestLazySegmentActiveBorrowSurvivesExpiryAndRetirement(t *testing.T) {
	s, clock := lazySegmentStore(t)
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
	flush(t, s)
	r := s.sessions["sess"].view.Load()
	r.view.RLock()
	held, err := r.borrowReaders(r.events)
	r.view.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	rd := held[1]
	var released bool
	t.Cleanup(func() {
		if !released {
			rd.release()
		}
	})
	if err := rd.ensure(context.Background()); err != nil {
		t.Fatal(err)
	}
	f := lazySegmentFile(rd)
	clock.Advance(time.Minute)
	if err := s.UnloadIdle(context.Background()); err != nil {
		t.Fatal(err)
	}
	if lazySegmentFile(rd) != f {
		t.Fatal("active borrow expired")
	}
	windowUnload(t, s)
	if err := s.DeleteSession(context.Background(), "sess"); err != nil {
		t.Fatal(err)
	}
	s.readers.mu.Lock()
	retired, refs := rd.retired, rd.refs
	s.readers.mu.Unlock()
	if !retired || refs != 1 || lazySegmentFile(rd) != f {
		t.Fatalf("retirement lost active borrow: retired=%v refs=%d", retired, refs)
	}
	var b [1]byte
	if _, err := f.ReadAt(b[:], 0); err != nil {
		t.Fatalf("held descriptor failed after unlink: %v", err)
	}
	rd.release()
	released = true
	if lazySegmentFile(rd) != nil {
		t.Fatal("last release retained retired file")
	}
	lazySegmentAssertClosed(t, f)
}

func TestLazySegmentCurrentWindowAllReadersOpenBeforeFirstRead(t *testing.T) {
	s, _ := lazySegmentStore(t)
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
	flush(t, s)
	r := s.sessions["sess"].view.Load()
	windowWriter(t, s, func() error { r.forceRotate = true; return nil })
	mustAppend(t, s, sourced("sess", 2, wsaudit.KindToolResult))
	flush(t, s)
	if len(r.events) != 2 || r.events[0].segment == r.events[1].segment || r.windowSeq != 0 {
		t.Fatal("fixture needs two RAW segments selected in the same window")
	}
	readers := []*segmentReader{r.readers[r.events[0].segment], r.readers[r.events[1].segment]}
	for _, rd := range readers {
		if lazySegmentFile(rd) != nil {
			t.Fatal("fixture reader already warm")
		}
	}
	original := readRecord
	entered, release, joined := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once, free sync.Once
	readRecord = func(f *os.File, p []byte, off int64) (int, error) {
		once.Do(func() { close(entered); <-release })
		return original(f, p, off)
	}
	var out CompactionWindow
	var readErr error
	t.Cleanup(func() {
		free.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "multi-segment window reader joined", joined)
		readRecord = original
	})
	go func() {
		defer close(joined)
		out, readErr = s.CurrentWindow(context.Background(), "sess", WindowReadLimits{MaxRecords: 2})
	}()
	wstestutil.WaitSignal(t, "first readRecord entered", entered)
	files := make([]*os.File, len(readers))
	for i, rd := range readers {
		files[i] = lazySegmentFile(rd)
		if files[i] == nil {
			t.Fatalf("selected segment %d not opened before first decode", i)
		}
	}
	windowUnload(t, s)
	if err := s.DeleteSession(context.Background(), "sess"); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if closed, err := handleClosed(f); closed || err != nil {
			t.Fatalf("unload/delete closed borrowed file: %v", err)
		}
	}
	free.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "multi-segment window returned", joined)
	if readErr != nil || !out.Available || out.Compaction != nil || !reflect.DeepEqual(windowIDs(out.Events), []string{"ev-1", "ev-2"}) {
		t.Fatalf("window=%+v err=%v", out, readErr)
	}
	for i, rd := range readers {
		if lazySegmentFile(rd) != nil {
			t.Fatalf("segment %d retained a file after query release", i)
		}
		lazySegmentAssertClosed(t, files[i])
	}
	s.readers.mu.Lock()
	idle := s.readers.idle.Len()
	s.readers.mu.Unlock()
	if idle != 0 {
		t.Fatalf("retired query left %d idle files", idle)
	}
}

func TestLazySegmentReadPageExactFenceMissingAndUnreadable(t *testing.T) {
	for _, mode := range []string{"retry", "persistent_missing", "unreadable"} {
		t.Run(mode, func(t *testing.T) {
			s, clock := lazySegmentStore(t)
			mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
			flush(t, s)
			info := s.sessions["sess"]
			r := info.view.Load()
			rd := r.readers[1]
			// Release only the append file so Windows can rename the fixture.
			// No publication fence, inventory, or reader identity changes.
			windowWriter(t, s, func() error { r.releaseAppend(); return nil })
			_, _, rev := s.segments.snapshotWithSessionRev("sess")
			fence := s.pageFence(info, rev)
			path, backup := rd.path, rd.path+".held"
			displaced, replacementDir := false, false
			restore := func() error {
				if replacementDir {
					if err := os.Remove(path); err != nil {
						return err
					}
					replacementDir = false
				}
				if err := os.Rename(backup, path); err != nil {
					return err
				}
				displaced = false
				return nil
			}
			t.Cleanup(func() {
				if displaced {
					if err := restore(); err != nil {
						t.Errorf("restore RAW fixture: %v", err)
					}
				}
			})
			original := pageSnapshotGap
			attempts := 0
			pageSnapshotGap = func() {
				attempts++
				if attempts == 1 {
					if err := os.Rename(path, backup); err != nil {
						t.Fatal(err)
					}
					displaced = true
					if mode == "unreadable" {
						// A directory fails reads even as a privileged user, unlike chmod.
						if err := os.Mkdir(path, 0o700); err != nil {
							t.Fatal(err)
						}
						replacementDir = true
					}
				}
				if mode == "retry" && attempts == 2 {
					if err := restore(); err != nil {
						t.Fatal(err)
					}
				}
				_, _, currentRev := s.segments.snapshotWithSessionRev("sess")
				if got := s.pageFence(info, currentRev); got != fence {
					t.Fatal("filesystem gap changed a publication fence")
				}
				if exact, _ := s.pageConsistency(fence); !exact {
					t.Fatal("fixture no longer has an exact page fence")
				}
			}
			t.Cleanup(func() { pageSnapshotGap = original })
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			q := EventReadQuery{MaxRecords: 10}
			page, err := s.ReadPage(ctx, "sess", q)
			switch mode {
			case "retry":
				if err != nil || attempts != 2 || !reflect.DeepEqual(windowIDs(page.Events), []string{"ev-1"}) {
					t.Fatalf("retry page=%+v attempts=%d err=%v", page, attempts, err)
				}
			case "persistent_missing":
				if !errors.Is(err, fs.ErrNotExist) || !errors.Is(err, errSegmentStale) || attempts != staleSegmentTries+1 {
					t.Fatalf("missing file attempts=%d err=%v", attempts, err)
				}
			case "unreadable":
				if err == nil || errors.Is(err, fs.ErrNotExist) || errors.Is(err, errSegmentStale) || attempts != 1 {
					t.Fatalf("nonmissing read failure attempts=%d err=%v", attempts, err)
				}
			}
			if mode != "retry" {
				s.reads.mu.Lock()
				pages := len(s.reads.pages)
				s.reads.mu.Unlock()
				if pages != 0 {
					t.Fatalf("failed read cached %d pages", pages)
				}
				// A directory may have opened successfully on Unix. Expire that
				// idle descriptor before putting the regular file back.
				clock.Advance(time.Minute)
				if err := s.UnloadIdle(context.Background()); err != nil {
					t.Fatal(err)
				}
				if err := restore(); err != nil {
					t.Fatal(err)
				}
			}
			pageSnapshotGap = original
			got, err := s.ReadPage(ctx, "sess", q)
			if err != nil || !reflect.DeepEqual(windowIDs(got.Events), []string{"ev-1"}) {
				t.Fatalf("restored page=%+v err=%v", got, err)
			}
			before := wsstate.FileIOCounters()
			got, err = s.ReadPage(ctx, "sess", q)
			after := wsstate.FileIOCounters()
			if err != nil || !reflect.DeepEqual(windowIDs(got.Events), []string{"ev-1"}) || after["file_io_read"] != before["file_io_read"] {
				t.Fatalf("cached page=%+v err=%v", got, err)
			}
			assertPageCacheAccounting(t, s)
		})
	}
}
