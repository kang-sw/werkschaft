//go:build timing

package wsauditstore

import (
	"compress/gzip"
	"context"
	"io"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// These measurements describe the fixture operations, not an interactive
// archive read API. Run on Windows with the target scanner for release evidence.
func TestRetentionOperationMeasurements(t *testing.T) {
	s, first, _ := archiveSeed(t, nil)
	measure := func(name string, fn func()) {
		before := wsstate.FileIOCounters()
		start := time.Now()
		fn()
		elapsed := time.Since(start)
		delta := map[string]int64{}
		for key, n := range wsstate.FileIOCounters() {
			if d := n - before[key]; d != 0 {
				delta[key] = d
			}
		}
		t.Logf("%s %s: latency=%s file_ops=%v", runtime.GOOS, name, elapsed, delta)
	}
	measure("steady loaded append", func() {
		mustAppend(t, s, sourced("sess", 3, wsaudit.KindToolResult))
		flush(t, s)
	})
	measure("one sealed RAW freeze", func() { archiveFreeze(t, s, first.id) })
	measure("RAW search via View", func() {
		v, err := s.View(context.Background(), "sess")
		if err != nil || len(v.Events) != 2 {
			t.Fatalf("RAW view: %d events, %v", len(v.Events), err)
		}
		matches := 0
		for _, ev := range v.Events {
			if ev.Kind == wsaudit.KindToolResult {
				matches++
			}
		}
		if matches != 1 {
			t.Fatalf("RAW matches=%d", matches)
		}
	})
	seg := archiveEntry(t, s, first.id)
	measure("one cold archive streaming inspection", func() {
		f, err := openSegmentReader(filepath.Join(s.opts.ArchiveRoot, "sess", seg.archiveName))
		if err != nil {
			t.Fatal(err)
		}
		defer closeFile(f)
		gz, err := gzip.NewReader(retentionReader{f})
		if err != nil {
			t.Fatal(err)
		}
		defer gz.Close()
		if _, err := io.Copy(io.Discard, gz); err != nil {
			t.Fatal(err)
		}
	})
}
