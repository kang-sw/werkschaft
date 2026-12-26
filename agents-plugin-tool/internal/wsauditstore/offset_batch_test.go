package wsauditstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Queue the entire fixture behind a known writer boundary, without sleeps or
// relying on scheduling speed to make several appends arrive in one take().
func holdAuditWriter(t *testing.T, s *Store) func() {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	free := func() { once.Do(func() { close(release) }) }
	t.Cleanup(free)
	if err := s.control(job{kind: jobBarrier, fn: func() { close(entered); <-release }}); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "audit writer held at barrier", entered)
	return free
}

func TestReadyAppendsBatchAndFlushLatestBoundary(t *testing.T) {
	s, _ := openTest(t, tempRoot(t), nil)
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolCall))
	flush(t, s)
	orig := writeFile
	t.Cleanup(func() { writeFile = orig })
	var eventWrites, finWrites, totalWrites atomic.Int64
	writeFile = func(f *os.File, p []byte) (int, error) {
		totalWrites.Add(1)
		if bytes.Contains(p, []byte(`"t":"e"`)) {
			eventWrites.Add(1)
		}
		if bytes.Contains(p, []byte(`"t":"fin"`)) {
			finWrites.Add(1)
		}
		return orig(f, p)
	}
	free := holdAuditWriter(t, s)
	for i := uint64(2); i <= 65; i++ {
		mustAppend(t, s, sourced("sess", i, wsaudit.KindToolCall))
	}
	for i := uint64(2); i <= 65; i++ {
		if err := s.Finalize(context.Background(), "sess", "holder:1", i); err != nil {
			t.Fatal(err)
		}
	}
	free()
	flush(t, s)
	if eventWrites.Load() != 1 || finWrites.Load() != 1 || totalWrites.Load() != 1 {
		t.Fatalf("event writes=%d fin writes=%d total=%d; want one combined write", eventWrites.Load(), finWrites.Load(), totalWrites.Load())
	}
	if evs := events(t, s, "sess"); len(evs) != 65 || evs[64].Seq != 65 {
		t.Fatalf("retained %d events", len(evs))
	}
	if rec := s.Recover("sess", "holder:1"); rec.Boundary != 65 || rec.MaxSeq != 65 {
		t.Fatalf("recovery=%+v", rec)
	}
	before := finWrites.Load()
	_ = s.Finalize(context.Background(), "sess", "holder:1", 65)
	flush(t, s)
	if finWrites.Load() != before {
		t.Fatal("unchanged boundary emitted a redundant fin")
	}
	free = holdAuditWriter(t, s)
	mustAppend(t, s, sourced("sess", 66, wsaudit.KindToolCall))
	if err := s.Finalize(context.Background(), "sess", "holder:1", 66); err != nil {
		t.Fatal(err)
	}
	free()
	flush(t, s)
	if totalWrites.Load() != 2 {
		t.Fatalf("single-event idle boundary made %d total writes; want 2 across both batches", totalWrites.Load())
	}
}

func TestBatchFailureKeepsHealthyPeers(t *testing.T) {
	root := tempRoot(t)
	s, _ := openTest(t, root, nil)
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolCall))
	flush(t, s)
	orig := writeFile
	t.Cleanup(func() { writeFile = orig })
	writeFile = func(f *os.File, p []byte) (int, error) {
		if bytes.Contains(p, []byte(`"id":"ev-3"`)) {
			return 0, errors.New("bad record")
		}
		return orig(f, p)
	}
	free := holdAuditWriter(t, s)
	for i := uint64(2); i <= 4; i++ {
		mustAppend(t, s, sourced("sess", i, wsaudit.KindToolCall))
	}
	free()
	flush(t, s)
	if got := fmt.Sprint(sourceSeqs(t, s, "sess")); got != "[1 2 4]" {
		t.Fatal(got)
	}
	if lossCount(t, s, "sess") != 1 || s.Dropped() != 1 {
		t.Fatal("failed batch changed per-record loss accounting")
	}
	_ = s.Close()
	writeFile = orig
	reopened, _ := openTest(t, root, nil)
	loaded(t, reopened, "sess")
	if got := fmt.Sprint(sourceSeqs(t, reopened, "sess")); got != "[1 2 4]" {
		t.Fatal(got)
	}
}

func TestBatchShortWritePublishesWholePrefixExactlyOnce(t *testing.T) {
	s, _ := openTest(t, tempRoot(t), nil)
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolCall))
	flush(t, s)
	orig := writeFile
	t.Cleanup(func() { writeFile = orig })
	var injected bool
	writeFile = func(f *os.File, p []byte) (int, error) {
		if !injected && bytes.Count(p, []byte(`"t":"e"`)) > 1 {
			injected = true
			n := bytes.IndexByte(p, '\n') + 1 + 7 // one complete line, then a torn next line
			written, err := orig(f, p[:n])
			if err != nil {
				return written, err
			}
			return written, errors.New("short batch")
		}
		return orig(f, p)
	}
	free := holdAuditWriter(t, s)
	for i := uint64(2); i <= 5; i++ {
		mustAppend(t, s, sourced("sess", i, wsaudit.KindToolCall))
	}
	free()
	flush(t, s)
	if !injected {
		t.Fatal("fixture did not reach a multi-event write")
	}
	if got := fmt.Sprint(sourceSeqs(t, s, "sess")); got != "[1 2 3 4 5]" {
		t.Fatal(got)
	}
	root := s.opts.Root
	_ = s.Close()
	writeFile = orig
	reopened, _ := openTest(t, root, nil)
	loaded(t, reopened, "sess")
	if got := fmt.Sprint(sourceSeqs(t, reopened, "sess")); got != "[1 2 3 4 5]" {
		t.Fatal(got)
	}
}

// Recover a sizable pinned history with distinct decoded bodies. Retained
// heap must scale with its offsets/keys, rather than its eight MiB payload.
func TestPinnedRecoveryRetainsIndexNotBodies(t *testing.T) {
	root := tempRoot(t)
	dir := filepath.Join(root, "sess")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, segmentName(1)))
	if err != nil {
		t.Fatal(err)
	}
	header, _ := encodeLine(line{T: lineHeader, V: RingSchemaVersion, Session: "sess", State: &headerState{}})
	if _, err = f.Write(header); err != nil {
		t.Fatal(err)
	}
	const count = 128
	for i := uint64(1); i <= count; i++ {
		ev := sourced("sess", i, wsaudit.KindToolResult)
		ev.Out = strings.Repeat("x", 64<<10) + fmt.Sprint(i)
		raw, _ := encodeLine(line{T: lineEvent, Event: &ev.Envelope, ID: &ev.id})
		if _, err = f.Write(raw); err != nil {
			t.Fatal(err)
		}
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	s, _ := openTest(t, root, func(o *Options) { o.IdleCheckInterval = -1 })
	s.PinCapture("sess")
	defer s.UnpinCapture("sess")
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	loaded(t, s, "sess")
	runtime.GC()
	runtime.ReadMemStats(&after)
	if after.HeapAlloc > before.HeapAlloc+2<<20 {
		t.Fatalf("pinned index retained %d extra bytes for 8 MiB history", after.HeapAlloc-before.HeapAlloc)
	}
	got, ok, err := s.Event(context.Background(), "sess", "ev-128")
	if err != nil || !ok || got.Out != strings.Repeat("x", 64<<10)+"128" {
		t.Fatalf("offset body lookup: found=%v err=%v", ok, err)
	}
	v := view(t, s, "sess")
	if len(v.Events) != count || cacheableView(v) {
		t.Fatal("large payload should remain query-owned, not cached")
	}
	runtime.KeepAlive(s)
}

func TestOffsetSnapshotSurvivesDeletionWithoutBlockingWriter(t *testing.T) {
	s, _ := openTest(t, tempRoot(t), nil)
	for i := uint64(1); i <= 10; i++ {
		mustAppend(t, s, sourced("sess", i, wsaudit.KindToolCall))
	}
	flush(t, s)
	orig := readRecord
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once, freed sync.Once
	free := func() { freed.Do(func() { close(release) }) }
	readRecord = func(f *os.File, p []byte, off int64) (int, error) {
		once.Do(func() { close(entered); <-release })
		return orig(f, p, off)
	}
	t.Cleanup(func() { free(); wstestutil.WaitSignal(t, "query finished", done); readRecord = orig })
	var snap View
	var queryErr error
	go func() { defer close(done); snap, queryErr = s.View(context.Background(), "sess") }()
	wstestutil.WaitSignal(t, "query acquired segment handles", entered)
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 0))
	defer cancel()
	if err := s.DeleteSession(ctx, "sess"); err != nil {
		t.Fatal(err)
	}
	free()
	wstestutil.WaitSignal(t, "query decoded deleted segment", done)
	if queryErr != nil || len(snap.Events) != 10 || snap.Events[0].ID != "ev-1" {
		t.Fatalf("old snapshot events=%d error=%v", len(snap.Events), queryErr)
	}
	if v := view(t, s, "sess"); len(v.Events) != 0 {
		t.Fatal("deleted session remained visible")
	}
}

func TestOffsetPointAndCallLookupReadOnlyMatches(t *testing.T) {
	s, _ := openTest(t, tempRoot(t), nil)
	for i := uint64(1); i <= 20; i++ {
		ev := sourced("sess", i, wsaudit.KindToolCall)
		if i%5 == 0 {
			ev.CallID = "match"
		}
		mustAppend(t, s, ev)
	}
	flush(t, s)
	orig := readRecord
	t.Cleanup(func() { readRecord = orig })
	var reads atomic.Int64
	readRecord = func(f *os.File, p []byte, off int64) (int, error) { reads.Add(1); return orig(f, p, off) }
	got, ok, err := s.Event(context.Background(), "sess", "ev-17")
	if err != nil || !ok || got.ID != "ev-17" || reads.Load() != 1 {
		t.Fatalf("point lookup found=%v reads=%d err=%v", ok, reads.Load(), err)
	}
	reads.Store(0)
	evs, err := s.EventsByCallID(context.Background(), "sess", "match")
	if err != nil || len(evs) != 4 || reads.Load() != 1 {
		t.Fatalf("call lookup len=%d reads=%d err=%v", len(evs), reads.Load(), err)
	}
}

// Offset queries use the same Envelope.UnmarshalJSON contract as recovery.
// That contract decodes numeric Meta through float64; the retained JSONL bytes
// still preserve the producer's exact integer encoding.
func TestOffsetDecodeMatchesEnvelopeRecovery(t *testing.T) {
	root := tempRoot(t)
	s, _ := openTest(t, root, nil)
	ev := sourced("sess", 1, wsaudit.KindToolCall)
	ev.Meta = map[string]any{"large": int64(9007199254740993), "nested": map[string]any{"negative": int64(-9007199254740993)}}
	prepared, err := prepare(ev.Envelope, s.limits, nil)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(prepared)
	if err != nil {
		t.Fatal(err)
	}
	var recovered wsaudit.Envelope
	if err := json.Unmarshal(encoded, &recovered); err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(recovered.Meta)
	if err != nil {
		t.Fatal(err)
	}
	mustAppend(t, s, ev)
	flush(t, s)
	disk, err := os.ReadFile(filepath.Join(root, "sess", segmentName(1)))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(disk, []byte(`"large":9007199254740993`)) || !bytes.Contains(disk, []byte(`"negative":-9007199254740993`)) {
		t.Fatalf("stored metadata encoding changed: %s", disk)
	}
	check := func(v View) {
		t.Helper()
		if len(v.Events) != 1 {
			t.Fatalf("events=%d, want 1", len(v.Events))
		}
		raw, err := json.Marshal(v.Events[0].Meta)
		if err != nil || !bytes.Equal(raw, want) {
			t.Fatalf("metadata differs from Envelope recovery: got=%s want=%s err=%v", raw, want, err)
		}
	}
	check(view(t, s, "sess"))
	_ = s.Close()
	reopened, _ := openTest(t, root, nil)
	check(view(t, reopened, "sess"))
	loaded(t, reopened, "sess")
	check(view(t, reopened, "sess"))
}

func TestOffsetReadsAfterCloseReturnClosed(t *testing.T) {
	s, _ := openTest(t, tempRoot(t), nil)
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolCall))
	flush(t, s)
	_ = s.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	var viewErr, eventErr error
	go func() { defer close(done); _, viewErr = s.View(ctx, "sess"); _, eventErr = s.Events(ctx, "sess") }()
	t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "closed-store readers stopped", done) })
	wstestutil.WaitSignal(t, "closed-store readers return", done)
	if !errors.Is(viewErr, ErrClosed) || !errors.Is(eventErr, ErrClosed) {
		t.Fatalf("View=%v Events=%v", viewErr, eventErr)
	}
}

func TestOffsetRejectsShortRecordRead(t *testing.T) {
	s, _ := openTest(t, tempRoot(t), nil)
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolCall))
	flush(t, s)
	orig := readRecord
	t.Cleanup(func() { readRecord = orig })
	readRecord = func(f *os.File, p []byte, off int64) (int, error) {
		n, err := orig(f, p, off)
		if err == nil {
			n--
		}
		return n, err
	}
	if _, err := s.View(context.Background(), "sess"); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("short read error=%v", err)
	}
}
