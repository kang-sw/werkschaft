//go:build timing

package wsclaudeimport

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"runtime"
	"testing"
	"time"
)

type measureReader struct {
	io.Reader
	calls                int
	peakAlloc, peakInuse uint64
}

func (r *measureReader) Read(b []byte) (int, error) {
	r.calls++
	if r.calls%128 == 0 {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		if m.HeapAlloc > r.peakAlloc {
			r.peakAlloc = m.HeapAlloc
		}
		if m.HeapInuse > r.peakInuse {
			r.peakInuse = m.HeapInuse
		}
	}
	return r.Reader.Read(b)
}
func TestTimingImport(t *testing.T) {
	f, e := os.CreateTemp(t.TempDir(), "source-*.jsonl")
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	payload := make([]byte, 12000)
	for i := range payload {
		payload[i] = 'x'
	}
	var size int64
	for size < 50<<20 {
		for _, kind := range []string{"user", "assistant", "tool_result", "image"} {
			var content any = string(payload)
			role := kind
			if kind == "tool_result" {
				role = "user"
				content = []any{map[string]any{"type": kind, "content": string(payload)}}
			}
			if kind == "image" {
				role = "user"
				content = []any{map[string]any{"type": kind, "source": map[string]any{"type": "base64", "data": string(payload)}}}
			}
			b, _ := json.Marshal(map[string]any{"type": role, "message": map[string]any{"content": content}})
			b = append(b, '\n')
			n, e := f.Write(b)
			if e != nil {
				t.Fatal(e)
			}
			size += int64(n)
		}
	}
	if _, e = f.Seek(0, 0); e != nil {
		t.Fatal(e)
	}
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	r := &measureReader{Reader: f}
	start := time.Now()
	p, e := Preprocess(context.Background(), r, PreprocessOptions{})
	elapsed := time.Since(start)
	if e != nil {
		t.Fatal(e)
	}
	runtime.ReadMemStats(&after)
	runtime.GC()
	var steady runtime.MemStats
	runtime.ReadMemStats(&steady)
	t.Logf("MEASURE preprocess bytes=%d duration_ms=%.3f read_calls=%d heap_alloc_before=%d heap_alloc_after=%d heap_inuse_before=%d heap_inuse_after=%d sampled_peak_heap_alloc=%d sampled_peak_heap_inuse=%d steady_heap_alloc=%d total_alloc_delta=%d digest_bytes=%d", size, float64(elapsed.Microseconds())/1000, r.calls, before.HeapAlloc, after.HeapAlloc, before.HeapInuse, after.HeapInuse, r.peakAlloc, r.peakInuse, steady.HeapAlloc, after.TotalAlloc-before.TotalAlloc, len(p.Digest))
	start = time.Now()
	names, e := WriteSnapshotParts(context.Background(), f, p.Parts, t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	t.Logf("MEASURE snapshot bytes=%d duration_ms=%.3f parts=%d", size, float64(time.Since(start).Microseconds())/1000, len(names))
}
