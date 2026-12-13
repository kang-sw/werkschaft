package execjob

import (
	"bytes"
	"errors"
	"path/filepath"
	"reflect"
	"regexp"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
)

// repairClock is an injectable, race-safe clock shared by the ring and Hosted.
type repairClock struct{ ms atomic.Int64 }

func newRepairClock(at time.Time) *repairClock {
	c := &repairClock{}
	c.ms.Store(at.UnixMilli())
	return c
}
func (c *repairClock) now() time.Time         { return time.UnixMilli(c.ms.Load()) }
func (c *repairClock) add(d time.Duration)    { c.ms.Add(d.Milliseconds()) }
func (c *repairClock) millis() int64          { return c.ms.Load() }
func (c *repairClock) set(at time.Time) int64 { c.ms.Store(at.UnixMilli()); return at.UnixMilli() }

// repairHosted opens Hosted over a real exec-jobs.db (a LazyHostedStore, so
// LoadTails serves the preview fallback) with fake timers: sweeps run only
// when the test calls Sweep.
func repairHosted(t *testing.T, cold ColdOutputStore, clock *repairClock, ring RingOptions, rows ...HostedJobRow) *Hosted {
	t.Helper()
	dir := t.TempDir()
	coldE2ESeed(t, dir, rows...)
	store := hostedStoreTestOpen(t, filepath.Join(dir, "exec-jobs.db"))
	h, err := NewHosted(HostedOptions{Store: store, ColdStore: cold, Holders: newFakeExecHolders(), Sessions: newFakeExecSessions(), Now: clock.now, DeadlineAfter: (&deadlineTimers{}).after, Ring: ring})
	coldCheck(t, err)
	t.Cleanup(func() { coldCheck(t, h.Close()) })
	return h
}

// failingPutStore degrades the ring at runtime: every PutChunks fails.
func failingPutStore(t *testing.T) *spillGateStore {
	t.Helper()
	cold, _, _ := coldFixture(t)
	g := &spillGateStore{ColdOutputStore: cold, entered: make(chan struct{}), gate: make(chan struct{}), fail: true}
	close(g.gate)
	return g
}

func TestHostedColdIdleSweepKeepsOnlyCopy(t *testing.T) {
	for _, mode := range []string{"no-store", "degraded"} {
		t.Run(mode, func(t *testing.T) {
			clock := newRepairClock(time.Unix(1000000, 0))
			row := hostedStoreRunningRow("idle", clock.millis())
			var cold ColdOutputStore
			if mode == "degraded" {
				cold = failingPutStore(t)
			}
			h := repairHosted(t, cold, clock, RingOptions{IdleTTL: time.Hour}, row)
			h.HolderEvent(row.HolderID, wsholder.Event{Event: "output", Data: []byte("only copy\n")})
			coldE2EExit(t, h, row)
			h.rings.mu.Lock()
			degraded := h.rings.degraded
			h.rings.mu.Unlock()
			if degraded != (mode == "degraded") {
				t.Fatalf("degraded=%v", degraded)
			}
			clock.add(2 * time.Hour)
			h.rings.Sweep()
			out := h.jobs[row.ID].out
			if got := out.TailResident(StreamCombined, 100); string(got.Data) != "only copy\n" {
				t.Fatalf("idle TTL dropped the only copy: %+v", got)
			}
			if got := out.Tail(StreamCombined, 100); string(got.Data) != "only copy\n" || got.End != 10 {
				t.Fatalf("read after sweep: %+v", got)
			}
		})
	}
}

func TestHostedColdCapacityEvictionFallsBackToPreview(t *testing.T) {
	for _, mode := range []string{"no-store", "degraded"} {
		t.Run(mode, func(t *testing.T) {
			clock := newRepairClock(time.Unix(1000000, 0))
			a, b := hostedStoreRunningRow("a", clock.millis()), hostedStoreRunningRow("b", clock.millis())
			var cold ColdOutputStore
			if mode == "degraded" {
				cold = failingPutStore(t)
			}
			h := repairHosted(t, cold, clock, RingOptions{IdleTTL: -1, RAMBytes: 48}, a, b)
			first := bytes.Repeat([]byte("a"), 31)
			first = append(first, '\n')
			h.HolderEvent(a.HolderID, wsholder.Event{Event: "output", Data: first})
			coldE2EExit(t, h, a)
			// b's payload pushes the terminal, non-durable a out of RAM.
			h.HolderEvent(b.HolderID, wsholder.Event{Event: "output", Data: bytes.Repeat([]byte("b"), 32)})
			out := h.jobs[a.ID].out
			if got := out.TailResident(StreamCombined, 100); len(got.Data) != 0 {
				t.Fatalf("capacity kept a: %+v", got)
			}
			if got := out.Tail(StreamCombined, 100); !bytes.Equal(got.Data, first) || got.End != 32 {
				t.Fatalf("exec-jobs.db preview fallback: %+v", got)
			}
		})
	}
}

func TestHostedColdGCDropFallsBackToPreview(t *testing.T) {
	clock := newRepairClock(time.Unix(1000000, 0))
	cold, _, _ := coldFixture(t)
	row := hostedStoreRunningRow("dropped", clock.millis())
	h := repairHosted(t, cold, clock, RingOptions{IdleTTL: -1}, row)
	h.HolderEvent(row.HolderID, wsholder.Event{Event: "output", Data: []byte("gc preview\n")})
	coldE2EExit(t, h, row)
	out := h.jobs[row.ID].out
	h.rings.mu.Lock()
	c := out.head[0]
	committed := c != nil && c.cold == coldCommitted
	if committed {
		// Leave only the committed descriptor resident, as after LRU eviction.
		h.rings.evictChunkLocked(c)
	}
	h.rings.mu.Unlock()
	if !committed {
		t.Fatal("terminal chunk not committed")
	}
	h.rings.ScheduleGC(ColdGCPolicy{Live: map[string]struct{}{}})
	h.rings.Flush()
	metas, err := cold.ChunkMetas(row.ID)
	coldCheck(t, err)
	if len(metas) != 0 {
		t.Fatalf("GC kept %v", metas)
	}
	if got := out.Tail(StreamCombined, 100); string(got.Data) != "gc preview\n" {
		t.Fatalf("GC drop lost the preview fallback: %+v", got)
	}
}

func TestOutputRingsRollHolesKeepTailBudget(t *testing.T) {
	r := NewOutputRings(RingOptions{ChunkBytes: 4, HeadChunks: 1, TailChunks: 3, RAMBytes: -1, IdleTTL: -1})
	j := r.NewJob("")
	r.Append(j, StreamStdout, []byte("HEAD"))
	for i := 0; i < 2*r.opts.TailChunks; i++ {
		// Evicting the current rolling chunk and reappending to the same slot
		// must reuse its cell, never count a second one.
		r.Append(j, StreamStdout, []byte("x"))
		r.mu.Lock()
		r.evictChunkLocked(j.open)
		r.mu.Unlock()
	}
	r.Append(j, StreamStdout, []byte("y"))
	r.mu.Lock()
	count, live := j.rollCount, 0
	for i := 0; i < j.rollCount; i++ {
		if j.roll[(j.rollHead+i)%len(j.roll)] != nil {
			live++
		}
	}
	r.mu.Unlock()
	if count > r.opts.TailChunks || count != 1 || live != count {
		t.Fatalf("rollCount=%d live=%d", count, live)
	}
	r.Append(j, StreamStdout, []byte("abcdefghijkl"))
	r.mu.Lock()
	var starts []int64
	for i := 0; i < j.rollCount; i++ {
		if c := j.roll[(j.rollHead+i)%len(j.roll)]; c != nil {
			starts = append(starts, c.meta.Start)
		}
	}
	count = j.rollCount
	r.mu.Unlock()
	if count != r.opts.TailChunks || !reflect.DeepEqual(starts, []int64{12, 16, 20}) {
		t.Fatalf("tail budget rollCount=%d starts=%v", count, starts)
	}
}

func TestOutputRingsInstallMetasResetsRoll(t *testing.T) {
	r := NewOutputRings(RingOptions{ChunkBytes: 4, HeadChunks: 1, TailChunks: 3, RAMBytes: -1, IdleTTL: -1})
	j := r.NewRestoredJob("job", [3]int64{12, 12, 0})
	metas := []ChunkMeta{{ChunkKey: ChunkKey{Start: 4}, End: [3]int64{8, 8, 0}}, {ChunkKey: ChunkKey{Start: 8}, End: [3]int64{12, 12, 0}}}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := 0; i < 3; i++ {
		r.installMetasLocked(j, metas, false)
		// Simulate eviction holes between rehydrations.
		for k := range j.roll {
			j.roll[k] = nil
		}
	}
	r.installMetasLocked(j, metas, false)
	if j.rollCount != 2 || j.rollHead != 0 || j.roll[0] == nil || j.roll[1] == nil {
		t.Fatalf("stale roll rollCount=%d head=%d", j.rollCount, j.rollHead)
	}
}

func TestOutputRingsRehydrateReplacesPreview(t *testing.T) {
	previews := [3][]byte{[]byte("preview"), []byte("preview"), nil}
	r := NewOutputRings(RingOptions{RAMBytes: -1, IdleTTL: -1, Hydrate: func(string) (ColdHydration, error) {
		return ColdHydration{Previews: previews}, nil
	}})
	j := r.NewRestoredJob("job", [3]int64{7, 7, 0})
	for i := 0; i < 3; i++ {
		if got := j.Tail(StreamCombined, 100); string(got.Data) != "preview" {
			t.Fatalf("rehydrate %d: %+v", i, got)
		}
		r.mu.Lock()
		j.hydrated = false
		r.mu.Unlock()
	}
	if used := r.Used(); used != 14 {
		t.Fatalf("leaked preview bytes: used=%d", used)
	}
}

type touchCountStore struct {
	ColdOutputStore
	touches atomic.Int64
}

func (s *touchCountStore) TouchJobs(jobs []string, at int64) error {
	s.touches.Add(1)
	return s.ColdOutputStore.TouchJobs(jobs, at)
}

func TestOutputRingsColdReadTouchThrottledAndGCOrder(t *testing.T) {
	s, storeNow, _ := coldFixture(t)
	counted := &touchCountStore{ColdOutputStore: s}
	clock := newRepairClock(*storeNow)
	// RAMBytes 1 keeps every read non-resident; Hydrate reinstalls the
	// descriptors that job-node eviction drops.
	r := spillRings(t, counted, RingOptions{ChunkBytes: coldChunkBytes, RAMBytes: 1, Now: clock.now, Hydrate: func(id string) (ColdHydration, error) {
		metas, err := s.ChunkMetas(id)
		return ColdHydration{Metas: metas}, err
	}})
	noise := coldNoise()
	a := r.NewJob("a")
	r.Append(a, StreamStdout, noise)
	r.Seal(a)
	r.Flush()
	// The writer is idle after Flush; the next enqueue orders this write.
	*storeNow = storeNow.Add(time.Minute)
	b := r.NewJob("b")
	r.Append(b, StreamStdout, noise)
	r.Seal(b)
	r.Flush()
	if n := counted.touches.Load(); n != 0 {
		t.Fatalf("writes touched: %d", n)
	}
	read := clock.set(storeNow.Add(time.Minute))
	if got := a.Tail(StreamCombined, 10); len(got.Data) != 10 {
		t.Fatalf("cold read: %+v", got)
	}
	r.Flush()
	metas, err := s.ChunkMetas("a")
	coldCheck(t, err)
	if counted.touches.Load() != 1 || len(metas) != 1 || metas[0].LastAccessAt != read {
		t.Fatalf("touches=%d metas=%+v want at=%d", counted.touches.Load(), metas, read)
	}
	a.Tail(StreamCombined, 10)
	clock.add(coldTouchInterval - time.Millisecond)
	a.Search(StreamCombined, regexp.MustCompile("x"), 0, 0, 10)
	a.Tail(StreamCombined, 10)
	r.Flush()
	if n := counted.touches.Load(); n != 1 {
		t.Fatalf("throttle: touches=%d", n)
	}
	clock.add(time.Millisecond)
	a.Tail(StreamCombined, 10)
	r.Flush()
	if n := counted.touches.Load(); n != 2 {
		t.Fatalf("interval: touches=%d", n)
	}
	// a was written first but read last: capacity reclaims b.
	before, err := s.GC(ColdGCPolicy{})
	coldCheck(t, err)
	result, err := s.GC(ColdGCPolicy{Cap: before.Footprint - 4096, LowWater: before.Footprint - 64*1024})
	coldCheck(t, err)
	if !reflect.DeepEqual(result.DroppedJobs, []string{"b"}) {
		t.Fatalf("GC order: %+v", result)
	}
}

func TestOutputRingsScheduleGCProtectsLateAdmission(t *testing.T) {
	s, _, _ := coldFixture(t)
	r := spillRings(t, s, RingOptions{ChunkBytes: coldChunkBytes, RAMBytes: -1})
	// The caller's snapshot predates the admission below.
	policy := ColdGCPolicy{Running: map[string]struct{}{}, Cap: 1, LowWater: 1}
	late := r.NewJob("late")
	r.Append(late, StreamStdout, coldNoise())
	r.Flush()
	r.ScheduleGC(policy)
	r.Flush()
	metas, err := s.ChunkMetas("late")
	coldCheck(t, err)
	if len(metas) != 1 || !metas[0].PinnedHead {
		t.Fatalf("running job's pinned head reclaimed: %+v", metas)
	}
	if len(policy.Running) != 0 {
		t.Fatal("caller's snapshot mutated")
	}
}

func TestHostedColdLateReplayAfterSealCommitted(t *testing.T) {
	dir := t.TempDir()
	clock := newRepairClock(time.Unix(1000000, 0))
	row := hostedStoreRunningRow("late", clock.millis())
	coldE2ESeed(t, dir, row)
	h, cold := coldE2EOpen(t, dir, clock.now, RingOptions{IdleTTL: -1})
	h.HolderEvent(row.HolderID, wsholder.Event{Event: "output", Seq: 1, Data: []byte("early\n")})
	code := 0
	h.HolderEvent(row.HolderID, wsholder.Event{Event: "exit", Seq: 2, ExitCode: &code})
	h.rings.Flush()
	h.HolderEvent(row.HolderID, wsholder.Event{Event: "output", Seq: 3, Data: []byte("late\n")})
	h.rings.Flush()
	chunk, ok, err := cold.LoadChunk(ChunkKey{Job: row.ID})
	coldCheck(t, err)
	var got []byte
	for _, rec := range chunk.Records {
		got = append(got, rec.Data...)
	}
	if !ok || string(got) != "early\nlate\n" {
		t.Fatalf("late replay not re-snapshotted: ok=%v %q", ok, got)
	}
	out := h.jobs[row.ID].out
	h.rings.mu.Lock()
	terminal, sealed := out.terminal, out.open != nil && out.open.sealed
	h.rings.mu.Unlock()
	if !terminal || !sealed {
		t.Fatalf("terminal=%v sealed=%v", terminal, sealed)
	}
}

type metasErrStore struct {
	ColdOutputStore
	puts atomic.Int64
}

func (s *metasErrStore) ChunkMetas(string) ([]ChunkMeta, error) {
	return nil, errors.New("injected metas failure")
}
func (s *metasErrStore) PutChunks(chunks []ColdChunk) error {
	s.puts.Add(1)
	return s.ColdOutputStore.PutChunks(chunks)
}

func TestHostedColdResumeMetasErrorDegrades(t *testing.T) {
	cold, _, _ := coldFixture(t)
	clock := newRepairClock(time.Unix(1000000, 0))
	row := hostedStoreRunningRow("resume", clock.millis())
	committed := ColdChunk{Meta: ChunkMeta{ChunkKey: ChunkKey{Job: row.ID}, End: [3]int64{10, 10, 0}, PinnedHead: true, Size: 10}, Records: []ChunkRecord{{Stream: StreamStdout, Data: []byte("committed\n")}}}
	coldCheck(t, cold.PutChunks([]ColdChunk{committed}))
	wrapped := &metasErrStore{ColdOutputStore: cold}
	h := repairHosted(t, wrapped, clock, RingOptions{IdleTTL: -1}, row)
	h.rings.mu.Lock()
	degraded := h.rings.degraded
	h.rings.mu.Unlock()
	if !degraded {
		t.Fatal("unreadable resume descriptors did not degrade")
	}
	// Holder replay from mid-slot would otherwise upsert a front-holed chunk.
	offset := int64(5)
	h.HolderEvent(row.HolderID, wsholder.Event{Event: "output", Seq: 1, Data: []byte("tted\nmore\n"), Offset: &offset, CombinedOffset: &offset})
	h.rings.Seal(h.jobs[row.ID].out)
	h.rings.Flush()
	if n := wrapped.puts.Load(); n != 0 {
		t.Fatalf("degraded ring issued %d PutChunks", n)
	}
	chunk, ok, err := cold.LoadChunk(ChunkKey{Job: row.ID})
	coldCheck(t, err)
	if !ok || len(chunk.Records) != 1 || string(chunk.Records[0].Data) != "committed\n" {
		t.Fatalf("committed chunk replaced: %+v", chunk)
	}
}
