package wsauditstore

import (
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

func captureStore(t *testing.T) *Store {
	t.Helper()
	return scanStore(t, 3, nil,
		callEvent(1, "call", "deep"), resultEvent(1, "r1", "deep"), resultEvent(2, "r2", "deep"),
		resultEvent(3, "r3", "deep"), resultEvent(3, "r4", "deep"), resultEvent(4, "r5", "deep"))
}

// Lines kept from the metadata scan only save opens: every limit, order and
// cursor gives the page that decoding from a second stream gives.
func TestLineCaptureDoesNotChangePages(t *testing.T) {
	s := captureStore(t)
	entries, _ := s.segments.snapshot("sess")
	var line int64
	for _, seg := range entries {
		if err := s.inspectPageSegment(context.Background(), s.sessions["sess"], seg, func(_ readMetadata, ref recordRef) (bool, error) {
			line = max(line, int64(ref.entry.size))
			return true, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, records := range []int{0, 1, 2, 4} {
		for _, maxBytes := range []int64{0, 1, line, 3 * line} {
			for _, cursor := range []EventReadQuery{{}, {Before: "r4"}, {After: "call"}, {After: "gone"}} {
				q := cursor
				q.IncludeArchived, q.WithContext, q.CallID = true, true, "deep"
				q.MaxRecords, q.MaxBytes = records, maxBytes
				scanCold(s)
				captured, got := readCounted(t, s, q)
				if got.ArchivesOpened > 3 {
					t.Fatalf("query=%+v stats=%+v", q, got)
				}
				// Warm metadata has no line to keep.
				dropPages(s)
				reopened, _ := readCounted(t, s, q)
				if !reflect.DeepEqual(captured, reopened) {
					t.Fatalf("query=%+v\ncaptured %+v\nreopened %+v", q, captured, reopened)
				}
			}
		}
	}
}

func TestLineCaptureOverflowReopens(t *testing.T) {
	s := captureStore(t)
	q := callQuery("deep")
	want, _ := readCounted(t, s, q)
	for _, tc := range []struct {
		budget int64
		opened int
	}{
		{0, 3}, // the production budget
		{1, 6}, // no line fits
	} {
		scanCold(s)
		s.opts.lineCaptureBytes = tc.budget
		p, got := readCounted(t, s, q)
		if got.ArchivesOpened != tc.opened || !reflect.DeepEqual(p, want) {
			t.Fatalf("budget=%d stats=%+v page=%+v", tc.budget, got, p)
		}
	}
	// The newest archive uses up the budget; only the older two reopen.
	entries, _ := s.segments.snapshot("sess")
	var newest int64
	for _, seg := range entries {
		if seg.archiveName == "" || seg.id.seq != 3 {
			continue
		}
		if err := s.inspectPageSegment(context.Background(), s.sessions["sess"], seg, func(_ readMetadata, ref recordRef) (bool, error) {
			if ref.entry.CallID == "deep" {
				newest += int64(ref.entry.size)
			}
			return true, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	scanCold(s)
	s.opts.lineCaptureBytes = newest
	if p, got := readCounted(t, s, q); got.ArchivesOpened != 5 || !reflect.DeepEqual(p, want) {
		t.Fatalf("stats=%+v page=%+v", got, p)
	}
}

func TestLineCaptureAccounting(t *testing.T) {
	ref := func(size int) recordRef { return recordRef{entry: eventIndex{size: size}} }
	q := recordSelection{limits: WindowReadLimits{MaxRecords: 2}}
	scan := []byte("abcd")
	q.keepLine(scan, 100) // nothing selected yet
	for range 3 {
		q.add(ref(4))
		q.keepLine(scan, 100)
	}
	if q.kept != 8 || len(q.refs) != 2 {
		t.Fatalf("kept=%d refs=%d", q.kept, len(q.refs))
	}
	scan[0] = 'x' // the scan buffer is reused after the visit
	if got := string(q.refs[0].line); got != "abcd" {
		t.Fatalf("line=%q", got)
	}
	r := ref(4)
	r.scan = scan
	q.add(r)
	q.keepLine(scan, 3) // too long on its own
	if q.kept != 4 || q.refs[0].line == nil || q.refs[1].line != nil || q.refs[1].scan != nil {
		t.Fatalf("kept=%d refs=%+v", q.kept, q.refs)
	}
	q.keepLine(scan, 7) // displaces the older line
	if q.kept != 4 || q.refs[0].line != nil || string(q.refs[1].line) != "xbcd" {
		t.Fatalf("kept=%d refs=%+v", q.kept, q.refs)
	}
	q.add(ref(4))
	q.keepLine(scan, 8)
	if q.kept != 8 {
		t.Fatalf("kept=%d after an eviction", q.kept)
	}
	q.clear()
	if q.kept != 0 {
		t.Fatalf("kept=%d after clear", q.kept)
	}
}

// The page is decoded while its lines are still referenced, so each line must
// go as soon as its own copy exists.
func TestLineCaptureReleasesDecodedLines(t *testing.T) {
	s := captureStore(t)
	info := s.sessions["sess"]
	entries, _ := s.segments.snapshot("sess")
	var q recordSelection
	defer q.clear()
	for _, seg := range entries {
		if seg.archiveName == "" {
			continue
		}
		if err := s.inspectPageSegment(context.Background(), info, seg, func(m readMetadata, ref recordRef) (bool, error) {
			if m.T == lineEvent {
				q.add(ref)
				q.keepLine(ref.scan, lineCaptureBytes)
			}
			return true, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	for i, r := range q.refs {
		if r.line == nil {
			t.Fatalf("ref %d kept no line", i)
		}
	}
	evs, err := s.decodeRefs(context.Background(), q.refs, nil, nil)
	if err != nil || len(evs) == 0 {
		t.Fatalf("events=%d err=%v", len(evs), err)
	}
	for i, r := range q.refs {
		if r.line != nil || evs[i].ID != r.entry.ID {
			t.Fatalf("ref %d event=%q want %q, line held=%t", i, evs[i].ID, r.entry.ID, r.line != nil)
		}
	}
}

// A malformed line after the call fails a scan that reaches it, and is ignored
// by a page that was full before it, whether or not the body was kept.
func TestLineCaptureMalformedSuffix(t *testing.T) {
	s := scanStore(t, 1, nil, callEvent(1, "call", "deep"), scanEvent{seg: 1, id: "user", kind: wsaudit.KindUser})
	entries, _ := s.segments.snapshot("sess")
	for _, seg := range entries {
		if seg.archiveName == "" {
			continue
		}
		var bad bytes.Buffer
		gz := gzip.NewWriter(&bad)
		_, _ = gz.Write(append(archiveBody(t, s, seg), "malformed\n"...))
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(scanArchivePaths(t, s)[seg.id.seq], bad.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, budget := range []int64{0, 1} {
		scanCold(s)
		s.opts.lineCaptureBytes = budget
		full := EventReadQuery{IncludeArchived: true, After: "s1-0", MaxRecords: 1}
		if p, _ := readCounted(t, s, full); !reflect.DeepEqual(windowIDs(p.Events), []string{"call"}) {
			t.Fatalf("budget=%d page=%+v", budget, p)
		}
		if p, err := s.ReadPage(context.Background(), "sess", callQuery("deep")); err == nil || len(p.Events) != 0 {
			t.Fatalf("budget=%d page=%+v err=%v", budget, p, err)
		}
	}
}
