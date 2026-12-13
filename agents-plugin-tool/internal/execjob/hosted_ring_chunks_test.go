package execjob

import (
	"bytes"
	"regexp"
	"testing"
	"time"
)

func chunkTestRings() *OutputRings {
	return NewOutputRings(RingOptions{ChunkBytes: 4, HeadChunks: 1, TailChunks: 2, RAMBytes: -1, IdleTTL: -1})
}
func TestOutputRingsHeadTailRuns(t *testing.T) {
	r := chunkTestRings()
	j := r.NewJob("")
	r.Append(j, StreamStdout, []byte("a\nb\nc\nd\ne\nf\ng\nh\n"))
	if got := j.Read(StreamStdout, 0, 100); string(got.Data) != "a\nb\n" || got.End != 4 || got.Evicted != 0 || got.Below {
		t.Fatalf("head: %+v", got)
	}
	if got := j.Read(StreamStdout, 5, 100); string(got.Data) != "e\nf\ng\nh\n" || got.Start != 8 || got.Evicted != 8 || !got.Below {
		t.Fatalf("tail clamp: %+v", got)
	}
	if got := j.Tail(StreamStdout, 100); got.Start != 8 || got.End != 16 || !got.Below || j.Evicted(StreamStdout) != 8 {
		t.Fatalf("tail: %+v", got)
	}
	if got := j.Retained(StreamStdout); got.Start != 8 || string(got.Data) != "e\nf\ng\nh\n" {
		t.Fatalf("retained: %+v", got)
	}
	if got := j.TailLines(StreamStdout, 2); got != "g\nh\n" {
		t.Fatalf("tail lines: %q", got)
	}
	gr, err := j.Grep(StreamStdout, "", 0, 0, 0, false)
	if err == nil {
		t.Fatalf("missing pattern: %+v", gr)
	}
	gr, err = j.Grep(StreamStdout, ".", 0, 0, 0, true)
	if err != nil || len(gr.Matches) != 6 || gr.Matches[2].Line != 5 || gr.Matches[5].Line != 8 {
		t.Fatalf("absolute grep: %+v %v", gr, err)
	}
	sr := j.Search(StreamStdout, regexp.MustCompile("."), 0, 20, 1000)
	if sr.End != 4 || sr.NextFromByte != 4 || len(sr.Lines) != 2 || sr.Below {
		t.Fatalf("head search: %+v", sr)
	}
	sr = j.Search(StreamStdout, regexp.MustCompile("."), sr.NextFromByte, 20, 1000)
	if sr.Start != 8 || !sr.Below || sr.Lines[0].Line != 5 {
		t.Fatalf("tail search: %+v", sr)
	}
	r.Release(j)
	if r.Used() != 0 {
		t.Fatalf("release used=%d", r.Used())
	}
}
func TestOutputRingsCircularRollStable(t *testing.T) {
	r := chunkTestRings()
	j := r.NewJob("")
	r.Append(j, StreamStdout, []byte("012345678"))
	cell := &j.roll[0]
	capacity := cap(j.roll)
	for i := 0; i < 1000; i++ {
		r.Append(j, StreamStdout, []byte("abcd"))
	}
	if &j.roll[0] != cell || cap(j.roll) != capacity || j.rollCount != 2 {
		t.Fatal("rolling ring reallocated")
	}
	for _, c := range j.roll {
		if c == nil {
			t.Fatal("missing live circular cell")
		}
	}
	r.Release(j)
	if r.front != nil || r.back != nil || r.Used() != 0 {
		t.Fatal("LRU retained released cells")
	}
}
func TestOutputRingsGapPreservesRuns(t *testing.T) {
	r := NewOutputRings(RingOptions{ChunkBytes: 32, HeadChunks: 1, TailChunks: 2, RAMBytes: -1, IdleTTL: -1})
	j := r.NewJob("")
	r.Append(j, StreamStdout, []byte("a\n"))
	r.AppendAt(j, StreamStdout, []byte("b\n"), 10, 10)
	if got := j.Read(StreamStdout, 0, 100); string(got.Data) != "a\n" || got.End != 2 {
		t.Fatalf("pre-gap %+v", got)
	}
	if got := j.Read(StreamStdout, 2, 100); string(got.Data) != "b\n" || got.Start != 10 || !got.Below {
		t.Fatalf("post-gap %+v", got)
	}
	if len(j.open.meta.Jumps) != 1 {
		t.Fatal("missing in-slot jump")
	}
	r.AdvanceTo(j, 20, 0, 20)
	if got := j.Tail(StreamStdout, 100); len(got.Data) != 0 || got.Start != 20 || got.Evicted != 20 {
		t.Fatalf("tail behind gap %+v", got)
	}
}
func TestOutputRingsSilentStreamContiguousAcrossMiddle(t *testing.T) {
	r := chunkTestRings()
	j := r.NewJob("")
	r.Append(j, StreamStdout, []byte("head"))
	r.Append(j, StreamStderr, []byte("middle!!"))
	r.Append(j, StreamStdout, []byte("tail"))
	if got := j.Read(StreamStdout, 0, 100); string(got.Data) != "headtail" || got.Below {
		t.Fatalf("stdout contiguous: %+v", got)
	}
	if got := j.Read(StreamCombined, 0, 100); string(got.Data) != "head" {
		t.Fatalf("combined gap: %+v", got)
	}
}
func TestOutputRingsUTF8AcrossSlotsAndGap(t *testing.T) {
	r := chunkTestRings()
	j := r.NewJob("")
	r.Append(j, StreamStdout, []byte("ab€z"))
	a := j.ReadSegments(0, 4, false)
	b := j.ReadSegments(a.End, 100, false)
	if flatten(a.Segments) != "ab" || flatten(b.Segments) != "€z" {
		t.Fatalf("rune slots: %+v %+v", a, b)
	}
	k := r.NewJob("")
	r.Append(k, StreamStdout, []byte{'a', 'b', 0xe2, 0x82})
	r.AppendAt(k, StreamStdout, []byte("tail"), 12, 12)
	gap := k.ReadSegments(0, 100, true)
	if gap.End != 4 || len(flatten(gap.Segments)) != 4 {
		t.Fatalf("rune at gap stalls: %+v", gap)
	}
	if next := k.ReadSegments(gap.End, 100, false); next.Start != 12 || flatten(next.Segments) != "tail" {
		t.Fatalf("gap next %+v", next)
	}
}
func TestOutputRingsLRUReadPromotion(t *testing.T) {
	r := NewOutputRings(RingOptions{ChunkBytes: 4, HeadChunks: 1, TailChunks: 2, RAMBytes: 8, IdleTTL: -1})
	a, b, c := r.NewJob(""), r.NewJob(""), r.NewJob("")
	r.Append(a, StreamStdout, []byte("aaaa"))
	r.Append(b, StreamStdout, []byte("bbbb"))
	a.Read(StreamStdout, 0, 1)
	r.Append(c, StreamStdout, []byte("cccc"))
	if len(b.Tail(StreamStdout, 100).Data) != 0 || string(a.Tail(StreamStdout, 100).Data) != "aaaa" || r.Used() != 8 {
		t.Fatal("read did not promote chunk")
	}
	r.Release(a)
	r.Release(b)
	r.Release(c)
	if r.Used() != 0 {
		t.Fatal("release leaked")
	}
}
func TestOutputRingsIdleClockAndReopen(t *testing.T) {
	now := time.Unix(100, 0)
	r := NewOutputRings(RingOptions{ChunkBytes: 8, HeadChunks: 1, TailChunks: 2, RAMBytes: -1, IdleTTL: time.Hour, Now: func() time.Time { return now }})
	j := r.NewJob("")
	r.Append(j, StreamStdout, []byte("ab"))
	r.Seal(j)
	c := j.open
	if !c.sealed {
		t.Fatal("not sealed")
	}
	r.Append(j, StreamStdout, []byte("cd"))
	if j.open != c || c.sealed || !bytes.Equal(j.Read(StreamStdout, 0, 100).Data, []byte("abcd")) {
		t.Fatal("late append did not reopen")
	}
	now = now.Add(time.Hour)
	r.Sweep()
	if r.Used() != 4 {
		t.Fatal("equal TTL must survive")
	}
	now = now.Add(time.Millisecond)
	r.Sweep()
	// Without a cold store the payload is the only copy: idle TTL refreshes
	// it, and only capacity eviction may drop it.
	r.mu.Lock()
	kept := j.open == c && j.head[0] == c && c.node.at == now.UnixMilli()
	r.mu.Unlock()
	if r.Used() != 4 || !kept {
		t.Fatal("idle TTL dropped the only copy")
	}
	r.mu.Lock()
	r.opts.RAMBytes = 1
	r.enforceLocked()
	r.opts.RAMBytes = -1
	r.mu.Unlock()
	if r.Used() != 0 || j.open != nil || j.head[0] != nil {
		t.Fatal("capacity-evicted open chunk survived")
	}
	r.Append(j, StreamStdout, []byte("ef"))
	if got := j.TailResident(StreamStdout, 100); string(got.Data) != "ef" || got.Start != 4 {
		t.Fatalf("reopen after eviction %+v", got)
	}
}

func TestOutputRingsSnapshotSurvivesAppendAndRelease(t *testing.T) {
	r := NewOutputRings(RingOptions{ChunkBytes: 128, HeadChunks: 1, TailChunks: 1, RAMBytes: -1, IdleTTL: -1})
	j := r.NewJob("")
	r.Append(j, StreamStdout, []byte("before"))
	p := j.plan(StreamStdout, 0, false)
	r.Append(j, StreamStdout, []byte("after"))
	r.Release(j)
	if got := string(p.run.copy(p.start, p.run.end)); got != "before" {
		t.Fatalf("snapshot changed: %q", got)
	}
}

func TestOutputRingsReadPromotesOnlyAccessedChunk(t *testing.T) {
	r := NewOutputRings(RingOptions{ChunkBytes: 4, HeadChunks: 1, TailChunks: 2, RAMBytes: 12, IdleTTL: -1})
	j, k := r.NewJob(""), r.NewJob("")
	r.Append(j, StreamStdout, []byte("aaaabbbb"))
	r.Append(k, StreamStdout, []byte("cccc"))
	j.Read(StreamStdout, 0, 1)
	r.Append(k, StreamStdout, []byte("dddd"))
	if got := j.Read(StreamStdout, 0, 100); string(got.Data) != "aaaa" || got.End != 4 {
		t.Fatalf("untouched second chunk survived instead: %+v", got)
	}
	if got := j.Tail(StreamStdout, 100); len(got.Data) != 0 || got.Start != 8 {
		t.Fatalf("evicted suffix: %+v", got)
	}
}
