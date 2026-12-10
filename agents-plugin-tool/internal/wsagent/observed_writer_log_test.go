package wsagent

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func observedWriterIO() map[string]int64 {
	out := map[string]int64{}
	for site, n := range wsstate.FileIOCounters() {
		if strings.Contains(site, "wslive/observed") {
			out[site[strings.LastIndexByte(site, ':')+1:]] += n
		}
	}
	return out
}

func TestObservedLiveWriterBurstUsesHeldLogAndCloses(t *testing.T) {
	dir := t.TempDir()
	w := newLiveWriter(dir, "burst-key", "pi", time.Now, io.Discard)
	t.Cleanup(w.closeSlot)
	before := observedWriterIO()
	for i := 0; i < 100; i++ {
		o := wslive.ModelObservation{ID: fmt.Sprintf("o%d", i), Model: fmt.Sprintf("m%d", i), Source: "pi.assistant", At: int64(i + 1)}
		w.applyQuiet(wslive.Event{Kind: wslive.KindStatus, Observed: &o})
		if i == 0 {
			after := observedWriterIO()
			for _, op := range []string{"mkdir_all", "open_file", "stat", "write"} {
				if delta := after[op] - before[op]; delta != 1 {
					t.Fatalf("first append %s=%d, want 1", op, delta)
				}
			}
			for _, op := range []string{"create_temp", "read_dir"} {
				if delta := after[op] - before[op]; delta != 0 {
					t.Fatalf("first append %s=%d, want 0", op, delta)
				}
			}
			before = after
		}
	}
	after := observedWriterIO()
	for _, op := range []string{"mkdir_all", "open_file", "stat", "create_temp", "read_dir", "write"} {
		want := int64(0)
		if op == "write" {
			want = 99
		}
		if delta := after[op] - before[op]; delta != want {
			t.Fatalf("99 warm observations %s=%d, want %d", op, delta, want)
		}
	}
	records, complete, err := wslive.ReadObservedFold(dir)
	if err != nil || !complete || len(records) != 100 {
		t.Fatalf("burst fold records=%d complete=%t err=%v", len(records), complete, err)
	}
	if got := w.st.Snapshot(0).Lead.Observed; got == nil || len(got.History) != 100 {
		t.Fatalf("burst did not change every fold: %+v", got)
	}
	before = observedWriterIO()
	w.closeSlot()
	after = observedWriterIO()
	if delta := after["close"] - before["close"]; delta != 1 {
		t.Fatalf("closeSlot closes=%d, want 1", delta)
	}
	w.closeSlot()
	if delta := observedWriterIO()["close"] - after["close"]; delta != 0 {
		t.Fatalf("repeated closeSlot closes=%d, want 0", delta)
	}
	t.Log("100 fold-changing observations: first=mkdir_all+open_file+stat+write; next 99=99 writes; closeSlot=1 close")
}

func TestObservedLiveWriterSeedRequiresCompleteSegments(t *testing.T) {
	t.Parallel()
	for _, broken := range []string{"", wslive.ObservedLogName, wslive.ObservedLogPreviousName} {
		t.Run("unreadable_"+broken, func(t *testing.T) {
			dir := t.TempDir()
			if broken != "" {
				// A directory at a segment path fails reads on Unix and Windows,
				// including when the test process can bypass permission bits.
				if err := os.Mkdir(filepath.Join(dir, broken), 0700); err != nil {
					t.Fatal(err)
				}
			} else if err := wslive.WriteObserved(dir, []wslive.ObservedRecord{{ModelObservation: wslive.ModelObservation{ID: "seed", Model: "m", Source: "pi.assistant", At: 1}}}); err != nil {
				t.Fatal(err)
			}
			w := newLiveWriter(dir, "seed-key", "pi", time.Now, io.Discard)
			defer w.closeSlot()
			if w.observedSeeded != (broken == "") {
				t.Fatalf("observedSeeded=%t for unreadable=%q", w.observedSeeded, broken)
			}
		})
	}
}
