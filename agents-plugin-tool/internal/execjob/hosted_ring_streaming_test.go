package execjob

import (
	"bytes"
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

func evictSearchPayloads(r *OutputRings, j *JobOutput) {
	r.mu.Lock()
	defer r.mu.Unlock()
	j.eachChunkLocked(func(c *outChunk) { r.evictChunkLocked(c) })
}

func TestStreamingSearchChunksAndPagination(t *testing.T) {
	s, _, _ := coldFixture(t)
	r := spillRings(t, s, RingOptions{ChunkBytes: 7, HeadChunks: 64, TailChunks: 192, RAMBytes: -1, IdleTTL: -1})
	j := r.NewJob("utf8")
	data := "before\nneedle €é\nafter\ngap\nneedle two\nlast\n"
	// The euro sign crosses a slot boundary, and every line spans slots.
	r.Append(j, StreamStdout, []byte(data))
	r.Seal(j)
	r.Flush()
	evictSearchPayloads(r, j)
	baseline := r.Used()
	var lines []SearchLine
	from := int64(0)
	for page := 0; page < 20; page++ {
		got := j.Search(StreamCombined, regexp.MustCompile("needle"), from, 1, 28)
		for _, l := range got.Lines {
			if !utf8.ValidString(l.Text) {
				t.Fatal(l)
			}
		}
		lines = append(lines, got.Lines...)
		if !got.Truncated {
			break
		}
		if got.NextFromByte <= from {
			t.Fatal("no progress", got)
		}
		from = got.NextFromByte
	}
	var texts []string
	for _, l := range lines {
		texts = append(texts, l.Text)
	}
	if !reflect.DeepEqual(texts, []string{"before", "needle €é", "after", "gap", "needle two", "last"}) {
		t.Fatal(texts)
	}
	if r.Used() != baseline {
		t.Fatal("search promoted payload", r.Used())
	}
}

func TestStreamingSearchHeadTailAndHotLRU(t *testing.T) {
	s, _, _ := coldFixture(t)
	r := spillRings(t, s, RingOptions{ChunkBytes: 8, HeadChunks: 1, TailChunks: 1, RAMBytes: -1, IdleTTL: -1})
	j := r.NewJob("cold")
	r.Append(j, StreamStdout, []byte("hit one\nomit me\nhit end\n"))
	r.Seal(j)
	r.Flush()
	evictSearchPayloads(r, j)
	hot := r.NewJob("hot")
	r.Append(hot, StreamStdout, []byte("hot one\nhot two\n"))
	r.Seal(hot)
	r.Flush()
	r.mu.Lock()
	var order []*lruNode
	for n := r.front; n != nil; n = n.next {
		order = append(order, n)
	}
	used := r.used
	r.mu.Unlock()
	first := j.Search(StreamCombined, regexp.MustCompile("hit"), 0, 20, 1024)
	if first.End != 8 || first.NextFromByte != 8 || first.Written != 24 || len(first.Lines) != 1 || first.Lines[0].Line != 1 {
		t.Fatalf("%+v", first)
	}
	last := j.Search(StreamCombined, regexp.MustCompile("hit"), first.NextFromByte, 20, 1024)
	if last.Start != 16 || !last.Below || len(last.Lines) != 1 || last.Lines[0].Line != 3 {
		t.Fatalf("%+v", last)
	}
	gr, err := j.Grep(StreamCombined, "hit", 20, 20, 20, false)
	if err != nil || len(gr.Matches) != 2 || gr.Matches[0].Line != 1 || gr.Matches[1].Line != 3 || len(gr.Matches[0].After) != 0 || len(gr.Matches[1].Before) != 0 {
		t.Fatalf("%+v %v", gr, err)
	}
	if tail := j.TailLines(StreamCombined, 20); tail != "hit end\n" {
		t.Fatal(tail)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var now []*lruNode
	for n := r.front; n != nil; n = n.next {
		now = append(now, n)
	}
	if !reflect.DeepEqual(order, now) || r.used != used {
		t.Fatal("scan changed residency/recency")
	}
}

func TestStreamingSearchFragmentBound(t *testing.T) {
	r := NewOutputRings(RingOptions{RAMBytes: -1, IdleTTL: -1})
	j := r.NewJob("long")
	// A split rune at the fragment boundary is carried; a newline immediately
	// after a full fragment must not fabricate a separate empty line.
	data := strings.Repeat("a", searchLineFragment-1) + "€needle\n" + strings.Repeat("b", searchLineFragment) + "\nend\n"
	r.Append(j, StreamStdout, []byte(data))
	p := j.scanPlan(StreamCombined)
	fragments := 0
	var nums []int
	p.lines(p.runs[0], 0, func(l scanLine) bool {
		if len(l.raw) > searchLineFragment || !utf8.Valid(l.raw) {
			t.Fatal("unbounded/invalid fragment", len(l.raw))
		}
		fragments++
		nums = append(nums, l.number)
		return true
	})
	if fragments != 4 || !reflect.DeepEqual(nums, []int{1, 1, 2, 3}) {
		t.Fatal(fragments, nums)
	}
	got := j.Search(StreamCombined, regexp.MustCompile("needle"), 0, 0, 100)
	if got.MatchesTotal != 1 || got.MatchesShown != 1 || len(got.Lines) != 1 || got.Lines[0].Line != 1 || got.InvalidUTF8 {
		t.Fatalf("%+v", got)
	}
}

// Each sub-benchmark uses real SQLite/gzip with every slot committed and
// evicted. Total allocation includes the store's newly decoded chunk per load;
// per-chunk metrics distinguish bounded scan cost from total scanned volume.
func BenchmarkStreamingColdSearch(b *testing.B) {
	for _, size := range []int{1 << 20, 32 << 20} {
		b.Run(fmt.Sprintf("%dMiB", size>>20), func(b *testing.B) {
			store, err := OpenColdOutputStore(filepath.Join(b.TempDir(), hostedExecOutputName), ColdStoreOptions{})
			if err != nil {
				b.Fatal(err)
			}
			defer store.Close()
			r := NewOutputRings(RingOptions{Cold: store, RAMBytes: -1, IdleTTL: -1})
			defer r.CloseCold()
			j := r.NewJob("benchmark")
			r.Append(j, StreamStdout, bytes.Repeat([]byte("filler line\n"), size/12))
			r.Seal(j)
			r.Flush()
			evictSearchPayloads(r, j)
			r.mu.Lock()
			chunks := 0
			j.eachChunkLocked(func(c *outChunk) { chunks++ })
			r.mu.Unlock()
			re := regexp.MustCompile("absent")
			b.ReportAllocs()
			b.ResetTimer()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			for i := 0; i < b.N; i++ {
				got := j.Search(StreamCombined, re, 0, 2, 4096)
				if got.MatchesTotal != 0 {
					b.Fatal(got)
				}
			}
			b.StopTimer()
			runtime.ReadMemStats(&after)
			b.ReportMetric(float64(after.Mallocs-before.Mallocs)/float64(b.N*chunks), "allocs/chunk")
			b.ReportMetric(float64(after.TotalAlloc-before.TotalAlloc)/float64(b.N*chunks), "bytes/chunk")
		})
	}
}

func TestStreamingTailLinesByteCap(t *testing.T) {
	s, _, _ := coldFixture(t)
	counted := &countWindowStore{ColdOutputStore: s}
	r := spillRings(t, counted, RingOptions{ChunkBytes: coldChunkBytes, HeadChunks: coldHeadChunks, TailChunks: coldTailChunks, RAMBytes: -1, IdleTTL: -1})
	j := r.NewJob("long-tail")
	r.Append(j, StreamStdout, []byte(strings.Repeat("€", 2*searchLineFragment/3)))
	r.Seal(j)
	r.Flush()
	evictSearchPayloads(r, j)
	got := j.TailLines(StreamStdout, 1)
	if len(got) > searchLineFragment || len(got) < searchLineFragment-4 || !utf8.ValidString(got) || !strings.HasSuffix(got, "\n") {
		t.Fatal("tail cap", len(got), utf8.ValidString(got))
	}
	if counted.loads.Load() > int64(searchLineFragment/coldChunkBytes+1) {
		t.Fatal("over-read", counted.loads.Load())
	}
}

type liveScanStore struct {
	ColdOutputStore
	baseline, peak uint64
}

func (s *liveScanStore) LoadChunk(k ChunkKey) (ColdChunk, bool, error) {
	c, ok, err := s.ColdOutputStore.LoadChunk(k)
	// Forced GC is deliberate measurement, not a scheduling wait: this records
	// reachable scan memory while the current decoded chunk is still borrowed.
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	if m.HeapAlloc > s.peak {
		s.peak = m.HeapAlloc
	}
	runtime.KeepAlive(c)
	return c, ok, err
}
func TestStreamingColdSearchLiveBound(t *testing.T) {
	s, _, _ := coldFixture(t)
	observed := &liveScanStore{ColdOutputStore: s}
	r := spillRings(t, observed, RingOptions{ChunkBytes: coldChunkBytes, HeadChunks: coldHeadChunks, TailChunks: coldTailChunks, RAMBytes: -1, IdleTTL: -1})
	j := r.NewJob("live-bound")
	r.Append(j, StreamStdout, bytes.Repeat([]byte("x"), 32<<20))
	r.Seal(j)
	r.Flush()
	evictSearchPayloads(r, j)
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	observed.baseline = m.HeapAlloc
	got := j.Search(StreamCombined, regexp.MustCompile("absent"), 0, 20, 4096)
	if got.MatchesTotal != 0 {
		t.Fatal(got)
	}
	// Includes one 128KiB decoded chunk, a <=1MiB fragment (with growth
	// capacity), and bounded planner/context headers. A whole-run copy exceeds
	// this ceiling by many times. SQLite/Go GC bookkeeping gets 4MiB slack.
	if observed.peak > observed.baseline+6<<20 {
		t.Fatalf("live heap grew %d bytes", observed.peak-observed.baseline)
	}
	t.Logf("peak live scan heap delta: %d bytes", int64(observed.peak)-int64(observed.baseline))
}

func TestStreamingSearchAppendAfterPreview(t *testing.T) {
	r := NewOutputRings(RingOptions{ChunkBytes: 8, RAMBytes: -1, IdleTTL: -1})
	j := r.NewJob("preview")
	r.Restore(j, [3]int64{4, 4, 0}, []byte("old\n"), nil, []byte("old\n"))
	r.Append(j, StreamStdout, []byte("new\nlast\n"))
	res := j.Search(StreamStdout, regexp.MustCompile("."), 0, 0, 1024)
	var texts []string
	for _, line := range res.Lines {
		texts = append(texts, line.Text)
	}
	if !reflect.DeepEqual(texts, []string{"old", "new", "last"}) {
		t.Fatalf("%+v", res)
	}
	gr, err := j.Grep(StreamStdout, ".", 1, 1, 10, true)
	if err != nil || len(gr.Matches) != 3 || gr.Matches[1].Text != "new" {
		t.Fatalf("%+v %v", gr, err)
	}
	if got := j.TailLines(StreamStdout, 2); got != "new\nlast\n" {
		t.Fatal(got)
	}
}
