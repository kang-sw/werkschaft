package execjob

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestOutputRingsColdLateNonresident(t *testing.T) {
	s, _, _ := coldFixture(t)
	var logs atomic.Int64
	r := spillRings(t, s, RingOptions{ChunkBytes: 8, RAMBytes: 1, Logf: func(string, ...any) { logs.Add(1) }})
	j := r.NewJob("job")
	r.Append(j, StreamStdout, []byte("ab"))
	r.Seal(j)
	r.Flush()
	// Capacity dehydrates the terminal job as well as its payload. A late
	// suffix must still leave the old, complete-prefix cold chunk untouched.
	r.Append(j, StreamStdout, []byte("cd"))
	r.Append(j, StreamStdout, []byte("efghTAIL"))
	r.Seal(j)
	r.Flush()
	c, ok, err := s.LoadChunk(ChunkKey{"job", 0})
	coldCheck(t, err)
	if !ok || string(c.Records[0].Data) != "ab" || logs.Load() != 1 {
		t.Fatalf("late overwrite: %+v logs=%d", c, logs.Load())
	}
	if got := j.Read(StreamCombined, 8, 100); string(got.Data) != "TAIL" || got.Written != 12 {
		t.Fatalf("next slot %+v", got)
	}
}
func TestOutputSpillGenerationAndDetached(t *testing.T) {
	s, _, _ := coldFixture(t)
	g := &spillGateStore{ColdOutputStore: s, entered: make(chan struct{}), gate: make(chan struct{})}
	r := spillRings(t, g, RingOptions{ChunkBytes: 8, RAMBytes: -1})
	var release sync.Once
	t.Cleanup(func() { release.Do(func() { close(g.gate) }) })
	j := r.NewJob("job")
	r.Append(j, StreamStdout, []byte("ab"))
	r.Seal(j)
	wstestutil.WaitSignal(t, "first snapshot in flight", g.entered)
	r.Append(j, StreamStdout, []byte("cd"))
	r.Seal(j)
	r.mu.Lock()
	c := j.open
	if c.putGeneration != 2 || c.cold != coldQueued {
		r.mu.Unlock()
		t.Fatal("second generation missing")
	}
	r.mu.Unlock()
	release.Do(func() { close(g.gate) })
	r.Flush()
	stored, ok, err := s.LoadChunk(ChunkKey{"job", 0})
	coldCheck(t, err)
	if !ok || string(stored.Records[0].Data) != "abcd" {
		t.Fatalf("superset overwritten %+v", stored)
	}
	r.Release(j)
	r.Flush()
	if !c.detached {
		t.Fatal("release left descriptor attached")
	}
	metas, err := s.ChunkMetas("job")
	coldCheck(t, err)
	if len(metas) != 0 {
		t.Fatal("put survived FIFO release deletes")
	}
}

type coldReadFault struct {
	ColdOutputStore
	fail atomic.Bool
}

func (s *coldReadFault) LoadChunk(k ChunkKey) (ColdChunk, bool, error) {
	if s.fail.Load() {
		return ColdChunk{}, false, errors.New("injected read failure")
	}
	return s.ColdOutputStore.LoadChunk(k)
}
func TestOutputRingsColdReadFailureAndPreviews(t *testing.T) {
	s, _, _ := coldFixture(t)
	source := spillRings(t, s, RingOptions{RAMBytes: -1})
	j := source.NewJob("job")
	source.Append(j, StreamStdout, []byte("HEADtail"))
	source.Seal(j)
	source.Flush()
	source.CloseCold()
	fault := &coldReadFault{ColdOutputStore: s}
	fault.fail.Store(true)
	r := spillRings(t, fault, RingOptions{RAMBytes: -1, Hydrate: func(id string) (ColdHydration, error) {
		metas, err := s.ChunkMetas(id)
		return ColdHydration{Metas: metas, Previews: [3][]byte{[]byte("tail"), []byte("tail"), nil}}, err
	}})
	k := r.NewRestoredJob("job", [3]int64{8, 8, 0})
	got := k.Read(StreamStdout, 0, 100)
	if string(got.Data) != "tail" || got.Start != 4 {
		t.Fatalf("preview fallback %+v", got)
	}
	if r.degraded {
		t.Fatal("read error degraded writer")
	}
	fault.fail.Store(false)
	if got := k.Read(StreamStdout, 0, 100); string(got.Data) != "HEADtail" {
		t.Fatalf("transient load hole became permanent %+v", got)
	}
}
func TestOutputRingsColdHydrationTrimsExtras(t *testing.T) {
	s, _, _ := coldFixture(t)
	source := spillRings(t, s, RingOptions{RAMBytes: -1, TailChunks: 8})
	j := source.NewJob("job")
	source.Append(j, StreamStdout, []byte("HEAD1111222233334444"))
	source.Seal(j)
	source.Flush()
	source.CloseCold()
	metas, err := s.ChunkMetas("job")
	coldCheck(t, err)
	r := spillRings(t, s, RingOptions{RAMBytes: -1, Hydrate: func(string) (ColdHydration, error) {
		return ColdHydration{Metas: metas}, errors.New("preview may still be usable")
	}})
	k := r.NewRestoredJob("job", [3]int64{20, 20, 0})
	if got := k.Read(StreamCombined, 4, 100); string(got.Data) != "33334444" || got.Start != 12 {
		t.Fatalf("lazy trim %+v", got)
	}
	r2 := spillRings(t, s, RingOptions{RAMBytes: -1})
	r2.ResumeJob("job", [3]int64{20, 20, 0}, metas, nil)
	r2.Flush()
	kept, err := s.ChunkMetas("job")
	coldCheck(t, err)
	if len(kept) != 3 || kept[1].Start != 12 {
		t.Fatalf("resume did not delete extras %+v", kept)
	}
}
func TestOutputRingsColdGCResidentAndPointHole(t *testing.T) {
	s, _, _ := coldFixture(t)
	r := spillRings(t, s, RingOptions{RAMBytes: -1})
	j := r.NewJob("job")
	r.Append(j, StreamStdout, []byte("HEADtail"))
	r.Seal(j)
	r.Flush()
	r.mu.Lock()
	r.applyGCLocked(ColdGCResult{DroppedChunks: []ChunkKey{{"job", 4}}})
	r.mu.Unlock()
	if got := j.Read(StreamCombined, 4, 100); len(got.Data) != 0 {
		t.Fatalf("point drop retained data %+v", got)
	}
	// Whole-job GC keeps already-resident bytes until their ordinary LRU expiry.
	r.mu.Lock()
	r.applyGCLocked(ColdGCResult{DroppedJobs: []string{"job"}})
	r.mu.Unlock()
	if got := j.Read(StreamCombined, 0, 100); string(got.Data) != "HEAD" {
		t.Fatalf("resident GC %+v", got)
	}
	r.mu.Lock()
	r.evictChunkLocked(j.head[0])
	r.mu.Unlock()
	if got := j.Read(StreamCombined, 0, 100); len(got.Data) != 0 {
		t.Fatal("GC descriptor reloaded deleted data")
	}
}
func TestOutputRingsColdConcurrentReadersAppend(t *testing.T) {
	s, _, _ := coldFixture(t)
	r := spillRings(t, s, RingOptions{RAMBytes: 8})
	j := r.NewJob("job")
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			r.Append(j, StreamStdout, []byte("x\n"))
			r.WaitSpillRoom()
		}
		r.Seal(j)
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			j.Read(StreamCombined, 0, 8)
			j.Tail(StreamCombined, 8)
			j.TailResident(StreamCombined, 8)
		}
	}()
	wg.Wait()
	r.Flush()
	if j.Written(StreamCombined) != 200 {
		t.Fatal("concurrent append lost bytes")
	}
}

// The cond predicate is checked under its own mutex. This exercises the
// degraded wake-up independently of store timing and without polling a clock.
func TestOutputSpillRoomDegradationWake(t *testing.T) {
	s, _, _ := coldFixture(t)
	g := &spillGateStore{ColdOutputStore: s, entered: make(chan struct{}), gate: make(chan struct{}), fail: true}
	r := spillRings(t, g, RingOptions{RAMBytes: 1, QueueBytes: 1})
	var release sync.Once
	t.Cleanup(func() { release.Do(func() { close(g.gate) }) })
	j := r.NewJob("job")
	r.Append(j, StreamStdout, []byte("HEAD"))
	wstestutil.WaitSignal(t, "blocked put", g.entered)
	done := make(chan struct{})
	go func() { r.WaitSpillRoom(); close(done) }()
	release.Do(func() { close(g.gate) })
	wstestutil.WaitSignal(t, "degradation releases room", done)
	r.Flush()
	r.mu.Lock()
	degraded := r.degraded
	r.mu.Unlock()
	if !degraded {
		t.Fatal("failed store stayed healthy")
	}
}
func TestOutputRingsColdResumeMissingPartial(t *testing.T) {
	s, _, _ := coldFixture(t)
	r := spillRings(t, s, RingOptions{ChunkBytes: 8, RAMBytes: -1})
	j := r.NewJob("job")
	r.Append(j, StreamStdout, []byte("prefix"))
	r.CloseCold()
	metas, err := s.ChunkMetas("job")
	coldCheck(t, err)
	r2 := spillRings(t, s, RingOptions{ChunkBytes: 8, RAMBytes: -1})
	k := r2.ResumeJob("job", [3]int64{}, metas, nil)
	r2.AppendAt(k, StreamStdout, []byte("prefix!!NEXT"), 0, 0)
	r2.Seal(k)
	r2.Flush()
	stored, ok, err := s.LoadChunk(ChunkKey{"job", 0})
	coldCheck(t, err)
	if !ok || string(stored.Records[0].Data) != "prefix" {
		t.Fatalf("missing partial overwrote prefix %+v", stored)
	}
	if k.Written(StreamCombined) != 12 {
		t.Fatal("missing partial lost written count")
	}
}
func TestOutputRingsColdGCLeavesQueuedGeneration(t *testing.T) {
	s, _, _ := coldFixture(t)
	g := &spillGateStore{ColdOutputStore: s, entered: make(chan struct{}), gate: make(chan struct{})}
	r := spillRings(t, g, RingOptions{RAMBytes: 1})
	var release sync.Once
	t.Cleanup(func() { release.Do(func() { close(g.gate) }) })
	j := r.NewJob("job")
	r.Append(j, StreamStdout, []byte("HEAD"))
	wstestutil.WaitSignal(t, "queued generation", g.entered)
	r.mu.Lock()
	r.applyGCLocked(ColdGCResult{DroppedJobs: []string{"job"}, DroppedChunks: []ChunkKey{{"job", 0}}})
	if j.head[0] == nil || j.head[0].cold != coldQueued || j.head[0].residentBytes != 4 {
		r.mu.Unlock()
		t.Fatal("stale GC evicted queued generation")
	}
	r.mu.Unlock()
	release.Do(func() { close(g.gate) })
	r.Flush()
	if got := j.Read(StreamCombined, 0, 100); string(got.Data) != "HEAD" {
		t.Fatalf("queued GC %+v", got)
	}
}
func TestOutputRingsColdStartupGC(t *testing.T) {
	s, _, _ := coldFixture(t)
	coldCheck(t, s.PutChunks([]ColdChunk{coldTestChunk("orphan", 0, []byte("x"))}))
	r := spillRings(t, s, RingOptions{})
	result, err := r.GCNow(ColdGCPolicy{Live: map[string]struct{}{}, Now: time.Unix(2000000, 0)})
	coldCheck(t, err)
	if len(result.DroppedJobs) != 1 || result.DroppedJobs[0] != "orphan" {
		t.Fatalf("orphan startup %+v", result)
	}
}
