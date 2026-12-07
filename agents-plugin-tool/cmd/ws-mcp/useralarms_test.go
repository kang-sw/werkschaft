package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsalarm"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type userAlarmRunnerFake struct {
	mu          sync.Mutex
	root, ring  string
	open        map[string]bool
	existsCalls int
	existsRead  chan struct{}
}

func (r *userAlarmRunnerFake) TopLevelLeadTarget(id string) (string, string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.root, r.ring, r.open[id]
}

func (r *userAlarmRunnerFake) Exists(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.existsCalls++
	if r.existsRead != nil {
		r.existsRead <- struct{}{}
	}
	return r.open[id]
}

type userAlarmBoardsFake struct {
	version, root, replyID string
	reads                  int
}

func (b *userAlarmBoardsFake) AuditVersion(root, replyID string) string {
	b.root, b.replyID = root, replyID
	b.reads++
	return b.version
}

func openUserAlarmsFixture(t *testing.T, dir string, r userAlarmRunner, b alarmBoardVersions, changed func(string)) *userAlarms {
	t.Helper()
	u, err := openUserAlarms(dir, r, b, changed, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := u.Close(); err != nil {
			t.Error(err)
		}
	})
	return u
}

func TestUserAlarmsFingerprintAndAdmission(t *testing.T) {
	dir := t.TempDir()
	r := &userAlarmRunnerFake{root: filepath.Join(dir, "worktree"), ring: filepath.Join(dir, "ring"), open: map[string]bool{"lead": true}}
	b := &userAlarmBoardsFake{version: "7:3"}
	u := openUserAlarmsFixture(t, dir, r, b, nil)
	if _, err := os.Stat(filepath.Join(dir, wsalarm.StoreName)); !os.IsNotExist(err) {
		t.Fatalf("fresh open touched SQLite: %v", err)
	}
	if r.existsCalls != 0 {
		t.Fatal("fresh open reconciled empty store")
	}
	if err := u.OpenHostedLead("worker"); !errors.Is(err, wsalarm.ErrNotHostedTopLevelLead) {
		t.Fatalf("worker admission: %v", err)
	}
	if _, _, _, err := u.Add("worker", "done"); !errors.Is(err, wsalarm.ErrNotHostedTopLevelLead) || b.reads != 0 {
		t.Fatalf("worker add consulted board: %v reads=%d", err, b.reads)
	}
	for i := 0; i < 10; i++ {
		if list, rev, err := u.List("lead"); err != nil || len(list) != 0 || rev != 0 {
			t.Fatalf("list: %v %d %v", list, rev, err)
		}
		u.Rev("lead")
		u.sessionForgotten("empty")
		u.fingerprint(r.root, r.ring, "lead")
	}
	if u.store.Ops() != 0 {
		t.Fatal("RAM reads touched SQLite")
	}
	if _, err := os.Stat(r.ring); !os.IsNotExist(err) {
		t.Fatalf("fingerprint opened missing ring: %v", err)
	}
	// An unpinned ring already on disk must still be omitted by the hot path.
	if err := wslive.AppendRing(r.ring, []wslive.RingEntry{{Kind: "reply", Text: "old history"}}); err != nil {
		t.Fatal(err)
	}
	if fp := u.fingerprint(r.root, r.ring, "lead"); fp.RingTailName != "" || fp.BoardVersion != b.version {
		t.Fatalf("unpinned fingerprint = %+v", fp)
	}
	unpin := wslive.PinRing(r.ring)
	defer func() {
		if err := unpin(); err != nil {
			t.Error(err)
		}
	}()
	if err := wslive.AppendRing(r.ring, []wslive.RingEntry{{Kind: "reply", Text: "new activity"}}); err != nil {
		t.Fatal(err)
	}
	tail, ok := wslive.ReadPinnedRingTail(r.ring, 1)
	if !ok || len(tail) != 1 {
		t.Fatal("ring not pinned")
	}
	a, _, rev, err := u.Add("lead", " done ")
	if err != nil || rev != 1 || a.Condition != "done" {
		t.Fatalf("add = %+v %d %v", a, rev, err)
	}
	fp, initialized := u.store.LastEvaluated("lead")
	if !initialized || fp.RingTailName != tail[0].Name || fp.BoardVersion != b.version || b.root != r.root || b.replyID != "lead" {
		t.Fatalf("baseline = %+v (%v), board = %+v", fp, initialized, b)
	}
	before := u.store.Ops()
	if _, _, err := u.List("lead"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := u.Cancel("lead", "missing"); err != nil {
		t.Fatal(err)
	}
	if removed, err := u.Disarm("lead", "missing"); removed || err != nil {
		t.Fatalf("unknown disarm = %v %v", removed, err)
	}
	if u.store.Ops() != before {
		t.Fatal("reads/unknown deletes touched SQLite")
	}
	if removed, err := u.Disarm("lead", a.ID); !removed || err != nil {
		t.Fatalf("disarm = %v %v", removed, err)
	}
	if u.Rev("lead") != 2 {
		t.Fatal("disarm revision did not advance")
	}
	if n, rev, err := u.CancelAll("lead"); n != 0 || rev != 2 || err != nil {
		t.Fatalf("cancel all = %d %d %v", n, rev, err)
	}
}

func TestUserAlarmsStartupReconcileAndForget(t *testing.T) {
	dir := t.TempDir()
	r := &userAlarmRunnerFake{open: map[string]bool{"lead": true, "closed": true}, existsRead: make(chan struct{}, 8)}
	u := openUserAlarmsFixture(t, dir, r, nil, nil)
	if _, _, _, err := u.Add("closed", "old"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := u.Add("lead", "kept"); err != nil {
		t.Fatal(err)
	}
	if err := u.Close(); err != nil {
		t.Fatal(err)
	}
	r.open["closed"] = false
	changed := make(chan struct{}, 8)
	u = openUserAlarmsFixture(t, dir, r, nil, func(string) { changed <- struct{}{} })
	if u.store.HasActive("closed") || !u.store.HasActive("lead") || u.store.Ops() != 2 || r.existsCalls != 2 {
		t.Fatalf("reconcile: sessions=%v ops=%d calls=%d", u.store.Sessions(), u.store.Ops(), r.existsCalls)
	}
	if _, initialized := u.store.LastEvaluated("lead"); initialized {
		t.Fatal("persisted RAM baseline")
	}
	// Drain the synchronous startup notifications before testing the async hook.
	<-changed
	<-r.existsRead
	<-r.existsRead
	u.sessionForgotten("lead")
	wstestutil.WaitSignal(t, "known lead checked without purge", r.existsRead)
	if !u.store.HasActive("lead") {
		t.Fatal("index-only removal purged a live lead")
	}
	r.mu.Lock()
	r.open["lead"] = false
	r.mu.Unlock()
	u.sessionForgotten("lead")
	wstestutil.WaitSignal(t, "forgotten lead checked", r.existsRead)
	wstestutil.WaitSignal(t, "forgotten alarm purge committed", changed)
	if u.store.HasActive("lead") || u.store.Ops() != 3 {
		t.Fatalf("forget: active=%v ops=%d", u.store.Sessions(), u.store.Ops())
	}
	before := u.store.Ops()
	u.sessionForgotten("lead")
	if u.store.Ops() != before {
		t.Fatal("empty forget wrote SQLite")
	}
}

func TestUserAlarmsHostBindingAndClose(t *testing.T) {
	var h userAlarmsHost
	h.sessionForgotten("unbound")
	h.close(io.Discard)
	r := &userAlarmRunnerFake{open: map[string]bool{"lead": true}}
	u := openUserAlarmsFixture(t, t.TempDir(), r, nil, nil)
	h.alarms.Store(u)
	if _, _, _, err := u.Add("lead", "done"); err != nil {
		t.Fatal(err)
	}
	h.close(io.Discard)
	h.close(io.Discard)
	if _, _, _, err := u.Add("lead", "later"); !errors.Is(err, wsalarm.ErrStoreClosed) {
		t.Fatalf("closed add = %v", err)
	}
}

func TestUserAlarmsForgetCancelsWatcher(t *testing.T) {
	for _, inflight := range []bool{false, true} {
		t.Run(map[bool]string{false: "debounce", true: "inflight"}[inflight], func(t *testing.T) {
			r := &userAlarmRunnerFake{open: map[string]bool{"lead": true}, existsRead: make(chan struct{}, 4)}
			changed := make(chan struct{}, 4)
			u := openUserAlarmsFixture(t, t.TempDir(), r, nil, func(string) { changed <- struct{}{} })
			a, _, _, err := u.Add("lead", "done")
			if err != nil {
				t.Fatal(err)
			}
			wstestutil.WaitSignal(t, "alarm added", changed)
			clock := &alarmE2EClock{now: time.Unix(0, 0)}
			entered, cancelled, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			calls, deliveries := 0, 0
			u.watcher = wsalarm.NewWatcher(wsalarm.WatcherOptions{
				Store: u.store, AfterFunc: clock.after,
				BoardVersion: func(string, string) string { return "new-evidence" },
				RunStage1: func(ctx context.Context, _, _, _, _, _ string, _ json.RawMessage) (string, error) {
					calls++
					close(entered)
					<-ctx.Done()
					close(cancelled)
					return `{"suspected":[{"alarm_id":"` + a.ID + `","urgency":"alarm","reason":"late","evidence":"late"}]}`, nil
				},
				DeliverCheck: func(string, uint64, string) error { deliveries++; return nil },
			})
			u.watcher.OnLeadIdle("lead", wsalarm.IdleSnapshot{})
			if clock.count() != 1 {
				t.Fatal("fixture did not reach debounce")
			}
			if inflight {
				go func() { clock.flush(); close(done) }()
				wstestutil.WaitSignal(t, "stage1 entered", entered)
			}
			// Losing only the index row is not enough to end a live lead.
			u.sessionForgotten("lead")
			wstestutil.WaitSignal(t, "live owner checked", r.existsRead)
			if !u.store.HasActive("lead") {
				t.Fatal("index-only removal purged live lead")
			}
			r.mu.Lock()
			r.open["lead"] = false
			r.mu.Unlock()
			u.sessionForgotten("lead")
			wstestutil.WaitSignal(t, "missing owner checked", r.existsRead)
			wstestutil.WaitSignal(t, "forgotten alarm purge committed", changed)
			if inflight {
				wstestutil.WaitSignal(t, "forgotten stage1 cancelled", cancelled)
				wstestutil.WaitSignal(t, "cancelled evaluation joined", done)
			} else {
				clock.mu.Lock()
				stopped := clock.timers[0].stopped
				clock.mu.Unlock()
				if !stopped {
					t.Fatal("forget did not stop debounce")
				}
				clock.flush() // force the cancelled callback through its stale guard
			}
			u.watcher.Close()
			wantCalls := 0
			if inflight {
				wantCalls = 1
			}
			if calls != wantCalls || deliveries != 0 || u.store.HasActive("lead") {
				t.Fatalf("calls=%d deliveries=%d active=%v", calls, deliveries, u.store.HasActive("lead"))
			}
		})
	}
}
