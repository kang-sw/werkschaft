package wsauditstore

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// coverageStore reopens an archived session whose index lost its freeze
// coverage, so only an archive-inclusive read can tell that nothing is missing.
func coverageStore(t *testing.T) *Store {
	t.Helper()
	s, first, _ := archiveSeed(t, nil)
	archiveFreeze(t, s, first.id)
	root := s.opts.Root
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(indexLine{Snap: []indexEntry{{Dir: "sess", Session: "sess", Seen: formatTime(first.sealTime())}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, indexName(1)), append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	reopened, _ := openTest(t, root, func(o *Options) { o.IdleCheckInterval = -1 })
	if reopened.historyState("sess").Known {
		t.Fatal("fixture coverage is known")
	}
	return reopened
}

// coverageResidentStore holds the same session as a loaded ring: the load
// cannot read the archive, so it leaves the coverage unknown.
func coverageResidentStore(t *testing.T) *Store {
	t.Helper()
	s := coverageStore(t)
	restore := swapOpenGzip(t, s, func(io.Reader) (*gzip.Reader, error) { return nil, fs.ErrPermission })
	if _, err := s.loadedRing(context.Background(), "sess"); err != nil {
		t.Fatal(err)
	}
	restore()
	if s.sessions["sess"].view.Load() == nil || !s.historyState("sess").CoverageUnknown {
		t.Fatal("fixture ring is cold or its coverage is known")
	}
	return s
}

// swapOpenGzip replaces openGzip on the writer, which reads it too. The
// returned func restores it; the cleanup does so after the store has closed.
func swapOpenGzip(t *testing.T, s *Store, fn func(io.Reader) (*gzip.Reader, error)) (restore func()) {
	t.Helper()
	old := openGzip
	windowWriter(t, s, func() error { openGzip = fn; return nil })
	t.Cleanup(func() { _ = s.Close(); openGzip = old })
	return func() { windowWriter(t, s, func() error { openGzip = old; return nil }) }
}

func coverageQuery() EventReadQuery {
	return EventReadQuery{IncludeArchived: true, EventID: "ev-1", MaxRecords: 1}
}

func TestReadPageLearningCoverageCostsOneAttempt(t *testing.T) {
	for name, open := range map[string]func(*testing.T) *Store{"cold": coverageStore, "resident": coverageResidentStore} {
		t.Run(name, func(t *testing.T) {
			s := open(t)
			info := s.sessions["sess"]
			gen := info.gen.Load()
			page, got := readCounted(t, s, coverageQuery())
			if got.Attempts != 1 || len(page.Events) != 1 || page.HistoryUnknown || page.Cut {
				t.Fatalf("learning read attempts=%d page=%+v", got.Attempts, page)
			}
			if info.gen.Load() == gen || !s.historyState("sess").Known {
				t.Fatal("learned coverage not published")
			}
			again, got := readCounted(t, s, coverageQuery())
			if got != (ReadStats{}) || !reflect.DeepEqual(again, page) {
				t.Fatalf("repeat stats=%+v page=%+v want cached %+v", got, again, page)
			}
			// The page must not differ from a scan under the learned history.
			scanCold(s)
			if rescan, _ := readCounted(t, s, coverageQuery()); !reflect.DeepEqual(rescan, page) {
				t.Fatalf("learning page=%+v rescan=%+v", page, rescan)
			}
		})
	}
}

// Only the publishing read moves past its own change: a reader that fenced the
// old history, and a page cached under it, are still rejected.
func TestReadPageLearnedCoverageRejectsOldFence(t *testing.T) {
	s := coverageStore(t)
	// Not archive-inclusive: this page keeps the unknown history.
	oldQuery := EventReadQuery{MaxRecords: 1}
	if old, _ := readCounted(t, s, oldQuery); !old.HistoryUnknown {
		t.Fatalf("raw-only page=%+v", old)
	}
	origGap := pageSnapshotGap
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	pageSnapshotGap = func() {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
	}
	joined := make(chan struct{})
	var stats ReadCollector
	var page EventPage
	var err error
	go func() {
		defer close(joined)
		q := coverageQuery()
		q.EventID = "ev-2"
		page, err = s.ReadPage(WithReadCollector(context.Background(), &stats), "sess", q)
	}()
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
		wstestutil.WaitSignal(t, "old-fence reader joined", joined)
		pageSnapshotGap = origGap
	})
	wstestutil.WaitSignal(t, "reader holds the old fence", entered)
	if _, got := readCounted(t, s, coverageQuery()); got.Attempts != 1 {
		t.Fatalf("learning read attempts=%d", got.Attempts)
	}
	close(release)
	wstestutil.WaitSignal(t, "old-fence reader completed", joined)
	if err != nil || stats.Snapshot().Attempts != 2 || page.HistoryUnknown || len(page.Events) != 1 {
		t.Fatalf("old-fence reader stats=%+v page=%+v err=%v", stats.Snapshot(), page, err)
	}
	if fresh, got := readCounted(t, s, oldQuery); got.Attempts != 1 || fresh.HistoryUnknown {
		t.Fatalf("old page served after publication: stats=%+v page=%+v", got, fresh)
	}
}

// Live appends between the scan and the publication. A whole append advances
// info.gen, so the publication is refused and the read scans again. When only
// the ring moved, the page is returned but never cached.
func TestReadPageCoverageWithLiveAppendBeforePublication(t *testing.T) {
	for _, tc := range []struct {
		name     string
		move     func(*testing.T, *Store)
		attempts int
		cached   bool
	}{
		{"append", func(t *testing.T, s *Store) {
			mustAppend(t, s, sourced("sess", 3, wsaudit.KindToolResult))
			flush(t, s)
		}, 2, true},
		{"ring only", func(t *testing.T, s *Store) {
			windowWriter(t, s, func() error {
				r := s.sessions["sess"].ring
				r.view.Lock()
				r.invalidateView()
				r.view.Unlock()
				return nil
			})
		}, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := coverageResidentStore(t)
			orig := decodeRecord
			entered, release := make(chan struct{}), make(chan struct{})
			var decodes atomic.Int32
			decodeRecord = func(raw []byte) (wsaudit.Envelope, error) {
				// Bodies are decoded once the selection scan is over.
				if decodes.Add(1) == 1 {
					close(entered)
					<-release
				}
				return orig(raw)
			}
			t.Cleanup(func() { decodeRecord = orig })
			joined := make(chan struct{})
			var stats ReadCollector
			var page EventPage
			var err error
			q := EventReadQuery{IncludeArchived: true, MaxRecords: 10}
			go func() {
				defer close(joined)
				page, err = s.ReadPage(WithReadCollector(context.Background(), &stats), "sess", q)
			}()
			t.Cleanup(func() {
				select {
				case <-release:
				default:
					close(release)
				}
				wstestutil.WaitSignal(t, "reader joined", joined)
			})
			wstestutil.WaitSignal(t, "scan finished before publication", entered)
			tc.move(t, s)
			close(release)
			wstestutil.WaitSignal(t, "learning read completed", joined)
			want := []string{"ev-1", "ev-2"}
			if tc.cached {
				want = append(want, "ev-3")
			}
			if err != nil || stats.Snapshot().Attempts != tc.attempts || page.HistoryUnknown || page.Cut || !slices.Equal(windowIDs(page.Events), want) {
				t.Fatalf("attempts=%d page=%+v err=%v", stats.Snapshot().Attempts, page, err)
			}
			if !s.historyState("sess").Known {
				t.Fatal("learned coverage not published")
			}
			again, got := readCounted(t, s, q)
			if (got.Attempts == 0) != tc.cached || !slices.Equal(windowIDs(again.Events), want) {
				t.Fatalf("repeat attempts=%d cached want %v events=%v", got.Attempts, tc.cached, windowIDs(again.Events))
			}
		})
	}
}

// A route collects the kinds from a map, so any order may arrive.
func TestReadPageKeyIgnoresKindsOrder(t *testing.T) {
	s := scanStore(t, 1, nil)
	a, b, c := wsaudit.KindHook, wsaudit.KindCompaction, wsaudit.KindUser
	kinds := []wsaudit.Kind{a, b, c}
	q := EventReadQuery{IncludeArchived: true, Kinds: kinds, MaxRecords: 10}
	page, got := readCounted(t, s, q)
	if got.Attempts != 1 || len(page.Events) == 0 {
		t.Fatalf("first read stats=%+v events=%d", got, len(page.Events))
	}
	if !slices.Equal(kinds, []wsaudit.Kind{a, b, c}) {
		t.Fatalf("caller's kinds reordered: %v", kinds)
	}
	for _, order := range [][]wsaudit.Kind{{a, c, b}, {b, a, c}, {b, c, a}, {c, a, b}, {c, b, a}} {
		q.Kinds = order
		if same, got := readCounted(t, s, q); got != (ReadStats{}) || !reflect.DeepEqual(same, page) {
			t.Fatalf("order=%v stats=%+v want a cached page", order, got)
		}
	}
	// A whole-history page may differ from a budgeted one.
	q.Scan = ScanWholeHistory
	if _, got := readCounted(t, s, q); got.Attempts != 1 {
		t.Fatalf("other scan bound stats=%+v want its own scan", got)
	}
}
