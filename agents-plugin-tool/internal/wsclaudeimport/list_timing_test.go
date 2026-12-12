//go:build timing

package wsclaudeimport

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestTimingTranscriptActions(t *testing.T) {
	d := isolated(t)
	for i := 0; i < 500; i++ {
		p := filepath.Join(d, fmt.Sprintf("%08d.jsonl", i))
		prompt := "ordinary prompt"
		if i%10 == 0 {
			prompt = "needle prompt"
		}
		writeRecord(t, p, prompt, d)
		f, e := os.OpenFile(p, os.O_WRONLY|os.O_APPEND, 0600)
		if e != nil {
			t.Fatal(e)
		}
		size := (i % 15) * 1024
		if i%100 == 0 {
			size = 3 << 20
		}
		line := `{"type":"system","padding":"` + strings.Repeat("x", 1000) + `"}` + "\n"
		for n := 0; n < size; n += len(line) {
			if _, e = f.WriteString(line); e != nil {
				t.Fatal(e)
			}
		}
		if e = f.Close(); e != nil {
			t.Fatal(e)
		}
	}
	big := filepath.Join(d, "large-preview.jsonl")
	f, e := os.Create(big)
	if e != nil {
		t.Fatal(e)
	}
	line := `{"type":"assistant","message":{"content":[{"type":"text","text":"` + strings.Repeat("y", 4000) + `"}]}}` + "\n"
	for n := 0; n < 50<<20; n += len(line) {
		if _, e = f.WriteString(line); e != nil {
			t.Fatal(e)
		}
	}
	f.Close()
	c := countIO(t)
	l := NewLister(ListerOptions{})
	req := ListRequest{SourceDirs: []string{d}}
	var before, after, peak runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	action := func(name string, fn func()) {
		c.opens = 0
		c.dirs = 0
		c.infos = 0
		c.readBytes = 0
		start := time.Now()
		fn()
		elapsed := time.Since(start)
		runtime.ReadMemStats(&after)
		if after.HeapAlloc > peak.HeapAlloc {
			peak = after
		}
		t.Logf("%s latency=%s opens=%d readdir=%d info=%d read_bytes=%d heap_alloc=%d total_alloc=%d", name, elapsed, c.opens, c.dirs, c.infos, c.readBytes, after.HeapAlloc, after.TotalAlloc)
	}
	action("cold-list", func() {
		if _, e := l.List(context.Background(), req); e != nil {
			t.Fatal(e)
		}
	})
	action("warm-list", func() {
		if _, e := l.List(context.Background(), req); e != nil {
			t.Fatal(e)
		}
	})
	action("cold-search", func() {
		req.Query = "needle"
		if _, e := l.List(context.Background(), req); e != nil {
			t.Fatal(e)
		}
	})
	action("preview-50MiB", func() {
		r, e := Preview(big)
		if e != nil || r.PreviewBytes > PreviewTailBytes {
			t.Fatal(r, e)
		}
	})
	runtime.GC()
	runtime.ReadMemStats(&after)
	t.Logf("cache=%+v heap_before=%d sampled_peak=%d steady=%d total_alloc_delta=%d", l.CacheStats(), before.HeapAlloc, peak.HeapAlloc, after.HeapAlloc, after.TotalAlloc-before.TotalAlloc)
}
