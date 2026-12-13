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
	p.lines(p.runs[0], p.runs[0].start, int(p.runs[0].lines)+1, 0, func(l scanLine) bool {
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

func TestStreamingColdSearchPaginationLoadsConstantChunks(t *testing.T) {
	s, _, _ := coldFixture(t)
	counted := &countWindowStore{ColdOutputStore: s}
	r := spillRings(t, counted, RingOptions{ChunkBytes: coldChunkBytes, HeadChunks: coldHeadChunks, TailChunks: coldTailChunks, RAMBytes: -1, IdleTTL: -1})
	j := r.NewJob("cold-24m")
	line := []byte("match line 0123456789abcdef\n")
	// 33 MiB forces 8 MiB pinned head + omitted middle + 24 MiB (192 chunks) cold tail.
	r.Append(j, StreamStdout, bytes.Repeat(line, (33<<20)/len(line)))
	r.Seal(j)
	r.Flush()
	evictSearchPayloads(r, j)
	baseline := r.Used()

	written := j.Written(StreamCombined)
	evicted := j.Evicted(StreamCombined)
	if evicted <= int64(coldHeadChunks)*coldChunkBytes {
		t.Fatalf("evicted = %d, want omitted middle past %d MiB head", evicted, (coldHeadChunks*coldChunkBytes)>>20)
	}

	re := regexp.MustCompile("match")
	counted.loads.Store(0)
	page1 := j.Search(StreamCombined, re, written-16*1024, 2, 1024)
	loads1 := counted.loads.Load()
	if page1.MatchesShown == 0 || !page1.Truncated || len(page1.Lines) == 0 {
		t.Fatalf("unexpected page1: %+v", page1)
	}
	if loads1 == 0 || loads1 > 3 {
		t.Fatalf("page1 loaded %d chunks near tail end, want O(1) (<= 3)", loads1)
	}

	counted.loads.Store(0)
	page2 := j.Search(StreamCombined, re, page1.NextFromByte, 2, 1024)
	loads2 := counted.loads.Load()
	if page2.MatchesShown == 0 || len(page2.Lines) == 0 {
		t.Fatalf("unexpected page2: %+v", page2)
	}
	if loads2 == 0 || loads2 > 3 {
		t.Fatalf("page2 loaded %d chunks near tail end, want O(1) (<= 3)", loads2)
	}
	if r.Used() != baseline {
		t.Fatalf("search promoted chunks: used=%d baseline=%d", r.Used(), baseline)
	}
}

func TestStreamingColdSearchContextAcrossChunkBoundary(t *testing.T) {
	var buf bytes.Buffer
	// Build lines of varied lengths around a 37-byte chunk size, including a
	// multi-chunk line (zero newlines in intermediate chunks) and matches right
	// before and after chunk boundaries.
	for i := 0; i < 40; i++ {
		switch i {
		case 18:
			fmt.Fprintf(&buf, "long-before-chunk-%s-end\n", strings.Repeat("z", 120))
		case 20, 24, 30, 35:
			fmt.Fprintf(&buf, "needle-%02d-boundary-payload\n", i)
		default:
			fmt.Fprintf(&buf, "line-%02d-filler-text\n", i)
		}
	}
	data := buf.Bytes()

	s, _, _ := coldFixture(t)
	r := spillRings(t, s, RingOptions{ChunkBytes: 37, HeadChunks: 64, TailChunks: 192, RAMBytes: -1, IdleTTL: -1})
	j := r.NewJob("boundary")
	r.Append(j, StreamStdout, data)
	r.Seal(j)
	r.Flush()
	evictSearchPayloads(r, j)

	// Single-chunk ring serves as the pre-change full-from-start oracle.
	oracleRings := NewOutputRings(RingOptions{ChunkBytes: 1 << 20, HeadChunks: 4, TailChunks: 4, RAMBytes: -1, IdleTTL: -1})
	oracle := oracleRings.NewJob("oracle")
	oracleRings.Append(oracle, StreamStdout, data)
	oracleRings.Seal(oracle)

	re := regexp.MustCompile("needle")
	var cursors []int64
	for off := int64(0); off < int64(len(data)); off += 37 {
		if off > 0 {
			cursors = append(cursors, off-1, off, off+1)
		} else {
			cursors = append(cursors, 0)
		}
	}
	for _, ctx := range []int{0, 1, 2, 5} {
		for _, from := range cursors {
			for _, budget := range []int{64, 180} {
				got := j.Search(StreamCombined, re, from, ctx, budget)
				want := oracle.Search(StreamCombined, re, from, ctx, budget)
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("ctx=%d from=%d budget=%d mismatch:\n got=%+v\nwant=%+v", ctx, from, budget, got, want)
				}
				for _, l := range got.Lines {
					wantLine := 1 + bytes.Count(data[:l.Start], newline)
					if l.Line != wantLine {
						t.Fatalf("ctx=%d from=%d line at offset %d has Line=%d, want %d", ctx, from, l.Start, l.Line, wantLine)
					}
				}
			}
		}
	}

	// Head+tail omitted middle: verify absolute line numbers across the gap
	// match actual newlines in the full byte stream.
	gapRings := spillRings(t, s, RingOptions{ChunkBytes: 37, HeadChunks: 2, TailChunks: 12, RAMBytes: -1, IdleTTL: -1})
	gj := gapRings.NewJob("gap-boundary")
	gapRings.Append(gj, StreamStdout, data)
	gapRings.Seal(gj)
	gapRings.Flush()
	evictSearchPayloads(gapRings, gj)

	tailStart := gj.Evicted(StreamCombined)
	if tailStart <= 2*37 {
		t.Fatalf("expected head+tail gap, tailStart=%d", tailStart)
	}
	for _, ctx := range []int{0, 2, 4} {
		for _, from := range []int64{tailStart, tailStart + 37, tailStart + 74, tailStart + 150} {
			got := gj.Search(StreamCombined, re, from, ctx, 96)
			for _, l := range got.Lines {
				wantLine := 1 + bytes.Count(data[:l.Start], newline)
				if l.Line != wantLine {
					t.Fatalf("gap ctx=%d from=%d offset %d: got Line=%d, want %d", ctx, from, l.Start, l.Line, wantLine)
				}
				if l.Text != string(bytes.TrimSuffix(data[l.Start:l.End], []byte{'\r'})) {
					t.Fatalf("gap text mismatch at [%d,%d): got %q", l.Start, l.End, l.Text)
				}
			}
		}
	}

	// Preview overlap: chunks inside [previewStart, previewEnd) must step back
	// before previewStart (or run.start), preserving exact line numbers.
	preview := data[len(data)-200:]
	metas, err := s.ChunkMetas("boundary")
	if err != nil {
		t.Fatal(err)
	}
	hr := NewOutputRings(RingOptions{
		ChunkBytes: 37,
		HeadChunks: 64,
		TailChunks: 192,
		RAMBytes:   -1,
		IdleTTL:    -1,
		Cold:       s,
		Hydrate: func(id string) (ColdHydration, error) {
			return ColdHydration{Metas: metas, Previews: [3][]byte{preview, preview, nil}}, nil
		},
	})
	hj := hr.NewRestoredJob("boundary", [3]int64{int64(len(data)), int64(len(data)), 0})
	for _, from := range []int64{int64(len(data)) - 150, int64(len(data)) - 60} {
		got := hj.Search(StreamCombined, re, from, 2, 120)
		want := oracle.Search(StreamCombined, re, from, 2, 120)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("hydrated preview overlap from=%d:\n got=%+v\nwant=%+v", from, got, want)
		}
	}

	// Restore+Append: uncounted preview before cold/resident chunks must keep
	// absolute line numbers across pagination.
	raRings := NewOutputRings(RingOptions{ChunkBytes: 37, HeadChunks: 64, TailChunks: 192, RAMBytes: -1, IdleTTL: -1})
	raj := raRings.NewJob("restore-append")
	split := bytes.Index(data, []byte("\n")) + 1
	raRings.Restore(raj, [3]int64{int64(split), int64(split), 0}, data[:split], nil, data[:split])
	raRings.Append(raj, StreamStdout, data[split:])
	for _, from := range []int64{0, 200, int64(len(data)) - 200} {
		got := raj.Search(StreamCombined, re, from, 2, 120)
		want := oracle.Search(StreamCombined, re, from, 2, 120)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("restore+append from=%d:\n got=%+v\nwant=%+v", from, got, want)
		}
	}

	// Interleaved stdout/stderr with an all-stderr chunk (LineCount[stdout]==0)
	// must skip empty stdout chunks cleanly when walking backward.
	mixRings := spillRings(t, s, RingOptions{ChunkBytes: 37, HeadChunks: 64, TailChunks: 192, RAMBytes: -1, IdleTTL: -1})
	mj := mixRings.NewJob("mix-streams")
	mixOracleRings := NewOutputRings(RingOptions{ChunkBytes: 1 << 20, HeadChunks: 4, TailChunks: 4, RAMBytes: -1, IdleTTL: -1})
	mixOracle := mixOracleRings.NewJob("mix-oracle")
	mixWrites := []struct {
		s Stream
		b []byte
	}{
		{StreamStdout, []byte("out-1\nneedle-out-2\nout-3\n")},
		{StreamStderr, []byte(strings.Repeat("err-only-chunk-filler\n", 5))},
		{StreamStdout, []byte("out-4\nout-5\nneedle-out-6\nout-7\n")},
	}
	for _, w := range mixWrites {
		mixRings.Append(mj, w.s, w.b)
		mixOracleRings.Append(mixOracle, w.s, w.b)
	}
	mixRings.Seal(mj)
	mixRings.Flush()
	evictSearchPayloads(mixRings, mj)
	mixOracleRings.Seal(mixOracle)
	outWritten := mj.Written(StreamStdout)
	for _, from := range []int64{0, 23, outWritten - 15} {
		got := mj.Search(StreamStdout, re, from, 2, 96)
		want := mixOracle.Search(StreamStdout, re, from, 2, 96)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("mixed stream stdout from=%d:\n got=%+v\nwant=%+v", from, got, want)
		}
	}
}

func TestStreamingColdSearchFullPaginationMatchesOracle(t *testing.T) {
	var buf bytes.Buffer
	for i := 0; i < 60; i++ {
		if i%4 == 0 {
			fmt.Fprintf(&buf, "needle hit %02d payload\n", i)
		} else {
			fmt.Fprintf(&buf, "filler row %02d abcdef\n", i)
		}
	}
	data := buf.Bytes()

	s, _, _ := coldFixture(t)
	r := spillRings(t, s, RingOptions{ChunkBytes: 43, HeadChunks: 64, TailChunks: 192, RAMBytes: -1, IdleTTL: -1})
	j := r.NewJob("paginate-oracle")
	r.Append(j, StreamStdout, data)
	r.Seal(j)
	r.Flush()
	evictSearchPayloads(r, j)

	oracleRings := NewOutputRings(RingOptions{ChunkBytes: 1 << 20, HeadChunks: 4, TailChunks: 4, RAMBytes: -1, IdleTTL: -1})
	oracle := oracleRings.NewJob("oracle")
	oracleRings.Append(oracle, StreamStdout, data)
	oracleRings.Seal(oracle)

	re := regexp.MustCompile("needle")
	collectPages := func(target *JobOutput, ctx, budget int) ([]SearchResult, []SearchLine) {
		var pages []SearchResult
		var lines []SearchLine
		from := int64(-1)
		for p := 0; p < 500; p++ {
			res := target.Search(StreamCombined, re, from, ctx, budget)
			pages = append(pages, res)
			lines = append(lines, res.Lines...)
			if !res.Truncated {
				if res.NextFromByte < res.Written {
					from = res.NextFromByte
					continue
				}
				return pages, lines
			}
			if res.NextFromByte <= from {
				t.Fatalf("no forward progress at page %d: %d <= %d", p, res.NextFromByte, from)
			}
			from = res.NextFromByte
		}
		t.Fatalf("pagination exceeded 500 pages")
		return nil, nil
	}

	for _, ctx := range []int{0, 1, 3} {
		for _, budget := range []int{48, 96, 180} {
			gotPages, gotLines := collectPages(j, ctx, budget)
			wantPages, wantLines := collectPages(oracle, ctx, budget)
			if !reflect.DeepEqual(gotPages, wantPages) {
				t.Fatalf("ctx=%d budget=%d page sequence mismatch:\n got=%+v\nwant=%+v", ctx, budget, gotPages, wantPages)
			}
			if !reflect.DeepEqual(gotLines, wantLines) {
				t.Fatalf("ctx=%d budget=%d line sequence mismatch", ctx, budget)
			}
		}
	}

	// Head+tail pagination crosses the omitted middle with exact line numbers.
	gapRings := spillRings(t, s, RingOptions{ChunkBytes: 43, HeadChunks: 4, TailChunks: 16, RAMBytes: -1, IdleTTL: -1})
	gj := gapRings.NewJob("paginate-gap")
	gapRings.Append(gj, StreamStdout, data)
	gapRings.Seal(gj)
	gapRings.Flush()
	evictSearchPayloads(gapRings, gj)
	_, gapLines := collectPages(gj, 2, 72)
	if len(gapLines) == 0 {
		t.Fatal("expected head+tail paginated lines")
	}
	for _, l := range gapLines {
		wantLine := 1 + bytes.Count(data[:l.Start], newline)
		if l.Line != wantLine {
			t.Fatalf("head+tail line at %d: got Line=%d, want %d", l.Start, l.Line, wantLine)
		}
	}
}
