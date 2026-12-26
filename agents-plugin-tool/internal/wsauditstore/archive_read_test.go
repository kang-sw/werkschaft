package wsauditstore

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestArchivePageSelectsOnlyRequestedRecordsAndNeverWrites(t *testing.T) {
	s, first, _ := archiveSeed(t, nil)
	archiveFreeze(t, s, first.id)
	calls := windowGzipCounter(t, s)
	old := decodeRecord
	var decoded atomic.Int64
	decodeRecord = func(raw []byte) (wsaudit.Envelope, error) { decoded.Add(1); return old(raw) }
	t.Cleanup(func() { decodeRecord = old })
	for _, cold := range []bool{false, true} {
		if cold {
			windowUnload(t, s)
		}
		before := wsstate.FileIOCounters()
		calls.Store(0)
		decoded.Store(0)
		p, err := s.ReadPage(context.Background(), "sess", EventReadQuery{IncludeArchived: true, EventID: "ev-1", MaxRecords: 1})
		if err != nil || len(p.Events) != 1 || p.Events[0].ID != "ev-1" || len(p.Origins) != 1 || !p.Origins[0].Archived || p.Origins[0].Generation == "" {
			t.Fatalf("page=%+v err=%v", p, err)
		}
		// The first read decodes the line its metadata scan kept. Immutable
		// metadata survives idle unload, which leaves the second one to decode.
		if calls.Load() != 1 || decoded.Load() != 1 {
			t.Fatalf("gzip=%d decoded=%d want one stream, one decoded body", calls.Load(), decoded.Load())
		}
		after := wsstate.FileIOCounters()
		for _, key := range []string{"file_io_write", "file_io_create_temp", "file_io_rename", "file_io_truncate", "file_io_mkdir", "file_io_remove"} {
			if after[key] != before[key] {
				t.Fatalf("cold inspection wrote %s", key)
			}
		}
		calls.Store(0)
		p, err = s.ReadPage(context.Background(), "sess", EventReadQuery{MaxRecords: 1})
		if err != nil || p.ArchivedOmitted != 1 || calls.Load() != 0 || !p.End || !reflect.DeepEqual(windowIDs(p.Events), []string{"ev-2"}) {
			t.Fatal(p, err, calls.Load())
		}
	}
}

func TestArchivePageBoundedSelectionAcrossLargeSegment(t *testing.T) {
	s := windowStore(t)
	body := strings.Repeat("payload", 4096)
	for i := uint64(1); i <= 100; i++ {
		it := sourced("sess", i, wsaudit.KindToolResult)
		it.Out = body
		mustAppend(t, s, it)
	}
	mustAppend(t, s, sourced("sess", 101, wsaudit.KindCompaction))
	flush(t, s)
	entries, _ := s.segments.snapshot("sess")
	for _, seg := range entries {
		if seg.raw && seg.id.seq < 2 {
			archiveFreeze(t, s, seg.id)
		}
	}
	old := decodeRecord
	var decodedBytes, decodedRecords atomic.Int64
	decodeRecord = func(raw []byte) (wsaudit.Envelope, error) {
		decodedBytes.Add(int64(len(raw)))
		decodedRecords.Add(1)
		return old(raw)
	}
	t.Cleanup(func() { decodeRecord = old })
	p, err := s.ReadPage(context.Background(), "sess", EventReadQuery{IncludeArchived: true, Before: "ev-101", MaxRecords: 2, MaxBytes: 128 << 10})
	if err != nil || p.End || !reflect.DeepEqual(windowIDs(p.Events), []string{"ev-99", "ev-100"}) {
		t.Fatal(p, err)
	}
	if decodedRecords.Load() != 2 || decodedBytes.Load() > 128<<10 {
		t.Fatalf("decoded records=%d bytes=%d", decodedRecords.Load(), decodedBytes.Load())
	}
}

func TestArchivePageCursorsAndFilters(t *testing.T) {
	s := windowStore(t)
	for i := uint64(1); i <= 6; i++ {
		kind := wsaudit.KindToolResult
		if i == 4 {
			kind = wsaudit.KindCompaction
		}
		mustAppend(t, s, sourced("sess", i, kind))
	}
	flush(t, s)
	entries, _ := s.segments.snapshot("sess")
	for _, seg := range entries {
		if seg.id.seq == 1 {
			archiveFreeze(t, s, seg.id)
		}
	}
	cases := []struct {
		q   EventReadQuery
		ids []string
		end bool
	}{
		{EventReadQuery{IncludeArchived: true, MaxRecords: 2}, []string{"ev-5", "ev-6"}, false},
		{EventReadQuery{IncludeArchived: true, Before: "ev-5", MaxRecords: 2}, []string{"ev-3", "ev-4"}, false},
		{EventReadQuery{IncludeArchived: true, Before: "ev-3", MaxRecords: 2}, []string{"ev-1", "ev-2"}, true},
		{EventReadQuery{IncludeArchived: true, After: "ev-2", MaxRecords: 2}, []string{"ev-3", "ev-4"}, false},
		{EventReadQuery{IncludeArchived: true, After: "ev-4", MaxRecords: 2, Kinds: []wsaudit.Kind{wsaudit.KindToolResult}}, []string{"ev-5", "ev-6"}, false},
	}
	for _, tc := range cases {
		p, err := s.ReadPage(context.Background(), "sess", tc.q)
		if err != nil || !p.CursorFound || p.End != tc.end || !reflect.DeepEqual(windowIDs(p.Events), tc.ids) {
			t.Fatalf("query=%+v page=%+v err=%v", tc.q, p, err)
		}
	}
	p, err := s.ReadPage(context.Background(), "sess", EventReadQuery{IncludeArchived: true, Before: "gone", MaxRecords: 2})
	if err != nil || p.CursorFound {
		t.Fatal(p, err)
	}
}

func TestArchiveCurrentClosedWindowAndCorruption(t *testing.T) {
	alive := atomic.Bool{}
	alive.Store(true)
	s, first, _ := archiveSeed(t, func(o *Options) { o.IsAlive = func(string) bool { return alive.Load() } })
	archiveFreeze(t, s, first.id)
	mustAppend(t, s, sourced("sess", 3, wsaudit.KindToolResult))
	flush(t, s)
	alive.Store(false)
	windowWriter(t, s, func() error { return s.sealClosedTail(s.sessions["sess"]) })
	entries, _ := s.segments.snapshot("sess")
	var current retainedSegment
	for _, seg := range entries {
		if seg.raw && seg.id.seq == 2 {
			current = seg
			archiveFreeze(t, s, seg.id)
		}
	}
	w, err := s.CurrentWindow(context.Background(), "sess", WindowReadLimits{MaxRecords: 1, MaxBytes: 4096})
	if err != nil || !w.Available || !w.Cut || !w.Archived || w.Lost || w.Compaction == nil || w.Compaction.ID != "ev-2" || !reflect.DeepEqual(windowIDs(w.Events), []string{"ev-3"}) {
		t.Fatalf("closed window=%+v %v", w, err)
	}
	seg := archiveEntry(t, s, current.id)
	if err := os.WriteFile(filepath.Join(s.opts.ArchiveRoot, "sess", seg.archiveName), []byte("corrupt gzip"), 0600); err != nil {
		t.Fatal(err)
	}
	w, err = s.CurrentWindow(context.Background(), "sess", WindowReadLimits{MaxRecords: 1})
	if !errors.Is(err, ErrUnavailable) || w.Available {
		t.Fatalf("corrupt window=%+v err=%v", w, err)
	}
	p, err := s.ReadPage(context.Background(), "sess", EventReadQuery{IncludeArchived: true, EventID: "ev-3", MaxRecords: 1})
	if !errors.Is(err, ErrUnavailable) || len(p.Events) != 0 {
		t.Fatal(p, err)
	}
}

func TestArchiveReadSeparatesRecreatedGeneration(t *testing.T) {
	s, first, raw := archiveSeed(t, nil)
	archiveFreeze(t, s, first.id)
	oldGeneration := bytes.Clone(raw)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(s.opts.Root, "sess")); err != nil {
		t.Fatal(err)
	}
	reopened, _ := openTest(t, s.opts.Root, func(o *Options) { o.IdleCheckInterval = -1 })
	mustAppend(t, reopened, sourced("sess", 1, wsaudit.KindToolResult))
	w, err := reopened.CurrentWindow(context.Background(), "sess", WindowReadLimits{MaxRecords: 10})
	if err != nil || w.Cut || w.Archived || w.Compaction != nil || len(w.Events) != 1 {
		t.Fatal(w, err)
	}
	p, err := reopened.ReadPage(context.Background(), "sess", EventReadQuery{IncludeArchived: true, MaxRecords: 10})
	if err != nil || len(p.Events) != 2 || len(p.Origins) != 2 || !p.Origins[0].Archived || p.Origins[1].Archived || p.Origins[0].Generation == p.Origins[1].Generation {
		t.Fatal(p, err)
	}
	if !bytes.Equal(oldGeneration, archiveBody(t, reopened, archiveEntry(t, reopened, first.id))) {
		t.Fatal("read changed original generation")
	}
}

func TestCurrentWindowLossResetsAtCutAndSurvivesTailSnapshot(t *testing.T) {
	s := windowStore(t)
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
	if err := s.RecordLoss(context.Background(), "sess", wsaudit.SourceID{Source: "holder:1", Seq: 2}, "missing"); err != nil {
		t.Fatal(err)
	}
	w, err := s.CurrentWindow(context.Background(), "sess", WindowReadLimits{MaxRecords: 1})
	if err != nil || !w.Lost {
		t.Fatal(w, err)
	}
	mustAppend(t, s, sourced("sess", 3, wsaudit.KindCompaction))
	w, err = s.CurrentWindow(context.Background(), "sess", WindowReadLimits{MaxRecords: 1})
	if err != nil || w.Lost {
		t.Fatal(w, err)
	}
	if err := s.RecordLoss(context.Background(), "sess", wsaudit.SourceID{Source: "holder:1", Seq: 4}, "missing"); err != nil {
		t.Fatal(err)
	}
	windowWriter(t, s, func() error {
		r := s.sessions["sess"].ring
		r.forceRotate = true
		_, err := r.write(nil, s.limits.SegmentBytes(), s.limits.EffectiveSessionBytes(), nil)
		s.account(s.sessions["sess"])
		return err
	})
	windowUnload(t, s)
	w, err = s.CurrentWindow(context.Background(), "sess", WindowReadLimits{MaxRecords: 1})
	if err != nil || !w.Lost {
		t.Fatalf("loss snapshot %+v %v", w, err)
	}
}

func TestArchiveReadEmptyGzipIsUnavailable(t *testing.T) {
	s, first, _ := archiveSeed(t, nil)
	archiveFreeze(t, s, first.id)
	seg := archiveEntry(t, s, first.id)
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.opts.ArchiveRoot, "sess", seg.archiveName), b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := s.ReadPage(context.Background(), "sess", EventReadQuery{IncludeArchived: true, EventID: "ev-1", MaxRecords: 1})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatal(fmt.Sprint(err))
	}
}

// An old index snapshot can drop optional coverage. Default reads preserve
// uncertainty until a requested archive supplies generation-matching proof.
func historyAssertUnknownThenInspect(t *testing.T, s *Store, generation string) {
	t.Helper()
	calls := windowGzipCounter(t, s)
	calls.Store(0)
	v, err := s.View(context.Background(), "sess")
	if err != nil || v.Cut || !v.HistoryUnknown {
		t.Fatalf("unknown view=%+v err=%v", v, err)
	}
	w, err := s.CurrentWindow(context.Background(), "sess", WindowReadLimits{MaxRecords: 1})
	if err != nil || !w.Available || !w.HistoryUnknown || w.Lost || w.Compaction == nil {
		t.Fatal(w, err)
	}
	ev, ok, err := s.LatestCompaction(context.Background(), "sess")
	if err != nil || !ok || ev.Meta[MetaHistoryUnknown] != true || calls.Load() != 0 {
		t.Fatal(ev, ok, err, calls.Load())
	}
	if s.historyState("sess").Known {
		t.Fatal("unknown coverage reported as known")
	}
	before := wsstate.FileIOCounters()
	p, err := s.ReadPage(context.Background(), "sess", EventReadQuery{IncludeArchived: true, EventID: "ev-1", MaxRecords: 1})
	if err != nil || len(p.Events) != 1 || p.HistoryUnknown || calls.Load() == 0 {
		t.Fatal(p, err, calls.Load())
	}
	after := wsstate.FileIOCounters()
	for _, key := range []string{"file_io_write", "file_io_create_temp", "file_io_atomic_replace", "file_io_mkdir", "file_io_rename"} {
		if after[key] != before[key] {
			t.Fatalf("coverage memo wrote %s", key)
		}
	}
	calls.Store(0)
	v, err = s.View(context.Background(), "sess")
	h := s.historyState("sess")
	if err != nil || v.Cut || v.HistoryUnknown || !h.Known || h.Generation != generation || calls.Load() != 0 {
		t.Fatal(v, h, err, calls.Load())
	}
	w, err = s.CurrentWindow(context.Background(), "sess", WindowReadLimits{MaxRecords: 1})
	if err != nil || w.HistoryUnknown || w.Lost || calls.Load() != 0 {
		t.Fatal(w, err, calls.Load())
	}
}
