package wsmailbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func ringBufferOpen(t *testing.T, persistent bool) *ring {
	t.Helper()
	r := &ring{}
	st := emptyState()
	if err := r.open(t.TempDir(), persistent, 0, &st); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.close() })
	return r
}

func ringBufferRecord(body string) *record {
	return &record{Kind: recordTx, Op: "send", At: "2027-01-01T00:00:00Z",
		Named: map[string]*namedDelta{"mail": {Queues: map[string]queueDelta{
			"lead": {Add: []Envelope{{Content: body, SentAt: "2027-01-01T00:00:00Z"}}},
		}}},
	}
}

func ringBufferJSON(t *testing.T, rec *record) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(rec); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func ringBufferRead(t *testing.T, r *ring) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(r.dir, segmentName(r.seq)))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func ringBufferReleased(t *testing.T, r *ring) {
	t.Helper()
	if r.buf.Len() != 0 || r.buf.Cap() != 0 {
		t.Fatalf("buffer len/cap = %d/%d, want 0/0", r.buf.Len(), r.buf.Cap())
	}
}

func TestRingBufferLargeAppend(t *testing.T) {
	for _, persistent := range []bool{false, true} {
		t.Run(fmt.Sprint(persistent), func(t *testing.T) {
			r := ringBufferOpen(t, persistent)
			before := ringBufferRead(t, r)
			body := strings.Repeat("<>&", ringBufferRetainBytes)
			rec := ringBufferRecord(body)
			want := ringBufferJSON(t, rec)
			oldSize, oldSince := r.size, r.sinceSnapshot
			if err := r.append(rec); err != nil {
				t.Fatal(err)
			}
			ringBufferReleased(t, r)
			if r.size != oldSize+int64(len(want)) || r.sinceSnapshot != oldSince+int64(len(want)) {
				t.Fatalf("append counters = %d/%d, record bytes = %d", r.size, r.sinceSnapshot, len(want))
			}
			if raw := ringBufferRead(t, r); !bytes.Equal(raw, append(before, want...)) {
				t.Fatal("append changed JSONL bytes, HTML escaping, or newline framing")
			}
			if err := r.close(); err != nil {
				t.Fatal(err)
			}
			var restored state
			if err := r.open(r.dir, persistent, 0, &restored); err != nil {
				t.Fatal(err)
			}
			if got := contents(restored.Named["mail"].Queues["lead"]); got != body {
				t.Fatal("reopened delta lost content")
			}
			if r.size != oldSize+int64(len(want)) || r.sinceSnapshot != int64(len(want)) {
				t.Fatal("reopened append counters differ")
			}
		})
	}
}

func TestRingBufferLargeRotate(t *testing.T) {
	prevNow := storeNow
	storeNow = func() time.Time { return time.Unix(1800000000, 0).UTC() }
	t.Cleanup(func() { storeNow = prevNow })
	for _, persistent := range []bool{false, true} {
		t.Run(fmt.Sprint(persistent), func(t *testing.T) {
			r := ringBufferOpen(t, persistent)
			st := emptyState()
			body := strings.Repeat("<>&", ringBufferRetainBytes)
			rec := ringBufferRecord(body)
			if err := r.append(rec); err != nil {
				t.Fatal(err)
			}
			st.apply(rec)
			want := ringBufferJSON(t, &record{Kind: recordSnapshot, At: storeNow().Format(time.RFC3339Nano), State: &st})
			oldSeq := r.seq
			if err := r.rotate(&st); err != nil {
				t.Fatal(err)
			}
			ringBufferReleased(t, r)
			if r.seq != oldSeq+1 || r.size != int64(len(want)) || r.lastSnapshotBytes != int64(len(want)) || r.sinceSnapshot != 0 {
				t.Fatalf("rotation counters = seq %d size %d snapshot %d delta %d", r.seq, r.size, r.lastSnapshotBytes, r.sinceSnapshot)
			}
			if !bytes.Equal(ringBufferRead(t, r), want) {
				t.Fatal("snapshot JSONL changed")
			}
			if err := r.close(); err != nil {
				t.Fatal(err)
			}
			var restored state
			if err := r.open(r.dir, persistent, 0, &restored); err != nil {
				t.Fatal(err)
			}
			if contents(restored.Named["mail"].Queues["lead"]) != body || r.lastSnapshotBytes != int64(len(want)) || r.sinceSnapshot != 0 {
				t.Fatal("rotation replay or snapshot accounting changed")
			}
		})
	}
}

func TestRingBufferCapacityAndReuse(t *testing.T) {
	for _, capacity := range []int{1024, ringBufferRetainBytes, ringBufferRetainBytes + 1} {
		t.Run(fmt.Sprint(capacity), func(t *testing.T) {
			r := ringBufferOpen(t, true)
			backing := make([]byte, capacity)
			r.buf = *bytes.NewBuffer(backing[:0])
			rec := ringBufferRecord("small")
			for i := 0; i < 10; i++ {
				if err := r.append(rec); err != nil {
					t.Fatal(err)
				}
				if capacity > ringBufferRetainBytes && i == 0 {
					ringBufferReleased(t, r)
					break
				}
				if r.buf.Len() != 0 || r.buf.Cap() != capacity || &r.buf.Bytes()[:capacity][0] != &backing[0] {
					t.Fatal("small append replaced reusable backing array")
				}
			}
		})
	}

	// Measure buffer allocations independently of encoding/json's sync.Pool:
	// race instrumentation randomly drops pool entries, so whole-append
	// allocation totals cannot reliably compare two consecutive samples.
	r, baseline := ringBufferOpen(t, true), ringBufferOpen(t, true)
	rec := ringBufferRecord("warm")
	encoded := ringBufferJSON(t, rec)
	if err := r.append(rec); err != nil {
		t.Fatal(err)
	}
	if err := baseline.append(rec); err != nil {
		t.Fatal(err)
	}
	before := testing.AllocsPerRun(100, func() {
		baseline.buf.Reset()
		_, _ = baseline.buf.Write(encoded)
	})
	after := testing.AllocsPerRun(100, func() {
		_, _ = r.buf.Write(encoded)
		r.releaseBuffer()
	})
	t.Logf("warm buffer allocations: reset-only=%g cleanup=%g", before, after)
	if before != 0 || after != 0 {
		t.Fatalf("warm buffer allocated: reset-only=%g cleanup=%g", before, after)
	}
}

func TestRingBufferAppendErrors(t *testing.T) {
	for _, failure := range []string{"encode", "open", "write"} {
		t.Run(failure, func(t *testing.T) {
			r := ringBufferOpen(t, true)
			oldSize, oldSince := r.size, r.sinceSnapshot
			before := ringBufferRead(t, r)
			injected := errors.New("encode failure")
			switch failure {
			case "encode":
				r.buf.Grow(ringBufferRetainBytes + 1)
				prev := ringEncodeRecord
				ringEncodeRecord = func(*json.Encoder, any) error { return injected }
				t.Cleanup(func() { ringEncodeRecord = prev })
			case "open":
				r.file.Close()
				r.file = nil
				dir := r.dir
				r.dir = filepath.Join(dir, "missing")
				defer func() { r.dir = dir }()
			case "write":
				if err := r.file.Close(); err != nil {
					t.Fatal(err)
				}
			}
			err := r.append(ringBufferRecord(strings.Repeat("x", ringBufferRetainBytes+1)))
			if err == nil || (failure == "encode" && !errors.Is(err, injected)) {
				t.Fatalf("append error = %v", err)
			}
			ringBufferReleased(t, r)
			if r.size != oldSize || r.sinceSnapshot != oldSince {
				t.Fatal("failed append changed accounting")
			}
			if failure != "open" && !bytes.Equal(ringBufferRead(t, r), before) {
				t.Fatal("failed append changed committed bytes")
			}
		})
	}
}

func TestRingBufferRotateErrors(t *testing.T) {
	for _, failure := range []string{"encode", "create", "write", "close", "rename", "reopen"} {
		t.Run(failure, func(t *testing.T) {
			r := ringBufferOpen(t, true)
			rec := ringBufferRecord(strings.Repeat("<>&", ringBufferRetainBytes))
			if err := r.append(rec); err != nil {
				t.Fatal(err)
			}
			st := emptyState()
			st.apply(rec)
			before := ringBufferRead(t, r)
			oldSeq, oldSize, oldSince, oldSnapshot := r.seq, r.size, r.sinceSnapshot, r.lastSnapshotBytes
			oldFile, dir := r.file, r.dir
			injected := errors.New("rotation failure")
			next := filepath.Join(dir, segmentName(oldSeq+1))
			prevEncode, prevWrite, prevClose, prevOpen := ringEncodeRecord, ringWriteSnapshot, ringCloseSnapshot, ringOpenAppend
			t.Cleanup(func() {
				ringEncodeRecord, ringWriteSnapshot, ringCloseSnapshot, ringOpenAppend = prevEncode, prevWrite, prevClose, prevOpen
			})
			switch failure {
			case "encode":
				r.buf.Grow(ringBufferRetainBytes + 1)
				ringEncodeRecord = func(*json.Encoder, any) error { return injected }
			case "create":
				r.dir = filepath.Join(dir, "missing")
			case "write":
				ringWriteSnapshot = func(f *os.File, b []byte) (int, error) {
					n, err := f.Write(b[:len(b)/2])
					if err != nil {
						return n, err
					}
					return n, injected
				}
			case "close":
				ringCloseSnapshot = func(f *os.File) error {
					if err := f.Close(); err != nil {
						return err
					}
					return injected
				}
			case "rename":
				if err := os.Mkdir(next, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(next, "block"), []byte("block"), 0o644); err != nil {
					t.Fatal(err)
				}
			case "reopen":
				ringOpenAppend = func(string) (*os.File, error) { return nil, injected }
			}
			err := r.rotate(&st)
			r.dir = dir
			if err == nil {
				t.Fatal("rotation unexpectedly succeeded")
			}
			if failure == "encode" || failure == "write" || failure == "close" || failure == "reopen" {
				if !errors.Is(err, injected) {
					t.Fatalf("lost injected error: %v", err)
				}
			}
			ringBufferReleased(t, r)
			if r.seq != oldSeq || r.size != oldSize || r.sinceSnapshot != oldSince || r.lastSnapshotBytes != oldSnapshot || r.file != oldFile {
				t.Fatal("failed rotation changed the active segment or counters")
			}
			if !bytes.Equal(ringBufferRead(t, r), before) {
				t.Fatal("failed rotation changed committed bytes")
			}
			temps, err := filepath.Glob(filepath.Join(dir, ".segment-*"))
			if err != nil || len(temps) != 0 {
				t.Fatalf("leftover temp files: %v, %v", temps, err)
			}
			if failure != "rename" {
				if _, err := os.Stat(next); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("failed rotation left a new segment: %v", err)
				}
			} else if err := os.RemoveAll(next); err != nil {
				t.Fatal(err)
			}
			// Disable the injected failure, then prove replay and future appends
			// still use the previously committed segment.
			ringEncodeRecord, ringWriteSnapshot, ringCloseSnapshot, ringOpenAppend = prevEncode, prevWrite, prevClose, prevOpen
			if err := r.append(ringBufferRecord("after")); err != nil {
				t.Fatal(err)
			}
			if err := r.close(); err != nil {
				t.Fatal(err)
			}
			var restored state
			if err := r.open(dir, true, 0, &restored); err != nil {
				t.Fatal(err)
			}
			if got := restored.Named["mail"].Queues["lead"]; len(got) != 2 || got[0].Content != rec.Named["mail"].Queues["lead"].Add[0].Content || got[1].Content != "after" {
				t.Fatal("failed rotation lost committed live state or later append")
			}
		})
	}
}

func TestRingBufferClose(t *testing.T) {
	for _, capacity := range []int{1024, ringBufferRetainBytes + 1} {
		for _, failedClose := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/%t", capacity, failedClose), func(t *testing.T) {
				r := ringBufferOpen(t, true)
				r.buf.Grow(capacity)
				if failedClose {
					if err := r.file.Close(); err != nil {
						t.Fatal(err)
					}
				}
				err := r.close()
				if failedClose != errors.Is(err, os.ErrClosed) || (!failedClose && err != nil) {
					t.Fatalf("close error = %v, failedClose=%t", err, failedClose)
				}
				ringBufferReleased(t, r)
				if r.file != nil || r.lock != nil {
					t.Fatal("close retained file or lock")
				}
				// Another lock holder can acquire immediately after either close.
				lock := flock.New(filepath.Join(r.dir, ringLockName))
				ok, err := lock.TryLock()
				if err != nil || !ok {
					t.Fatalf("close left lock held: %t, %v", ok, err)
				}
				if err := lock.Unlock(); err != nil {
					t.Fatal(err)
				}
				if err := r.close(); err != nil {
					t.Fatalf("repeated close: %v", err)
				}
				ringBufferReleased(t, r)
			})
		}
	}
}

func TestRingBufferCloseErrorPrecedence(t *testing.T) {
	for _, failedClose := range []bool{false, true} {
		t.Run(fmt.Sprint(failedClose), func(t *testing.T) {
			r := ringBufferOpen(t, true)
			r.buf.Grow(1024)
			if failedClose {
				if err := r.file.Close(); err != nil {
					t.Fatal(err)
				}
			}
			injected := errors.New("unlock failure")
			prev := ringUnlock
			ringUnlock = func(lock *flock.Flock) error {
				if err := prev(lock); err != nil {
					return err
				}
				return injected
			}
			t.Cleanup(func() { ringUnlock = prev })
			err := r.close()
			if failedClose {
				if !errors.Is(err, os.ErrClosed) || errors.Is(err, injected) {
					t.Fatalf("file close error must precede unlock error: %v", err)
				}
			} else if !errors.Is(err, injected) {
				t.Fatalf("missing unlock error: %v", err)
			}
			ringBufferReleased(t, r)
			if r.file != nil || r.lock != nil {
				t.Fatal("error close retained resources")
			}
			if err := r.close(); err != nil {
				t.Fatalf("repeated error close: %v", err)
			}
		})
	}
}

func TestRingBufferStoreRollback(t *testing.T) {
	f := newMemFixture(t)
	p := f.open()
	f.send("lead", "committed")
	if err := p.in.ring.file.Close(); err != nil {
		t.Fatal(err)
	}
	err := f.paths.Store().WithLock(f.named, func(s *StoreFile) error {
		s.Queues = AppendQueue(s.Queues, "lead", Envelope{Content: strings.Repeat("x", ringBufferRetainBytes+1)})
		return nil
	})
	if err == nil {
		t.Fatal("broken append accepted a transaction")
	}
	ringBufferReleased(t, &p.in.ring)
	if got := contents(f.queue("lead")); got != "committed" {
		t.Fatalf("failed append installed staged mail: %q", got)
	}
	f.kill(p)
	f.open()
	if got := contents(f.queue("lead")); got != "committed" {
		t.Fatalf("failed append changed replay: %q", got)
	}
}

func TestRingBufferStoreRotationFailure(t *testing.T) {
	f := newMemFixture(t)
	p := f.open()
	prevBytes, prevOpen := segmentBytes, ringOpenAppend
	segmentBytes = 1
	ringOpenAppend = func(string) (*os.File, error) { return nil, errors.New("reopen failure") }
	t.Cleanup(func() { segmentBytes, ringOpenAppend = prevBytes, prevOpen })
	warnings := captureRingWarnings(t)
	body := strings.Repeat("x", ringBufferRetainBytes+1)
	f.send("lead", body)
	ringBufferReleased(t, &p.in.ring)
	if len(warnings()) != 1 || contents(f.queue("lead")) != body {
		t.Fatal("failed rotation did not retain successful transaction")
	}
	segmentBytes, ringOpenAppend = prevBytes, prevOpen
	f.kill(p)
	f.open()
	if got := contents(f.queue("lead")); got != body {
		t.Fatal("failed rotation lost committed mail on reopen")
	}
}

func TestRingBufferConcurrentStoreClose(t *testing.T) {
	f := newMemFixture(t)
	p := f.open()
	store := f.paths.Store()
	start := make(chan struct{})
	done := make(chan struct{})
	errs := make(chan error, 3)
	var workers sync.WaitGroup
	workers.Add(3)
	go func() {
		defer workers.Done()
		<-start
		for i := 0; i < 8; i++ {
			if err := store.WithLock(f.named, func(s *StoreFile) error {
				s.Queues = AppendQueue(s.Queues, "lead", Envelope{Content: strings.Repeat("x", ringBufferRetainBytes+1)})
				return nil
			}); err != nil {
				errs <- err
				return
			}
		}
	}()
	go func() {
		defer workers.Done()
		<-start
		for i := 0; i < 8; i++ {
			if err := store.with(func(in *instance) error { return in.ring.rotate(&in.st) }); err != nil {
				errs <- err
				return
			}
		}
	}()
	go func() {
		defer workers.Done()
		<-start
		errs <- p.Close()
	}()
	go func() { workers.Wait(); close(done) }()
	t.Cleanup(workers.Wait)
	close(start)
	// Join before fixture cleanup, including when a later assertion fails.
	wstestutil.WaitSignal(t, "append, rotate, and close workers joined", done)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	p.in.mu.Lock()
	closed, capacity := p.in.closed, p.in.ring.buf.Cap()
	p.in.mu.Unlock()
	if !closed || capacity != 0 {
		t.Fatalf("closed instance retains buffer: closed=%t cap=%d", closed, capacity)
	}
	if got := f.queue("lead"); len(got) != 8 {
		t.Fatalf("concurrent close lost committed mail: got %d", len(got))
	}
}
