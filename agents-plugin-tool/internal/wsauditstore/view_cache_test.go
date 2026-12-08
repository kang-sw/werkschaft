package wsauditstore

import (
	"context"
	"fmt"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"os"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

func TestViewReadCache(t *testing.T) {
	s, _ := openTest(t, t.TempDir(), nil)
	for i := uint64(1); i <= 500; i++ {
		ev := sourced("sess", i, wsaudit.KindToolCall)
		ev.Meta = map[string]any{"nested": map[string]any{"x": "original"}}
		mustAppend(t, s, ev)
	}
	flush(t, s)
	orig := readRecord
	var reads atomic.Int64
	readRecord = func(f *os.File, p []byte, off int64) (int, error) { reads.Add(1); return orig(f, p, off) }
	t.Cleanup(func() { readRecord = orig })
	first := view(t, s, "sess")
	if len(first.Events) != 500 || reads.Load() != 1 {
		t.Fatalf("cold events=%d reads=%d", len(first.Events), reads.Load())
	}
	t.Logf("500 contiguous events: before=500 ReadAt calls; after=%d", reads.Load())
	reads.Store(0)
	for i := 0; i < 5; i++ {
		got := view(t, s, "sess")
		if !reflect.DeepEqual(first, got) {
			t.Fatal("cached view differs")
		}
		got.Events[0].ID = "corrupt"
		got.Events[0].Meta["nested"].(map[string]any)["x"] = "corrupt"
	}
	if reads.Load() != 0 {
		t.Fatalf("unchanged polls read %d times", reads.Load())
	}
	t.Log("5 unchanged polls: after=0 ReadAt calls, no decode path")
	mustAppend(t, s, sourced("sess", 501, wsaudit.KindToolCall))
	flush(t, s)
	if got := view(t, s, "sess"); len(got.Events) != 501 {
		t.Fatal("stale cache after append")
	}
	r := s.sessions["sess"].view.Load()
	if r.cached == nil {
		t.Fatal("fixture cache missing")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if r.cached != nil {
		t.Fatal("close retained cache")
	}
}

func TestViewCacheLifecycle(t *testing.T) {
	for _, action := range []string{"idle", "delete"} {
		t.Run(action, func(t *testing.T) {
			clock := &fakeClock{now: time.Now()}
			s, _ := openTest(t, t.TempDir(), func(o *Options) { o.Now = clock.Now; o.IdleCheckInterval = -1 })
			mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolCall))
			flush(t, s)
			_ = view(t, s, "sess")
			r := s.sessions["sess"].view.Load()
			if r.cached == nil {
				t.Fatal("cache missing")
			}
			var err error
			if action == "idle" {
				clock.Advance(DefaultIdleTTL + time.Minute)
				err = s.UnloadIdle(context.Background())
			} else {
				err = s.DeleteSession(context.Background(), "sess")
			}
			if err != nil {
				t.Fatal(err)
			}
			if r.cached != nil {
				t.Fatal("retired ring retained cached memory")
			}
		})
	}
}

func TestViewCacheStoreBound(t *testing.T) {
	s, _ := openTest(t, t.TempDir(), nil)
	for i := 0; i < 12; i++ {
		session := fmt.Sprintf("sess-%d", i)
		s.PinCapture(session)
		mustAppend(t, s, sourced(session, 1, wsaudit.KindToolCall))
	}
	flush(t, s)
	for i := 0; i < 12; i++ {
		_ = view(t, s, fmt.Sprintf("sess-%d", i))
	}
	if n := s.viewCacheSlots.Load(); n != coldViews {
		t.Fatalf("cached %d snapshots, want %d", n, coldViews)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if n := s.viewCacheSlots.Load(); n != 0 {
		t.Fatalf("close retained %d cache slots", n)
	}
}
