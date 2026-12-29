package wsauditstore

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestReadPageRawCursorNeverOpensColdArchives(t *testing.T) {
	s, latest, _ := seedMultiArchiveAndResidentRing(t)
	call := sourced("sess", 35, wsaudit.KindToolCall)
	call.CallID = "live-call"
	mustAppend(t, s, call)
	result := sourced("sess", 36, wsaudit.KindToolResult)
	result.CallID = call.CallID
	mustAppend(t, s, result)
	flush(t, s)
	before := wsstate.FileIOCounters()
	page, err := s.ReadPage(context.Background(), "sess", EventReadQuery{After: latest, IncludeArchived: true, WithContext: true, MaxRecords: 10})
	after := wsstate.FileIOCounters()
	if err != nil || !page.CursorFound || page.End || !reflect.DeepEqual(windowIDs(page.Events), []string{call.ID, result.ID}) || len(page.Context) != 2 {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	for key, value := range after {
		// Only the selected resident RAW segment needs a lazy open. Archive
		// inspection and decoding remain forbidden.
		want := int64(0)
		if key == "file_io_open_file" {
			want = 1
		}
		if (strings.Contains(key, "file_io_site:wsauditstore/counted_readers.go:") || key == "file_io_open" || key == "file_io_open_file") && value-before[key] != want {
			t.Fatalf("live RAW tail touched archive I/O: %s delta=%d", key, value-before[key])
		}
	}
	s.reads.mu.Lock()
	cached := len(s.reads.segments)
	s.reads.mu.Unlock()
	if cached != 0 {
		t.Fatalf("RAW probe inspected %d archive segments", cached)
	}
}

func TestReadPageRawCursorSkippedArchivesKeepEndUnknown(t *testing.T) {
	s, latest, _ := seedMultiArchiveAndResidentRing(t)
	next := sourced("sess", 35, wsaudit.KindToolCall)
	next.CallID = "only-filtered-call"
	mustAppend(t, s, next)
	flush(t, s)
	p, err := s.ReadPage(context.Background(), "sess", EventReadQuery{After: latest, CallID: next.CallID, IncludeArchived: true})
	// No RAW pre-cursor record matches this filter; skipped archives still
	// prevent End from asserting that no older match exists.
	if err != nil || p.End || !p.CursorFound || len(p.Events) != 1 {
		t.Fatalf("page=%+v err=%v", p, err)
	}
}

func TestReadPageMissingRawPositionDoesNotFallBackToArchives(t *testing.T) {
	s, _, _ := seedMultiArchiveAndResidentRing(t)
	before := wsstate.FileIOCounters()
	p, err := s.ReadPage(context.Background(), "sess", EventReadQuery{After: "ev-1", CursorPosition: "r:missing", IncludeArchived: true})
	after := wsstate.FileIOCounters()
	if err != nil || p.CursorFound || len(p.Events) != 0 {
		t.Fatalf("page=%+v err=%v", p, err)
	}
	for key, value := range after {
		if strings.Contains(key, "file_io_site:wsauditstore/counted_readers.go:") && value != before[key] {
			t.Fatalf("missing RAW cursor inspected archive: %s", key)
		}
	}
}

func TestReadPageEmptySessionStillFindsAscendingCursor(t *testing.T) {
	s := windowStore(t)
	// A flushed header-only ring is an existing empty session.
	loaded(t, s, "sess")
	for _, pos := range []string{"", "r:missing", "a:missing"} {
		p, err := s.ReadPage(context.Background(), "sess", EventReadQuery{After: "missing", CursorPosition: pos, IncludeArchived: true})
		if err != nil || !p.CursorFound || !p.End || len(p.Events) != 0 {
			t.Fatalf("position=%s page=%+v err=%v", pos, p, err)
		}
	}
}
