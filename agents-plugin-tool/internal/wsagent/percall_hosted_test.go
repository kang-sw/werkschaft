package wsagent

import (
	"encoding/json"
	"io"
	"os"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func perCallHostedWriter(t *testing.T) *liveWriter {
	t.Helper()
	w := newLiveWriter(t.TempDir(), "hosted-key", "codex", func() time.Time { return time.UnixMilli(1000) }, io.Discard)
	w.setSlot(&cacheSlot{cache: &wsdashboard.SnapshotCache{}, dir: w.dir})
	t.Cleanup(w.stopStreamTimer)
	return w
}

func perCallHostedApply(t *testing.T, w *liveWriter, events []Event) {
	t.Helper()
	for _, ev := range events {
		if ev.Live == nil {
			t.Fatalf("missing live event: %+v", ev)
		}
		if !w.apply(*ev.Live) {
			t.Fatalf("live event did not apply: %+v", ev.Live)
		}
	}
}

func perCallHostedRing(t *testing.T, w *liveWriter) []wslive.RingRecord {
	t.Helper()
	records, err := wslive.ReadRingRecords(wslive.RingDir(w.dir))
	if err != nil {
		t.Fatal(err)
	}
	return records
}

func perCallHostedCall(t *testing.T, record wslive.RingRecord, id string) *wslive.ToolSummary {
	t.Helper()
	s := record.Tools
	if record.Kind != wslive.RingTools || s == nil || s.Calls != 1 || len(s.Batches) != 1 || s.Batches[0].Calls != 1 || len(s.Batches[0].CallArgs) != 1 || s.Batches[0].CallArgs[0].ID != wsaudit.NormalizeID(id) {
		t.Fatalf("want one call %q, got %+v", id, record)
	}
	return s
}

func TestPerCallHostedTrackerRunningCalls(t *testing.T) {
	t.Parallel()
	for _, failed := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "failure"}[failed], func(t *testing.T) {
			tracker := batchTracker{epoch: "wire", callIDs: true}
			tracker.addCall("batch", "call first/raw", "Read", "a.go", 4, 100)
			tracker.addCall("batch", "call second/raw", "Grep", "needle", 6, 120)
			usage := wslive.TokenUsage{Input: 12, Output: 8}
			tracker.setUsage("batch", &usage)
			events := tracker.endCall("call first/raw", failed, 9, 200)
			if len(events) != 1 || events[0].Live == nil || len(events[0].Live.Batches) != 1 {
				t.Fatalf("completion events = %+v", events)
			}
			raw := events[0].Live.Batches[0]
			var batch wireBatch
			if err := json.Unmarshal(raw, &batch); err != nil {
				t.Fatal(err)
			}
			if batch.Running == nil || batch.Running.ToolName != "Grep" || batch.Running.Done != 1 || batch.EndedAt != nil || len(batch.Calls) != 2 || batch.Usage == nil || *batch.Usage != usage {
				t.Fatalf("running batch lost calls or usage: %s", raw)
			}
			first, second := batch.Calls[0], batch.Calls[1]
			if first.ID != wsaudit.NormalizeID("call first/raw") || first.Name != "Read" || first.EndedAt != 200 || first.Failed != failed || first.InBytes != 4 || first.OutBytes != 9 || first.ArgsPreview != "a.go" {
				t.Fatalf("finished call = %+v", first)
			}
			if second.ID != wsaudit.NormalizeID("call second/raw") || second.Name != "Grep" || second.EndedAt != 0 || second.Failed || second.ArgsPreview != "needle" || batch.Failed != map[bool]int{false: 0, true: 1}[failed] {
				t.Fatalf("in-flight call = %+v, batch failed = %d", second, batch.Failed)
			}
			var wire struct{ Calls []map[string]json.RawMessage }
			if err := json.Unmarshal(raw, &wire); err != nil {
				t.Fatal(err)
			}
			if _, present := wire.Calls[1]["endedAt"]; present {
				t.Fatalf("in-flight call carries endedAt: %s", raw)
			}
		})
	}
}

func TestPerCallHostedLiveWriterUsage(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"before", "late", "updated"} {
		t.Run(mode, func(t *testing.T) {
			w := perCallHostedWriter(t)
			tracker := batchTracker{epoch: "usage", callIDs: true}
			perCallHostedApply(t, w, tracker.addCall("batch", "first", "Read", "a.go", 4, 100))
			perCallHostedApply(t, w, tracker.addCall("batch", "second", "Grep", "needle", 6, 120))
			want := wslive.TokenUsage{Input: 12, Output: 8, CacheRead: 20, CacheWrite: 3}
			if mode != "late" {
				u := want
				if mode == "updated" {
					u.Output = 2
				}
				perCallHostedApply(t, w, tracker.setUsage("batch", &u))
			}
			perCallHostedApply(t, w, tracker.endCall("first", false, 9, 200))
			records := perCallHostedRing(t, w)
			if len(records) != 1 {
				t.Fatalf("first completion must persist immediately: %+v", records)
			}
			first := perCallHostedCall(t, records[0], "first")
			if first.DurationMs != 100 || first.InBytes != 4 || first.OutBytes != 9 {
				t.Fatalf("first call span/bytes = %+v", first)
			}
			gap := w.st.Snapshot(250).Lead.ToolGap
			if gap == nil || gap.Calls != 1 || len(gap.Batches) != 1 || len(gap.Batches[0].CallArgs) != 1 || gap.Batches[0].CallArgs[0].ID != "second" {
				t.Fatalf("only the second call may remain in flight: %+v", gap)
			}
			if mode != "before" {
				perCallHostedApply(t, w, tracker.setUsage("batch", &want))
				if got := perCallHostedRing(t, w); len(got) != 1 {
					t.Fatalf("usage on an open batch emitted a duplicate: %+v", got)
				}
			}
			end := tracker.endCall("second", true, 11, 300)
			perCallHostedApply(t, w, end)
			perCallHostedApply(t, w, end) // Whole batch redelivery must be idempotent.
			records = perCallHostedRing(t, w)
			if len(records) != 2 {
				t.Fatalf("second completion must emit only the second call: %+v", records)
			}
			second := perCallHostedCall(t, records[1], "second")
			if second.Failed != 1 || second.DurationMs != 180 || second.InBytes != 6 || second.OutBytes != 11 || w.st.Snapshot(350).Lead.ToolGap != nil {
				t.Fatalf("second completion = %+v", second)
			}
			var total wslive.TokenUsage
			for _, record := range records {
				u := record.Tools.Usage
				if !reflect.DeepEqual(u, record.Tools.Batches[0].Usage) {
					t.Fatalf("summary/batch usage differ: %+v", record.Tools)
				}
				if u != nil {
					total.Input += u.Input
					total.Output += u.Output
					total.CacheRead += u.CacheRead
					total.CacheWrite += u.CacheWrite
				}
			}
			if total != want {
				t.Fatalf("batch usage charged more than once: %+v, want %+v", total, want)
			}
		})
	}
}

func TestPerCallHostedStartupSeedsRetainedIDs(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"disk", "pinned", "no-snapshot"} {
		t.Run(mode, func(t *testing.T) {
			w := perCallHostedWriter(t)
			tracker := batchTracker{epoch: "old", callIDs: true}
			perCallHostedApply(t, w, tracker.addCall("batch", "retained X/raw", "Read", "a.go", 0, 100))
			perCallHostedApply(t, w, tracker.endCall("retained X/raw", false, 0, 200))
			if mode == "pinned" {
				unpin := wslive.PinRing(wslive.RingDir(w.dir))
				t.Cleanup(func() {
					if err := unpin(); err != nil {
						t.Error(err)
					}
				})
				// Pinning is lazy; load the retained records so this case takes
				// newLiveWriter's RAM-only seeding branch rather than its fallback.
				perCallHostedRing(t, w)
				if retained, ok := wslive.ReadPinnedRingTail(wslive.RingDir(w.dir), wslive.RingHistoryCap); !ok || len(retained) != 1 {
					t.Fatalf("pinned tail not loaded: ok=%v, records=%+v", ok, retained)
				}
			}
			if mode == "no-snapshot" {
				// The retained ring must seed IDs even if its checkpoint is lost.
				if err := os.Remove(wslive.SnapshotPath(w.dir)); err != nil {
					t.Fatal(err)
				}
			}
			restarted := newLiveWriter(w.dir, "hosted-key", "codex", w.now, io.Discard)
			t.Cleanup(restarted.stopStreamTimer)
			tracker = batchTracker{epoch: "new", callIDs: true}
			perCallHostedApply(t, restarted, tracker.addCall("replayed", "retained X/raw", "Read", "a.go", 0, 100))
			perCallHostedApply(t, restarted, tracker.endCall("retained X/raw", false, 0, 200))
			if got := perCallHostedRing(t, restarted); len(got) != 1 {
				t.Fatalf("restart re-emitted a retained call: %+v", got)
			}
			perCallHostedApply(t, restarted, tracker.addCall("fresh", "fresh", "Read", "b.go", 0, 300))
			perCallHostedApply(t, restarted, tracker.endCall("fresh", false, 0, 400))
			got := perCallHostedRing(t, restarted)
			if len(got) != 2 {
				t.Fatalf("fresh call lost after seeding: %+v", got)
			}
			perCallHostedCall(t, got[0], "retained X/raw")
			perCallHostedCall(t, got[1], "fresh")
		})
	}
}

func TestPerCallHostedQuietReplayAppendsNothing(t *testing.T) {
	t.Parallel()
	w := perCallHostedWriter(t)
	appends := 0
	w.appendRing = func(_ string, entries []wslive.RingEntry) (int, error) { appends++; return len(entries), nil }
	tracker := batchTracker{epoch: "quiet", callIDs: true}
	quiet := func(events []Event) {
		for _, ev := range events {
			w.applyQuiet(*ev.Live)
		}
	}
	w.applyQuiet(wslive.Event{Kind: wslive.KindTurnStart, At: 50})
	quiet(tracker.addCall("batch", "first", "Read", "a.go", 0, 100))
	quiet(tracker.addCall("batch", "second", "Grep", "needle", 0, 120))
	quiet(tracker.endCall("first", false, 0, 200))
	quiet(tracker.endCall("second", false, 0, 300))
	w.applyQuiet(wslive.Event{Kind: wslive.KindTurnEnd, At: 350})
	if appends != 0 || len(w.st.FlushTools()) != 0 || len(perCallHostedRing(t, w)) != 0 {
		t.Fatalf("quiet replay appended or retained ring entries: %d appends", appends)
	}
	// A live redelivery after quiet replay must not resurrect its completions.
	perCallHostedApply(t, w, []Event{{Live: &wslive.Event{Kind: wslive.KindTurnEnd, At: 400}}})
	if appends != 0 {
		t.Fatalf("quiet replay leaked into a later live event: %d appends", appends)
	}
}

func TestPerCallHostedAppliedCompletionPrecedesExternalAppend(t *testing.T) {
	t.Parallel()
	wb, ok := wslive.NewWhiteboardEffects([]wswhiteboard.Effect{{Kind: "topic", Topic: "work", Field: "body", After: "changed"}})
	if !ok {
		t.Fatal("missing whiteboard effect fixture")
	}
	for _, entry := range []wslive.RingEntry{{Kind: wslive.RingMail, Text: "incoming mail"}, wb} {
		t.Run(entry.Kind, func(t *testing.T) {
			w := perCallHostedWriter(t)
			var owner sync.Mutex
			owned := false
			w.owner = func() (func(), bool) {
				owner.Lock()
				owned = true
				return func() { owned = false; owner.Unlock() }, true
			}
			appends := 0
			w.appendRing = func(dir string, entries []wslive.RingEntry) (int, error) {
				if !owned {
					t.Error("completion append escaped the hosted ownership fence")
				}
				appends++
				return wslive.AppendRingN(dir, entries)
			}
			tracker := batchTracker{epoch: "ordering", callIDs: true}
			perCallHostedApply(t, w, tracker.addCall("batch", "first", "Read", "a.go", 0, 100))
			perCallHostedApply(t, w, tracker.addCall("batch", "second", "Grep", "needle", 0, 120))
			perCallHostedApply(t, w, tracker.endCall("first", false, 0, 200))
			got := perCallHostedRing(t, w)
			if appends != 1 || len(got) != 1 {
				t.Fatalf("apply returned before its synchronous append: %d appends, %+v", appends, got)
			}
			perCallHostedCall(t, got[0], "first")
			// Hosted external appends share the process-local ordering fence.
			// MCP imports wsagent, so exercise the shared fence here and the
			// actual handler branches in MCP tests.
			done := make(chan struct{})
			errCh := make(chan error, 1)
			go func() {
				defer close(done)
				release := wslive.LockRingOrder(wslive.RingDir(w.dir))
				defer release()
				errCh <- wslive.AppendRing(wslive.RingDir(w.dir), []wslive.RingEntry{entry})
			}()
			t.Cleanup(func() { <-done })
			wstestutil.WaitSignal(t, "external ring append completed", done)
			if err := <-errCh; err != nil {
				t.Fatal(err)
			}
			got = perCallHostedRing(t, w)
			if len(got) != 2 || got[1].Kind != entry.Kind {
				t.Fatalf("applied call must precede external append: %+v", got)
			}
			perCallHostedCall(t, got[0], "first")
			end := tracker.endCall("second", false, 0, 300)
			perCallHostedApply(t, w, end)
			perCallHostedApply(t, w, end)
			got = perCallHostedRing(t, w)
			if appends != 2 || len(got) != 3 || got[1].Kind != entry.Kind {
				t.Fatalf("batch end duplicated/reordered the first completion: %+v", got)
			}
			perCallHostedCall(t, got[0], "first")
			perCallHostedCall(t, got[2], "second")
		})
	}
}
