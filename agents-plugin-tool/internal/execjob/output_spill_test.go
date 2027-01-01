package execjob

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type spillGateStore struct {
	ColdOutputStore
	entered chan struct{}
	gate    chan struct{}
	once    sync.Once
	fail    bool
	puts    atomic.Int64
}

func (s *spillGateStore) PutChunks(chunks []ColdChunk) error {
	s.puts.Add(1)
	s.once.Do(func() { close(s.entered) })
	<-s.gate
	if s.fail {
		return errors.New("injected put failure")
	}
	return s.ColdOutputStore.PutChunks(chunks)
}
func spillRings(t *testing.T, store ColdOutputStore, opts RingOptions) *OutputRings {
	t.Helper()
	opts.Cold = store
	if opts.ChunkBytes == 0 {
		opts.ChunkBytes = 4
	}
	if opts.HeadChunks == 0 {
		opts.HeadChunks = 1
	}
	if opts.TailChunks == 0 {
		opts.TailChunks = 2
	}
	if opts.IdleTTL == 0 {
		opts.IdleTTL = -1
	}
	r := NewOutputRings(opts)
	t.Cleanup(r.CloseCold)
	return r
}
func TestOutputRingsColdReloadAndRoll(t *testing.T) {
	s, _, _ := coldFixture(t)
	r := spillRings(t, s, RingOptions{RAMBytes: 1})
	j := r.NewJob("job")
	r.Append(j, StreamStdout, []byte("HEAD111122223333tail"))
	r.Flush()
	metas, err := s.ChunkMetas("job")
	coldCheck(t, err)
	if len(metas) != 3 || metas[0].Start != 0 || metas[1].Start != 12 || metas[2].Start != 16 {
		t.Fatalf("retained keys: %+v", metas)
	}
	r.mu.Lock()
	if j.head[0] == nil || len(j.head[0].records) != 0 || j.head[0].cold != coldCommitted {
		r.mu.Unlock()
		t.Fatal("capacity lost descriptor")
	}
	r.mu.Unlock()
	if got := j.Read(StreamCombined, 0, 100); string(got.Data) != "HEAD" || got.End != 4 {
		t.Fatalf("head reload: %+v", got)
	}
	if got := j.Read(StreamCombined, 4, 100); string(got.Data) != "3333tail" || got.Start != 12 || !got.Below {
		t.Fatalf("tail reload: %+v", got)
	}
	if got := j.TailResident(StreamCombined, 100); len(got.Data) != 0 {
		t.Fatal("resident read loaded cold data")
	}
	// A larger budget lets a reloaded chunk become hot.
	r.mu.Lock()
	r.opts.RAMBytes = 100
	r.mu.Unlock()
	j.Read(StreamCombined, 0, 1)
	r.mu.Lock()
	if len(j.head[0].records) == 0 || r.front.chunk != j.head[0] {
		r.mu.Unlock()
		t.Fatal("read did not promote")
	}
	r.mu.Unlock()
}
func TestOutputSpillExemptionsAndBarrier(t *testing.T) {
	s, _, _ := coldFixture(t)
	g := &spillGateStore{ColdOutputStore: s, entered: make(chan struct{}), gate: make(chan struct{})}
	var release sync.Once
	// Registered after ring cleanup so a failed assertion releases the writer first.
	r := spillRings(t, g, RingOptions{RAMBytes: 1, QueueBytes: 1})
	t.Cleanup(func() { release.Do(func() { close(g.gate) }) })
	j := r.NewJob("job")
	r.Append(j, StreamStdout, []byte("HEADx"))
	wstestutil.WaitSignal(t, "put entered", g.entered)
	r.mu.Lock()
	if j.head[0].residentBytes != 4 || j.open.residentBytes != 1 || r.back != nil {
		r.mu.Unlock()
		t.Fatal("open/queued payload evicted")
	}
	r.mu.Unlock()
	// State above proves the writer is in flight and the queue is above its
	// watermark; wait and barrier cannot complete until that put is released.
	done, flushed := make(chan struct{}), make(chan struct{})
	go func() { r.WaitSpillRoom(); close(done) }()
	go func() { r.Flush(); close(flushed) }()
	r.writer.mu.Lock()
	if r.writer.bytes <= r.writer.limit {
		r.writer.mu.Unlock()
		t.Fatal("gate did not hold queue above watermark")
	}
	r.writer.mu.Unlock()
	release.Do(func() { close(g.gate) })
	wstestutil.WaitSignal(t, "spill room", done)
	wstestutil.WaitSignal(t, "flush", flushed)
	r.mu.Lock()
	if j.open.residentBytes != 1 || j.head[0].residentBytes != 0 {
		r.mu.Unlock()
		t.Fatal("committed seal not evictable or open lost")
	}
	r.mu.Unlock()
}
func TestOutputSpillDegraded(t *testing.T) {
	s, _, _ := coldFixture(t)
	g := &spillGateStore{ColdOutputStore: s, entered: make(chan struct{}), gate: make(chan struct{}), fail: true}
	close(g.gate)
	var logs atomic.Int64
	r := spillRings(t, g, RingOptions{RAMBytes: 2, Logf: func(string, ...any) { logs.Add(1) }})
	j := r.NewJob("job")
	r.Append(j, StreamStdout, []byte("HEADx"))
	r.Flush()
	if logs.Load() != 1 || g.puts.Load() != 1 {
		t.Fatalf("logs=%d puts=%d", logs.Load(), g.puts.Load())
	}
	if got := j.TailResident(StreamCombined, 10); string(got.Data) != "x" {
		t.Fatalf("RAM fallback %+v", got)
	}
	r.Append(j, StreamStdout, []byte("yz"))
	r.Seal(j)
	r.Flush()
	r.WaitSpillRoom()
	if r.Used() > 2 || logs.Load() != 1 || g.puts.Load() != 1 {
		t.Fatal("degraded exemption or repeated writes")
	}
}
func TestOutputRingsColdResumeReplay(t *testing.T) {
	s, _, _ := coldFixture(t)
	r := spillRings(t, s, RingOptions{RAMBytes: -1})
	j := r.NewJob("job")
	r.Append(j, StreamStdout, []byte("a\nb\nc\n"))
	r.CloseCold()
	metas, err := s.ChunkMetas("job")
	coldCheck(t, err)
	last, ok, err := s.LoadChunk(ChunkKey{"job", 4})
	coldCheck(t, err)
	if !ok {
		t.Fatal("open partial not saved")
	}
	r2 := spillRings(t, s, RingOptions{RAMBytes: -1})
	k := r2.ResumeJob("job", [3]int64{}, metas, &last)
	r2.AppendAt(k, StreamStdout, []byte("a\nb\nc\nd\n"), 0, 0)
	r2.AppendAt(k, StreamStdout, []byte("a\nb\nc\nd\n"), 0, 0)
	r2.Seal(k)
	r2.Flush()
	if got := k.Read(StreamStdout, 0, 100); string(got.Data) != "a\nb\nc\nd\n" || got.Written != 8 {
		t.Fatalf("replay duplicated %+v", got)
	}
	m, err := s.ChunkMetas("job")
	coldCheck(t, err)
	if m[1].LineStart[0] != 2 || m[1].LineCount[0] != 2 {
		t.Fatalf("line continuity %+v", m)
	}
	r2.Append(k, StreamStdout, []byte("e\nf\ng\nh\ni\nj\n"))
	r2.Seal(k)
	r2.Flush()
	m, err = s.ChunkMetas("job")
	coldCheck(t, err)
	if len(m) != 3 || m[1].Start != 12 || m[2].Start != 16 {
		t.Fatalf("restart roll keys %+v", m)
	}
}
func TestOutputRingsColdLazyHydrationTTL(t *testing.T) {
	s, _, _ := coldFixture(t)
	now := time.Unix(100, 0)
	r := spillRings(t, s, RingOptions{RAMBytes: -1, IdleTTL: time.Hour, Now: func() time.Time { return now }})
	j := r.NewJob("job")
	r.Append(j, StreamStdout, []byte("HEADtail"))
	r.Seal(j)
	r.Flush()
	r.CloseCold()
	var calls int
	r2 := spillRings(t, s, RingOptions{RAMBytes: -1, IdleTTL: time.Hour, Now: func() time.Time { return now }, Hydrate: func(id string) (ColdHydration, error) {
		calls++
		metas, err := s.ChunkMetas(id)
		return ColdHydration{Metas: metas}, err
	}})
	k := r2.NewRestoredJob("job", [3]int64{8, 8, 0})
	if k.head != nil || k.roll != nil || k.previewChunk != nil || r2.Used() != 0 || calls != 0 {
		t.Fatal("eager startup buffers")
	}
	k.TailResident(StreamCombined, 100)
	if calls != 0 {
		t.Fatal("resident path hydrated")
	}
	if got := k.Tail(StreamCombined, 100); string(got.Data) != "HEADtail" || calls != 1 {
		t.Fatalf("hydrate %+v calls=%d", got, calls)
	}
	now = now.Add(2 * time.Hour)
	r2.Sweep()
	if k.hydrated || k.head != nil || r2.Used() != 0 {
		t.Fatal("TTL did not dehydrate")
	}
	if got := k.Read(StreamCombined, 0, 100); string(got.Data) != "HEADtail" || calls != 2 {
		t.Fatalf("rehydrate %+v", got)
	}
}
func TestOutputSpillReuseAndGC(t *testing.T) {
	s, _, _ := coldFixture(t)
	r := spillRings(t, s, RingOptions{RAMBytes: -1})
	old := r.NewJob("job")
	r.Append(old, StreamStdout, []byte("HEADold!"))
	r.Seal(old)
	r.Flush()
	fresh := r.NewJob("job")
	r.Append(fresh, StreamStdout, []byte("new!"))
	r.Seal(fresh)
	r.Flush()
	metas, err := s.ChunkMetas("job")
	coldCheck(t, err)
	if len(metas) != 1 {
		t.Fatalf("stale keys survived reuse %+v", metas)
	}
	c, ok, err := s.LoadChunk(ChunkKey{"job", 0})
	coldCheck(t, err)
	if !ok || string(c.Records[0].Data) != "new!" {
		t.Fatal("FIFO delete removed fresh put")
	}
	r.mu.Lock()
	r.evictChunkLocked(fresh.head[0])
	r.mu.Unlock()
	r.ScheduleGC(ColdGCPolicy{Live: map[string]struct{}{}})
	r.Flush()
	if got := fresh.Read(StreamCombined, 0, 100); len(got.Data) != 0 {
		t.Fatalf("GC resurrected %+v", got)
	}
	result, err := r.GCNow(ColdGCPolicy{Live: map[string]struct{}{}})
	coldCheck(t, err)
	if result.Footprint < 0 {
		t.Fatal(fmt.Sprint(result))
	}
}

func TestColdInventoryStalePuts(t *testing.T) {
	for _, detached := range []bool{false, true} {
		t.Run(fmt.Sprintf("detached=%t", detached), func(t *testing.T) {
			s, _, _ := coldFixture(t)
			gate := &spillGateStore{ColdOutputStore: s, entered: make(chan struct{}), gate: make(chan struct{})}
			r := spillRings(t, gate, RingOptions{ChunkBytes: 8, RAMBytes: -1})
			var once sync.Once
			release := func() { once.Do(func() { close(gate.gate) }) }
			t.Cleanup(release)
			j := r.NewJob("job")
			r.Append(j, StreamStdout, []byte("ab"))
			r.Seal(j)
			wstestutil.WaitSignal(t, "first snapshot in flight", gate.entered)
			coldInventoryCheck(t, s, 0)
			r.mu.Lock()
			first := j.open
			r.mu.Unlock()
			if detached {
				r.Release(j)
			} else {
				r.Append(j, StreamStdout, []byte("cd"))
				r.Seal(j)
			}
			r.mu.Lock()
			// The pending put's completion must take a stale-generation branch.
			stale := first.detached || first.putGeneration == 2
			r.mu.Unlock()
			if !stale {
				t.Fatal("first snapshot remained current")
			}
			release()
			r.Flush()
			wantRetained, wantCommitted := int64(4), int64(6)
			if detached {
				wantRetained, wantCommitted = 0, 2
			}
			coldInventoryCheck(t, s, wantRetained)
			r.mu.Lock()
			committed := r.committedBytes
			r.mu.Unlock()
			if committed != wantCommitted {
				t.Fatalf("cumulative successful puts=%d, want %d", committed, wantCommitted)
			}
			r.DeleteCold("job")
			r.Flush()
			coldInventoryCheck(t, s, 0)
			r.mu.Lock()
			committed = r.committedBytes
			r.mu.Unlock()
			if committed != wantCommitted {
				t.Fatalf("cold deletion changed cumulative puts to %d", committed)
			}
		})
	}
}
