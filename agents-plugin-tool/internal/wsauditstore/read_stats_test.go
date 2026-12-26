package wsauditstore

import (
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

// readStatsArchive is one archived segment of a 20-event call, followed by a
// RAW tail. It returns the archive's path.
func readStatsArchive(t *testing.T, mutate func(*Options)) (*Store, string) {
	t.Helper()
	s, _ := openTest(t, tempRoot(t), func(o *Options) {
		o.IdleCheckInterval = -1
		if mutate != nil {
			mutate(o)
		}
	})
	for i := uint64(1); i <= 20; i++ {
		kind := wsaudit.KindToolResult
		if i == 1 {
			kind = wsaudit.KindToolCall
		}
		ev := sourced("sess", i, kind)
		ev.CallID = "archive-call"
		mustAppend(t, s, ev)
	}
	mustAppend(t, s, sourced("sess", 21, wsaudit.KindCompaction))
	flush(t, s)
	entries, _ := s.segments.snapshot("sess")
	for _, seg := range entries {
		if seg.raw && seg.id.seq == 1 {
			archiveFreeze(t, s, seg.id)
		}
	}
	entries, _ = s.segments.snapshot("sess")
	for _, seg := range entries {
		if seg.archiveName != "" {
			return s, filepath.Join(s.opts.ArchiveRoot, seg.id.dir, seg.archiveName)
		}
	}
	t.Fatal("missing archive fixture")
	return nil, ""
}

func inflatedSize(t *testing.T, path string) int64 {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	n, err := io.Copy(io.Discard, gz)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func readCounted(t *testing.T, s *Store, q EventReadQuery) (EventPage, ReadStats) {
	t.Helper()
	var c ReadCollector
	page, err := s.ReadPage(WithReadCollector(context.Background(), &c), "sess", q)
	if err != nil {
		t.Fatal(err)
	}
	got := c.Snapshot()
	got.QueueWait = 0 // clock-dependent
	return page, got
}

func readStatsQuery(maxRecords int) EventReadQuery {
	return EventReadQuery{IncludeArchived: true, WithContext: true, CallID: "archive-call", MaxRecords: maxRecords}
}

func TestReadStatsColdAndWarmArchiveRead(t *testing.T) {
	s, path := readStatsArchive(t, nil)
	size := inflatedSize(t, path)

	cold, got := readCounted(t, s, readStatsQuery(30))
	if want := (ReadStats{Attempts: 1, SegmentsVisited: 2, ArchivesOpened: 2, BytesInflated: 2 * size}); got != want || len(cold.Events) != 20 {
		t.Fatalf("cold stats=%+v want %+v events=%d", got, want, len(cold.Events))
	}
	// Warm metadata leaves only the decode open.
	warm, got := readCounted(t, s, readStatsQuery(31))
	if want := (ReadStats{Attempts: 1, SegmentsVisited: 2, ArchivesOpened: 1, BytesInflated: size}); got != want {
		t.Fatalf("warm stats=%+v want %+v", got, want)
	}
	// A decoded page cache hit scans nothing.
	if _, got = readCounted(t, s, readStatsQuery(31)); got != (ReadStats{}) {
		t.Fatalf("page cache hit stats=%+v", got)
	}
	plain, err := s.ReadPage(context.Background(), "sess", readStatsQuery(32))
	if err != nil || !reflect.DeepEqual(plain, warm) || !reflect.DeepEqual(plain.Events, cold.Events) {
		t.Fatalf("uncounted page differs: err=%v page=%+v", err, plain)
	}
}

func TestReadStatsCountsContextPassReinspection(t *testing.T) {
	s, path := readStatsArchive(t, func(o *Options) { o.pageSegmentBytes, o.pageSegmentAdmission = 2<<10, 1024 })
	size := inflatedSize(t, path)
	// Metadata too large to keep is inflated by the metadata, context and
	// decode passes, with or without a collector.
	counted, got := readCounted(t, s, readStatsQuery(30))
	if want := (ReadStats{Attempts: 1, SegmentsVisited: 2, ArchivesOpened: 3, BytesInflated: 3 * size}); got != want {
		t.Fatalf("stats=%+v want %+v", got, want)
	}
	plain, err := s.ReadPage(context.Background(), "sess", readStatsQuery(31))
	if err != nil || len(plain.Context) != 20 || !reflect.DeepEqual(plain, counted) {
		t.Fatalf("uncounted page differs: err=%v page=%+v", err, plain)
	}
}

func TestReadStatsKeptOnFailedRead(t *testing.T) {
	s, path := readStatsArchive(t, nil)
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, st.Size()-4); err != nil {
		t.Fatal(err)
	}
	var c ReadCollector
	if _, err := s.ReadPage(WithReadCollector(context.Background(), &c), "sess", readStatsQuery(30)); err == nil {
		t.Fatal("truncated archive read succeeded")
	}
	if got := c.Snapshot(); got.Attempts != 1 || got.ArchivesOpened != 1 || got.BytesInflated <= 0 {
		t.Fatalf("stats=%+v", got)
	}
}

func TestReadCollectorTotalsConcurrentReads(t *testing.T) {
	s, _ := readStatsArchive(t, nil)
	var c ReadCollector
	ctx := WithReadCollector(context.Background(), &c)
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.ReadPage(ctx, "sess", readStatsQuery(30+i)); err != nil {
				t.Error(err)
			}
			_ = c.Snapshot()
		}()
	}
	wg.Wait()
	if got := c.Snapshot(); got.Attempts != 4 || got.SegmentsVisited != 8 {
		t.Fatalf("stats=%+v", got)
	}
}
