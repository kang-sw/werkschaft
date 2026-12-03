package wsagent

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsalarm"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type alarmWatcherIntegrationClock struct{ now atomic.Int64 }

func newAlarmWatcherIntegrationClock() *alarmWatcherIntegrationClock {
	c := &alarmWatcherIntegrationClock{}
	c.now.Store(time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC).UnixNano())
	return c
}

func (c *alarmWatcherIntegrationClock) Now() time.Time {
	return time.Unix(0, c.now.Load()).UTC()
}

type alarmWatcherIntegrationTimer struct {
	fn      func()
	stopped bool
}

type alarmWatcherIntegration struct {
	t       *testing.T
	h       *leadHarness
	store   *wsalarm.Store
	watcher *wsalarm.Watcher
	pool    *fakeSupervisorPool
	clock   *alarmWatcherIntegrationClock
	timers  []*alarmWatcherIntegrationTimer
	version atomic.Uint64
}

func newAlarmWatcherIntegration(t *testing.T, nativeCompaction bool) *alarmWatcherIntegration {
	t.Helper()
	h := newLeadHarness(t)
	if nativeCompaction {
		setNativeLeadCompaction(t, h)
	}
	reg := h.opts.Backends[BackendClaude]
	reg.Catalog = ClaudeCatalog()
	h.opts.Backends[BackendClaude] = reg

	clock := newAlarmWatcherIntegrationClock()
	store, err := wsalarm.Open(
		filepath.Join(t.TempDir(), wsalarm.StoreName),
		wsalarm.WithClock(clock.Now),
		wsalarm.WithIDGenerator(func() string { return fmt.Sprintf("alarm-%d", clock.now.Load()) }),
	)
	if err != nil {
		t.Fatalf("open alarm store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	f := &alarmWatcherIntegration{t: t, h: h, store: store, pool: newFakeSupervisorPool(), clock: clock}
	f.watcher = wsalarm.NewWatcher(wsalarm.WatcherOptions{
		Store: store,
		ReadRingTail: func(dir string, n int) ([]wslive.RingRecord, bool) {
			return wslive.ReadPinnedRingTail(dir, n)
		},
		BoardVersion: func(string, string) string {
			return strconv.FormatUint(f.version.Load(), 10)
		},
		ActiveChildren: func(id string) []wsalarm.ChildSummary {
			children := h.runner.ActiveChildrenSummary(id)
			out := make([]wsalarm.ChildSummary, 0, len(children))
			for _, child := range children {
				out = append(out, wsalarm.ChildSummary{ReplyID: child.ReplyID, Label: child.Label, State: child.State})
			}
			return out
		},
		HostedExecCount: func(id string) int {
			self, descendants := h.runner.BgExecCounts(id)
			return self + descendants
		},
		RunStage1: func(ctx context.Context, root, id, harness, prompt, system string, schema json.RawMessage) (string, error) {
			return h.runner.RunAlarmWatcher(ctx, f.pool, root, id, harness, prompt, system, schema)
		},
		DebounceDelay: wsalarm.DefaultDebounceDelay,
		Stage1Timeout: time.Minute,
		AfterFunc: func(d time.Duration, fn func()) func() {
			if d != wsalarm.DefaultDebounceDelay {
				t.Fatalf("alarm debounce delay = %v", d)
			}
			timer := &alarmWatcherIntegrationTimer{fn: fn}
			f.timers = append(f.timers, timer)
			return func() { timer.stopped = true }
		},
	})
	t.Cleanup(f.watcher.Close)

	h.opts.OnLeadBusy = f.watcher.OnLeadBusy
	h.opts.OnLeadTurnSettled = func(id string, snap LeadTurnSnapshot) {
		if !snap.AlarmCheckOnly && !snap.DaemonInternal {
			f.version.Add(1)
		}
		f.watcher.OnLeadTurnSettled(id, wsalarm.TurnSnapshot{
			AlarmCheckOnly: snap.AlarmCheckOnly,
			DaemonInternal: snap.DaemonInternal,
			TurnReply:      snap.TurnReply,
			RingDir:        snap.RingDir,
			Root:           snap.Root,
		})
	}
	h.opts.OnLeadIdle = func(id string, snap LeadIdleSnapshot) {
		f.watcher.OnLeadIdle(id, wsalarm.IdleSnapshot{
			AlarmCheckOnly: snap.AlarmCheckOnly,
			DaemonInternal: snap.DaemonInternal,
			TurnReply:      snap.TurnReply,
			RingDir:        snap.RingDir,
			Root:           snap.Root,
			Harness:        snap.Harness,
			ActivityGen:    snap.ActivityGen,
		})
	}
	h.opts.OnLeadClosed = f.watcher.OnLeadClosed
	h.start()
	return f
}

func (f *alarmWatcherIntegration) startLead() (string, string) {
	f.t.Helper()
	id, holder := f.h.runLead("initial lead turn")
	f.h.holders.out(holder, turnLines("sess-1", "initial", "initial reply")...)
	f.h.idle(id)
	return id, holder
}

func (f *alarmWatcherIntegration) currentFingerprint(id string) wsalarm.ActivityFingerprint {
	f.t.Helper()
	_, dir, ok := f.h.runner.TopLevelLeadTarget(id)
	if !ok {
		f.t.Fatal("lead is not resident")
	}
	fp := wsalarm.ActivityFingerprint{BoardVersion: strconv.FormatUint(f.version.Load(), 10)}
	if records, ok := wslive.ReadPinnedRingTail(dir, 1); ok && len(records) > 0 {
		fp.RingTailName = records[len(records)-1].Name
	}
	return fp
}

func (f *alarmWatcherIntegration) arm(id string) wsalarm.Alarm {
	f.t.Helper()
	a, _, _, err := f.store.Add(id, "all child completions are complete", f.currentFingerprint(id))
	if err != nil {
		f.t.Fatalf("arm alarm: %v", err)
	}
	return a
}

func (f *alarmWatcherIntegration) scriptEmptyStage1(n int) {
	f.t.Helper()
	for i := 0; i < n; i++ {
		f.pool.script("claude-small", supervisorPoolReply{text: `{"suspected":[]}`})
	}
}

func (f *alarmWatcherIntegration) completeRealTurn(id, holder, uuid, reply string) {
	f.t.Helper()
	f.h.send(id, "child completion "+uuid)
	f.h.holders.out(holder, turnLines("sess-1", uuid, reply)...)
	f.h.idle(id)
}

func (f *alarmWatcherIntegration) fireTimer(index int) {
	f.t.Helper()
	if index < 0 || index >= len(f.timers) {
		f.t.Fatalf("timer %d unavailable (have %d)", index, len(f.timers))
	}
	f.timers[index].fn()
}

func (f *alarmWatcherIntegration) fireStaleTimers(before int) {
	f.t.Helper()
	for i := 0; i < before; i++ {
		if !f.timers[i].stopped {
			f.t.Fatalf("timer %d was not invalidated", i)
		}
		f.fireTimer(i)
	}
}

func (f *alarmWatcherIntegration) finishManualCompaction(id, holder string) {
	f.t.Helper()
	resume := false
	if out := f.h.runner.Compact(f.h.record(id).WSKey, "", &resume); out.Status != "queued" {
		f.t.Fatalf("compact = %+v", out)
	}
	f.h.runner.conv(id).do(func() {})
	compactBoundary(f.h, id, holder)
	f.h.idle(id)
}

func TestAlarmWatcherIntegration(t *testing.T) {
	t.Run("five child completion turns coalesce to one stage1", func(t *testing.T) {
		f := newAlarmWatcherIntegration(t, false)
		id, holder := f.startLead()
		f.arm(id)
		f.scriptEmptyStage1(1)
		for i := 0; i < 5; i++ {
			f.completeRealTurn(id, holder, fmt.Sprintf("child-%d", i), "child completion settled")
		}
		if len(f.timers) != 5 {
			t.Fatalf("captured timers = %d, want 5", len(f.timers))
		}
		f.fireStaleTimers(4)
		if got := len(f.pool.requests()); got != 0 {
			t.Fatalf("stale timers started %d stage1 calls", got)
		}
		f.fireTimer(4)
		if got := len(f.pool.requests()); got != 1 {
			t.Fatalf("stage1 calls = %d, want 1", got)
		}
	})

	t.Run("daemon internal compaction inside debounce preserves pending", func(t *testing.T) {
		f := newAlarmWatcherIntegration(t, true)
		id, holder := f.startLead()
		f.arm(id)
		f.completeRealTurn(id, holder, "real-before-compaction", "real activity")
		if len(f.timers) != 1 || !f.store.EvalPending(id) {
			t.Fatalf("before compaction timers=%d pending=%v", len(f.timers), f.store.EvalPending(id))
		}
		f.finishManualCompaction(id, holder)
		if len(f.timers) != 2 || !f.store.EvalPending(id) {
			t.Fatalf("after compaction timers=%d pending=%v", len(f.timers), f.store.EvalPending(id))
		}
		f.fireStaleTimers(1)
		f.scriptEmptyStage1(1)
		f.fireTimer(1)
		if got := len(f.pool.requests()); got != 1 {
			t.Fatalf("stage1 calls = %d, want 1", got)
		}
	})

	t.Run("queued compaction skips idle and settled preserves pending", func(t *testing.T) {
		f := newAlarmWatcherIntegration(t, true)
		id, holder := f.startLead()
		f.arm(id)
		f.h.send(id, "real activity with queued compaction")
		resume := false
		if out := f.h.runner.Compact(f.h.record(id).WSKey, "", &resume); out.Status != "queued" {
			t.Fatalf("queued compact = %+v", out)
		}
		f.h.holders.out(holder, turnLines("sess-1", "queued-real", "real activity settled")...)
		f.h.sync(id, holder)
		if f.store.EvalPending(id) == false {
			t.Fatal("real settled turn did not preserve pending activity")
		}
		if len(f.timers) != 0 {
			t.Fatalf("idle hook ran before queued compaction: %d timers", len(f.timers))
		}
		compactBoundary(f.h, id, holder)
		f.h.idle(id)
		if len(f.timers) != 1 || !f.store.EvalPending(id) {
			t.Fatalf("after queued compaction timers=%d pending=%v", len(f.timers), f.store.EvalPending(id))
		}
		f.scriptEmptyStage1(1)
		f.fireTimer(0)
		if got := len(f.pool.requests()); got != 1 {
			t.Fatalf("stage1 calls = %d, want 1", got)
		}
	})

	t.Run("standalone daemon internal turn with no pending does not evaluate", func(t *testing.T) {
		f := newAlarmWatcherIntegration(t, true)
		id, holder := f.startLead()
		f.arm(id)
		f.finishManualCompaction(id, holder)
		if len(f.timers) != 0 {
			t.Fatalf("standalone internal timers = %d, want 0", len(f.timers))
		}
		if got := len(f.pool.requests()); got != 0 {
			t.Fatalf("standalone internal stage1 calls = %d, want 0", got)
		}
	})

	t.Run("runner close cancels timers and purges alarms", func(t *testing.T) {
		f := newAlarmWatcherIntegration(t, false)
		id, holder := f.startLead()
		f.arm(id)
		f.completeRealTurn(id, holder, "close-me", "pending close")
		if len(f.timers) != 1 {
			t.Fatalf("captured timers = %d, want 1", len(f.timers))
		}
		if _, err := f.h.runner.CloseConversation(id); err != nil {
			t.Fatalf("close conversation: %v", err)
		}
		if !f.timers[0].stopped {
			t.Fatal("runner close did not invalidate debounce timer")
		}
		f.fireTimer(0)
		if got := len(f.pool.requests()); got != 0 {
			t.Fatalf("late close timer started %d stage1 calls", got)
		}
		wstestutil.WaitFor(t, 5*time.Second, "closed runner alarm purge", func() (bool, string) {
			return !f.store.HasActive(id), fmt.Sprintf("active=%v", f.store.HasActive(id))
		})
	})
}
