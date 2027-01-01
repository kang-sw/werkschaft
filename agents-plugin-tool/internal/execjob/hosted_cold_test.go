package execjob

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type countedHostedStore struct {
	*SQLiteHostedStore
	tails atomic.Int64
}

func (s *countedHostedStore) LoadTails(id string) ([3][]byte, error) {
	s.tails.Add(1)
	return s.SQLiteHostedStore.LoadTails(id)
}

type countedHostedCold struct {
	ColdOutputStore
	loads atomic.Int64
}

func (s *countedHostedCold) LoadChunk(k ChunkKey) (ColdChunk, bool, error) {
	s.loads.Add(1)
	return s.ColdOutputStore.LoadChunk(k)
}

func TestHostedColdLazyStartupAndPreservedPreviews(t *testing.T) {
	store := &countedHostedStore{SQLiteHostedStore: hostedStoreTestOpen(t, filepath.Join(t.TempDir(), "jobs.db"))}
	cold, now, _ := coldFixture(t)
	counted := &countedHostedCold{ColdOutputStore: cold}
	const n = 2000
	for i := 0; i < n; i++ {
		row := hostedStoreFullRow()
		row.ID = fmt.Sprintf("job-%04d", i)
		row.StartedAt, row.EndedAt = now.UnixMilli(), now.UnixMilli()
		row.Written = [3]int64{8, 4, 4}
		if i == 0 {
			row.Written = [3]int64{12, 12, 0}
			row.Tails = [3][]byte{[]byte("cold payload"), []byte("cold payload"), nil}
		}
		coldCheck(t, store.Put(row))
	}
	// A real output chunk plus an orphan left by an old metadata-only daemon.
	r := NewOutputRings(RingOptions{Cold: cold})
	for _, id := range []string{"job-0000", "orphan"} {
		out := r.NewJob(id)
		r.Append(out, StreamStdout, []byte("cold payload"))
		r.Seal(out)
	}
	r.CloseCold()
	h, err := NewHosted(HostedOptions{Store: store, ColdStore: counted, Holders: newFakeExecHolders(), Sessions: newFakeExecSessions(), Now: func() time.Time { return *now }})
	coldCheck(t, err)
	defer h.Close()
	if store.tails.Load() != 0 || counted.loads.Load() != 0 {
		t.Fatal("startup read output payload")
	}
	for _, j := range h.jobs {
		if j.out.hydrated || j.out.head != nil || j.out.roll != nil {
			t.Fatal("startup allocated output")
		}
		for _, tail := range j.row.Tails {
			if len(tail) != 0 {
				t.Fatal("startup loaded preview")
			}
		}
	}
	metas, err := cold.ChunkMetas("orphan")
	coldCheck(t, err)
	if len(metas) != 0 {
		t.Fatal("startup left orphan")
	}
	j := h.jobs["job-0001"]
	h.mu.Lock()
	row, rev := h.snapLocked(j)
	h.mu.Unlock()
	row.Notice = NoticeSuppressed
	coldCheck(t, h.save(j, row, rev))
	if store.tails.Load() != 0 {
		t.Fatal("metadata retry hydrated previews")
	}
	tails, err := store.SQLiteHostedStore.LoadTails(j.row.ID)
	coldCheck(t, err)
	if !reflect.DeepEqual(tails, hostedStoreFullRow().Tails) {
		t.Fatalf("previews changed: %q", tails)
	}
	got := h.jobs["job-0000"].out.Tail(StreamCombined, 100)
	if string(got.Data) != "cold payload" || store.tails.Load() != 1 || counted.loads.Load() != 1 {
		t.Fatalf("lazy read=%q tails=%d loads=%d", got.Data, store.tails.Load(), counted.loads.Load())
	}
	// A missing metadata row must never be inserted by PutMeta.
	row.ID = "missing"
	if err := store.PutMeta(row); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("PutMeta missing: %v", err)
	}
}

func TestHostedColdResumeAndFreshID(t *testing.T) {
	cold, now, _ := coldFixture(t)
	r := NewOutputRings(RingOptions{Cold: cold})
	out := r.NewJob("running")
	r.Append(out, StreamStdout, []byte("prefix"))
	r.CloseCold()
	store := newMemHostedStore()
	row := hostedStoreRunningRow("running", now.UnixMilli())
	coldCheck(t, store.Put(row))
	h, err := NewHosted(HostedOptions{Store: store, ColdStore: cold, Holders: newFakeExecHolders(), Sessions: newFakeExecSessions(), Now: func() time.Time { return *now }})
	coldCheck(t, err)
	defer h.Close()
	offset, combined := int64(3), int64(3)
	h.HolderEvent(row.HolderID, wsholder.Event{Event: "output", Seq: 1, Data: []byte("fix plus"), Offset: &offset, CombinedOffset: &combined})
	h.rings.Seal(h.jobs[row.ID].out)
	h.rings.Flush()
	if got := h.jobs[row.ID].out.Tail(StreamCombined, 100); string(got.Data) != "prefix plus" {
		t.Fatalf("resume: %q", got.Data)
	}
	fresh := h.rings.NewJob("running")
	h.rings.Append(fresh, StreamStdout, []byte("new"))
	h.rings.Seal(fresh)
	h.rings.Flush()
	metas, err := cold.ChunkMetas("running")
	coldCheck(t, err)
	if len(metas) != 1 {
		t.Fatalf("fresh metas: %v", metas)
	}
	chunk, ok, err := cold.LoadChunk(metas[0].ChunkKey)
	coldCheck(t, err)
	if !ok || string(chunk.Records[0].Data) != "new" {
		t.Fatal("fresh ID exposed stale payload")
	}
}

func TestHostedColdFlushBeforeTerminalStore(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint(fail), func(t *testing.T) {
			cold, now, _ := coldFixture(t)
			gate := &spillGateStore{ColdOutputStore: cold, entered: make(chan struct{}), gate: make(chan struct{}), fail: fail}
			var release sync.Once
			unblock := func() { release.Do(func() { close(gate.gate) }) }
			defer unblock()
			store := newMemHostedStore()
			row := hostedStoreRunningRow("running", now.UnixMilli())
			coldCheck(t, store.Put(row))
			var saves atomic.Int64
			store.beforePut = func(r HostedJobRow) {
				if r.Terminal() {
					saves.Add(1)
					if gate.puts.Load() != 1 {
						t.Error("terminal save preceded cold put")
					}
					select {
					case <-gate.gate:
					default:
						t.Error("terminal save preceded cold commit")
					}
				}
			}
			h, err := NewHosted(HostedOptions{Store: store, ColdStore: gate, Holders: newFakeExecHolders(), Sessions: newFakeExecSessions(), Now: func() time.Time { return *now }})
			coldCheck(t, err)
			defer func() { unblock(); h.Close() }()
			h.HolderEvent(row.HolderID, wsholder.Event{Event: "output", Data: []byte("tail")})
			code := 0
			done := make(chan struct{})
			go func() {
				defer close(done)
				err := h.HolderGoneDurable(wsholder.Descriptor{ID: row.HolderID, Session: []byte(`{"kind":"exec","exec_id":"running"}`)}, wsholder.Exit{ExitCode: &code})
				if err != nil {
					t.Error(err)
				}
			}()
			wstestutil.WaitSignal(t, "cold put entered", gate.entered)
			if saves.Load() != 0 {
				t.Fatal("terminal store passed blocked cold writer")
			}
			unblock()
			wstestutil.WaitSignal(t, "durable ack", done)
			stored, _ := store.row(row.ID)
			if string(stored.Tails[0]) != "tail" {
				t.Fatalf("terminal preview=%q", stored.Tails[0])
			}
		})
	}
}

func TestHostedColdIdleSchedulerAndGCThreshold(t *testing.T) {
	cold, _, _ := coldFixture(t)
	clock := &atomic.Int64{}
	clock.Store(time.Now().UnixMilli())
	timers := &deadlineTimers{}
	h, err := NewHosted(HostedOptions{Store: newMemHostedStore(), ColdStore: cold, Holders: newFakeExecHolders(), Sessions: newFakeExecSessions(), Now: func() time.Time { return time.UnixMilli(clock.Load()) }, DeadlineAfter: timers.after, Ring: RingOptions{IdleTTL: time.Hour}})
	coldCheck(t, err)
	defer h.Close()
	if got := timers.call(t, 0).d; got != time.Hour/4 {
		t.Fatalf("sweep interval=%s", got)
	}
	out := h.rings.NewJob("fresh")
	h.rings.Append(out, StreamStdout, []byte("payload"))
	h.rings.Seal(out)
	h.rings.Flush()
	coldInventoryCheck(t, cold, int64(len("payload")))
	clock.Add(int64((2 * time.Hour) / time.Millisecond))
	timers.fire(t, 0)
	wstestutil.Wait(t, "idle sweep rearmed", func() (bool, string) { return timers.count() == 2, fmt.Sprint(timers.count()) })
	if h.rings.Used() != 0 {
		t.Fatal("idle output remains resident")
	}
	// The untracked ring job is collected, but its successful put still counts
	// toward the cumulative GC-growth trigger.
	h.rings.Flush()
	coldInventoryCheck(t, cold, 0)
	h.mu.Lock()
	before := h.lastColdGC
	beforeBytes := h.lastColdGCBytes
	h.mu.Unlock()
	if beforeBytes != int64(len("payload")) {
		t.Fatalf("GC baseline successful puts=%d", beforeBytes)
	}
	h.scheduleColdGC()
	h.mu.Lock()
	if h.lastColdGC != before {
		t.Error("GC ran again without time/byte threshold")
	}
	h.mu.Unlock()
	h.rings.mu.Lock()
	h.rings.committedBytes += 64 << 20
	h.rings.mu.Unlock()
	h.scheduleColdGC()
	h.mu.Lock()
	if h.lastColdGCBytes != beforeBytes+(64<<20) {
		t.Error("committed-byte GC threshold ignored")
	}
	h.mu.Unlock()
	coldCheck(t, h.Close())
	if !timers.call(t, 1).canceled {
		t.Fatal("Close did not cancel sweep")
	}
	// Even a cancellation that loses the callback race cannot rearm after Close.
	timers.fire(t, 1)
	if timers.count() != 2 {
		t.Fatal("sweep rearmed after Close")
	}
}

func TestHostedColdPreviewFallbackWithoutColdStore(t *testing.T) {
	store := hostedStoreTestOpen(t, filepath.Join(t.TempDir(), "jobs.db"))
	row := hostedStoreFullRow()
	coldCheck(t, store.Put(row))
	h, err := NewHosted(HostedOptions{Store: store, Holders: newFakeExecHolders(), Sessions: newFakeExecSessions()})
	coldCheck(t, err)
	defer h.Close()
	view, err := h.Get(row.Owner, row.ID)
	coldCheck(t, err)
	if !reflect.DeepEqual(view.Tails, row.Tails) {
		t.Fatalf("preview-only view=%q", view.Tails)
	}
}

func TestHostedStoreLazyMetadataRoundTrip(t *testing.T) {
	store := hostedStoreTestOpen(t, filepath.Join(t.TempDir(), "jobs.db"))
	row := hostedStoreFullRow()
	coldCheck(t, store.Put(row))
	rows, err := store.LoadMeta()
	coldCheck(t, err)
	want := row
	want.Tails = [3][]byte{}
	if len(rows) != 1 || !reflect.DeepEqual(rows[0], want) {
		t.Fatalf("metadata=%+v", rows)
	}
	want.Owner = "new-owner"
	want.Gen++
	want.Notice = NoticeSuppressed
	want.Tails = [3][]byte{[]byte("must not replace")}
	coldCheck(t, store.PutMeta(want))
	rows, err = store.Load()
	coldCheck(t, err)
	want.Tails = row.Tails
	if len(rows) != 1 || !reflect.DeepEqual(rows[0], want) {
		t.Fatal("PutMeta changed previews or lost metadata")
	}
	coldCheck(t, store.Close())
	if _, err = store.LoadMeta(); !errors.Is(err, ErrHostedStoreClosed) {
		t.Fatal(err)
	}
	if _, err = store.LoadTails(row.ID); !errors.Is(err, ErrHostedStoreClosed) {
		t.Fatal(err)
	}
	if err = store.PutMeta(row); !errors.Is(err, ErrHostedStoreClosed) {
		t.Fatal(err)
	}
}
