package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func observedIntakeIO() map[string]int64 {
	out := map[string]int64{}
	for site, n := range wsstate.FileIOCounters() {
		if strings.Contains(site, "wslive/observed") {
			out[site[strings.LastIndexByte(site, ':')+1:]] += n
		}
	}
	return out
}

func TestObservedIntakeBurstUsesHeldLog(t *testing.T) {
	f := newLiveFixture(t, true)
	fastLive(t, time.Hour)
	t.Cleanup(f.server.live.close)
	directIntake(t, f.server, f.keyA, map[string]any{"kind": "reset"})
	before := observedIntakeIO()
	for i := 0; i < 100; i++ {
		directIntake(t, f.server, f.keyA, map[string]any{"kind": "status", "observed": map[string]any{
			"id": fmt.Sprintf("o%d", i), "model": fmt.Sprintf("m%d", i), "source": "pi.assistant", "at": i + 1,
		}})
		if i == 0 {
			after := observedIntakeIO()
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
	after := observedIntakeIO()
	for _, op := range []string{"mkdir_all", "open_file", "stat", "create_temp", "read_dir", "write"} {
		want := int64(0)
		if op == "write" {
			want = 99
		}
		if delta := after[op] - before[op]; delta != want {
			t.Fatalf("99 warm intake observations %s=%d, want %d", op, delta, want)
		}
	}
	ls := f.server.live.existing(f.keyA)
	ls.mu.Lock()
	fold := ls.state.Snapshot(0).Lead.Observed
	ls.mu.Unlock()
	if fold == nil || len(fold.History) != 100 {
		t.Fatalf("burst did not change every fold: %+v", fold)
	}
	records, complete, err := wslive.ReadObservedFold(ls.dir)
	if err != nil || !complete || len(records) != 100 {
		t.Fatalf("burst persisted %d records complete=%t err=%v", len(records), complete, err)
	}
	t.Log("100 fold-changing intake calls: first=mkdir_all+open_file+stat+write; next 99=99 writes")
}

type observedFoldHost struct{ slot *observedFoldSlot }
type observedFoldSlot struct {
	fakeHostedSlot
	folds int
}

func (h observedFoldHost) OpenHostedSlot(string) (wsdashboard.HostedSlot, bool) {
	return h.slot, true
}
func (s *observedFoldSlot) FoldsObserved() { s.folds++ }

func TestHostedObservedSeedRequiresCompleteSegments(t *testing.T) {
	t.Parallel()

	for _, broken := range []string{"", wslive.ObservedLogName, wslive.ObservedLogPreviousName} {
		t.Run("unreadable_"+broken, func(t *testing.T) {
			dir := t.TempDir()
			if broken != "" {
				if err := os.Mkdir(filepath.Join(dir, broken), 0700); err != nil {
					t.Fatal(err)
				}
			} else if err := wslive.WriteObserved(dir, []wslive.ObservedRecord{{ModelObservation: wslive.ModelObservation{ID: "seed", Model: "m", Source: "pi.assistant", At: 1}}}); err != nil {
				t.Fatal(err)
			}
			slot := &observedFoldSlot{}
			h := &liveHub{host: observedFoldHost{slot}}
			ls, _ := h.session("seed-key", dir, "", func() {}, func() bool { return true }, func(string, map[string]any) {})
			defer ls.stop()
			want := 0
			if broken == "" {
				want = 1
			}
			if slot.folds != want {
				t.Fatalf("FoldsObserved calls=%d, want %d for unreadable=%q", slot.folds, want, broken)
			}
		})
	}
}

func TestObservedLiveSessionStopAndFinishCloseLog(t *testing.T) {
	for _, how := range []string{"stop", "finish", "hosted_finish"} {
		t.Run(how, func(t *testing.T) {
			h := &liveHub{}
			if how == "hosted_finish" {
				h.host = observedFoldHost{&observedFoldSlot{}}
			}
			ls, _ := h.session("close-key", t.TempDir(), "", func() {}, func() bool { return true }, func(string, map[string]any) {})
			record := wslive.ObservedRecord{ModelObservation: wslive.ModelObservation{ID: "one", Model: "m", Source: "pi.assistant", At: 1}}
			if err := ls.observedLog.Append([]wslive.ObservedRecord{record}); err != nil {
				t.Fatal(err)
			}
			before := observedIntakeIO()
			if how == "stop" {
				ls.stop()
			} else {
				ls.finish()
			}
			after := observedIntakeIO()
			if delta := after["close"] - before["close"]; delta != 1 {
				t.Fatalf("%s closes=%d, want 1", how, delta)
			}
			ls.stop()
			if delta := observedIntakeIO()["close"] - after["close"]; delta != 0 {
				t.Fatalf("repeated stop closes=%d, want 0", delta)
			}
		})
	}
}

// Hold the same admission lock as intake after it releases mu and before Append.
func TestObservedTeardownDrainsAdmittedAppend(t *testing.T) {
	for _, how := range []string{"stop", "finish", "hosted_finish"} {
		t.Run(how, func(t *testing.T) {
			h := &liveHub{}
			if how == "hosted_finish" {
				h.host = observedFoldHost{&observedFoldSlot{}}
			}
			ls, _ := h.session("drain-key", t.TempDir(), "", func() {}, func() bool { return true }, func(string, map[string]any) {})
			ls.mu.Lock()
			ls.ringMu.Lock()
			ls.mu.Unlock()
			done := make(chan struct{})
			go func() {
				defer close(done)
				if how == "stop" {
					ls.stop()
				} else {
					ls.finish()
				}
			}()
			// Once halt has published stopped, no new append can be admitted.
			wstestutil.Wait(t, "teardown halted", func() (bool, string) { return ls.isStopped(), "waiting for halt" })
			record := wslive.ObservedRecord{ModelObservation: wslive.ModelObservation{ID: "admitted", Model: "m", Source: "pi.assistant", At: 1}}
			err := ls.observedLog.Append([]wslive.ObservedRecord{record})
			ls.ringMu.Unlock()
			wstestutil.WaitSignal(t, "teardown completed", done)
			if err != nil {
				t.Fatal(err)
			}
			before := observedIntakeIO()
			ls.stop()
			if delta := observedIntakeIO()["close"] - before["close"]; delta != 0 {
				t.Fatalf("admitted append reopened handle after teardown: closes=%d", delta)
			}
			records, complete, err := wslive.ReadObservedFold(ls.dir)
			if err != nil || !complete || len(records) != 1 {
				t.Fatalf("records=%v complete=%t err=%v", records, complete, err)
			}
		})
	}
}
