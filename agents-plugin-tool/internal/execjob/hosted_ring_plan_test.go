package execjob

import (
	"bytes"
	"fmt"
	"regexp"
	"sync/atomic"
	"testing"
)

type countWindowStore struct {
	ColdOutputStore
	loads atomic.Int64
}

func (s *countWindowStore) LoadChunk(key ChunkKey) (ColdChunk, bool, error) {
	s.loads.Add(1)
	return s.ColdOutputStore.LoadChunk(key)
}

func TestOutputRingsWindowLoads(t *testing.T) {
	for _, operation := range []string{"read", "tail", "segments", "search", "grep", "lines"} {
		t.Run(operation, func(t *testing.T) {
			store, _, _ := coldFixture(t)
			counted := &countWindowStore{ColdOutputStore: store}
			r := spillRings(t, counted, RingOptions{ChunkBytes: coldChunkBytes, HeadChunks: coldHeadChunks, TailChunks: coldTailChunks, RAMBytes: -1})
			j := r.NewJob("window")
			data := bytes.Repeat([]byte("x\n"), 16<<20)
			r.Append(j, StreamStdout, data)
			r.Seal(j)
			r.Flush()
			r.mu.Lock()
			j.eachChunkLocked(func(c *outChunk) { r.evictChunkLocked(c) })
			r.mu.Unlock()
			// Metadata queries and zero-width planning never read payloads.
			if j.Evicted(StreamCombined) != 0 || j.Written(StreamCombined) != int64(len(data)) {
				t.Fatal("metadata bounds")
			}
			j.planRange(StreamCombined, 0, true, 0)
			j.TailResident(StreamCombined, 64<<10)
			if counted.loads.Load() != 0 {
				t.Fatal("metadata/resident read loaded payload")
			}
			search := false
			switch operation {
			case "read":
				got := j.Read(StreamCombined, coldChunkBytes-32768, 65536)
				if len(got.Data) != 65536 || got.Start != coldChunkBytes-32768 {
					t.Fatalf("%+v", got)
				}
			case "tail":
				got := j.Tail(StreamCombined, 65536)
				if len(got.Data) != 65536 {
					t.Fatalf("%+v", got)
				}
			case "segments":
				got := j.ReadSegments(coldChunkBytes-32768, 65536, false)
				if len(flatten(got.Segments)) != 65536 {
					t.Fatalf("%+v", got)
				}
			case "search":
				search = true
				got := j.Search(StreamCombined, regexp.MustCompile("absent"), 0, 0, 65536)
				if got.End != int64(len(data)) || got.MatchesTotal != 0 {
					t.Fatalf("%+v", got)
				}
			case "grep":
				search = true
				got, err := j.Grep(StreamCombined, "absent", 0, 0, 1, false)
				if err != nil || len(got.Matches) != 0 {
					t.Fatalf("%+v %v", got, err)
				}
			case "lines":
				search = true
				if got := j.TailLines(StreamCombined, 2); got != "x\nx\n" {
					t.Fatal(got)
				}
			}
			loads := counted.loads.Load()
			r.mu.Lock()
			resident := 0
			j.eachChunkLocked(func(c *outChunk) {
				if c.residentBytes > 0 {
					resident++
				}
			})
			r.mu.Unlock()
			if search {
				wantLoads := int64(256)
				if operation == "lines" {
					wantLoads = 1
				} // backward suffix scan
				if loads != wantLoads || resident != 0 {
					t.Fatalf("search loads=%d resident=%d", loads, resident)
				}
			} else if loads < 1 || loads > 2 || resident != int(loads) {
				t.Fatalf("window loads=%d resident=%d", loads, resident)
			}
		})
	}
}

func TestOutputRingsJumpLineMetadata(t *testing.T) {
	r := NewOutputRings(RingOptions{ChunkBytes: 128, HeadChunks: 1, TailChunks: 1, RAMBytes: -1, IdleTTL: -1})
	j := r.NewJob("jump")
	r.Append(j, StreamStdout, []byte("a\nb\n"))
	r.Append(j, StreamStderr, []byte("e\n"))
	r.AppendAt(j, StreamStdout, []byte("hit\n"), 20, 30)
	for _, tc := range []struct {
		stream Stream
		line   int
	}{{StreamStdout, 3}, {StreamCombined, 4}} {
		got := j.Search(tc.stream, regexp.MustCompile("hit"), 10, 0, 100)
		if len(got.Lines) != 1 || got.Lines[0].Line != tc.line {
			t.Fatalf("%s: %+v", tc.stream, got)
		}
		gr, err := j.Grep(tc.stream, "hit", 0, 0, 1, false)
		if err != nil || len(gr.Matches) != 1 || gr.Matches[0].Line != tc.line {
			t.Fatalf("%+v %v", gr, err)
		}
	}
}

func TestOutputRingsResidentWindowSuffix(t *testing.T) {
	store, _, _ := coldFixture(t)
	counted := &countWindowStore{ColdOutputStore: store}
	r := spillRings(t, counted, RingOptions{RAMBytes: -1})
	j := r.NewJob("suffix")
	r.Append(j, StreamStdout, []byte("aaaabbbbcccc"))
	r.Seal(j)
	r.Flush()
	r.mu.Lock()
	r.evictChunkLocked(j.roll[0])
	r.mu.Unlock()
	got := j.TailResident(StreamCombined, 12)
	if string(got.Data) != "cccc" || got.Start != 8 || got.Evicted != 8 || !got.Below || counted.loads.Load() != 0 {
		t.Fatalf("%+v loads=%d", got, counted.loads.Load())
	}
}

// Many interleaved small records prevent coalescing from hiding a whole-job
// record scan. Both sizes serve the same 64 KiB window from a running job.
func BenchmarkTailRunningJob32MiB(b *testing.B) {
	for _, size := range []int{1 << 20, 32 << 20} {
		b.Run(fmt.Sprintf("%dMiB", size>>20), func(b *testing.B) {
			r := NewOutputRings(RingOptions{RAMBytes: -1, IdleTTL: -1})
			j := r.NewJob("bench")
			record := bytes.Repeat([]byte("x\n"), 64)
			for i := 0; i < size/len(record); i++ {
				r.Append(j, StreamStdout+Stream(i%2), record)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if got := j.Tail(StreamCombined, 65536); len(got.Data) != 65536 {
					b.Fatal(len(got.Data))
				}
			}
		})
	}
}
