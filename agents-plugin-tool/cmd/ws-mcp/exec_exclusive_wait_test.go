package main

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestExclusiveWaitNotifyBridge(t *testing.T) {
	for _, terminal := range []struct{ suffix, body string }{
		{"exit", "[ws exec] exec_queued exited with code 0."},
		{"stopped-by-user", "[ws exec] exec_queued was stopped after 2h."},
	} {
		t.Run(terminal.suffix, func(t *testing.T) {
			f := newAlarmE2E(t)
			owner, err := f.runner.ExecOwner(f.id)
			if err != nil {
				t.Fatal(err)
			}
			const event = "exec:exec_queued:exclusive-wait-nudge:"
			const advice = "\nNon-exclusive active: 1, non-exclusive queued: 2, exclusive ahead: 0. Use ws/exec.stop and resubmit without exclusive: true."
			calls := 0
			s := execSessions{r: f.runner, notice: func(id, job, body string) string {
				calls++
				if id != f.id || job != "exec_queued" || body != terminal.body {
					t.Errorf("unexpected rewrite of %q / %q / %q", id, job, body)
				}
				return "enriched\n" + body
			}}
			deliver := func(key, text string) string {
				t.Helper()
				if out, err := s.Notify(f.id, owner.Gen, key, text); err != nil || out != execjob.NoticeAccepted {
					t.Fatalf("Notify(%q) = %v, %v", key, out, err)
				}
				alarmE2EReceive(t, "lead wakes", f.busy)
				sent := alarmE2EReceive(t, "notice reaches the harness", f.sends)
				f.finish("seen", true)
				return sent
			}
			for _, step := range []struct{ n, elapsed string }{{"3", "95m"}, {"4", "120m"}} {
				body := "[ws exec] exec_queued is still queued after " + step.elapsed + "." + advice
				text := deliver(event+step.n, body)
				msgs, ok := wsinbox.ParseUserMessages(text)
				if calls != 0 || !ok || len(msgs) != 1 || msgs[0].At == "" || msgs[0].Text != body {
					t.Fatalf("step %s: rewrites=%d, input=%q", step.n, calls, text)
				}
				if out, err := s.Notify(f.id, owner.Gen, event+step.n, "updated counts"); err != nil || out != execjob.NoticeDuplicate {
					t.Fatalf("retry = %v, %v", out, err)
				}
			}
			key := "exec:exec_queued:" + terminal.suffix
			text := deliver(key, terminal.body)
			if b, ok := wsinbox.ParseExecBlock(text); calls != 1 || !ok || b.ID != "exec_queued" || b.Body != "enriched\n"+terminal.body {
				t.Fatalf("terminal rewrites=%d, input=%q", calls, text)
			}
			want := []string{"system:" + event + "3", "system:" + event + "4", key}
			if rec, ok := f.runner.RecordByReplyID(f.id); !ok || !slices.Equal(rec.AcceptedEvents, want) {
				t.Fatalf("accepted events = %q, want %q", rec.AcceptedEvents, want)
			}
		})
	}
}

type retainedLaneHolders struct{}

func (*retainedLaneHolders) LaunchWith(wsholder.LaunchSpec) (string, error) {
	return "h000000000001", nil
}

func (*retainedLaneHolders) Spawn(string, wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	return wsholder.ChildStatus{PID: 4242, State: "running"}, nil
}

func (*retainedLaneHolders) Scan()                            {}
func (*retainedLaneHolders) Stop(string) error                { return nil }
func (*retainedLaneHolders) Input(string, []byte, bool) error { return nil }
func (*retainedLaneHolders) Replay(string) error              { return nil }
func (*retainedLaneHolders) List() wsholder.Listing {
	return wsholder.Listing{Holders: []wsholder.Info{{
		ID: "h000000000001", Attached: true, Child: &wsholder.ChildStatus{State: "running"},
		Session: []byte(`{"kind":"exec","exec_id":"exec_retained"}`),
	}}}
}

func TestExclusiveWaitRetainedLane(t *testing.T) {
	p, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Error(err)
		}
	})

	job, peer := uuid.NewString(), uuid.NewString()
	const base int64 = 1700000000000
	p.Track(peer, execjob.LockMeta{Profile: "target", Lane: "build"})
	a := &lockWakes{body: wsdashboard.LockWakeBody{Domain: peer, Lane: "build", Profile: "target"}}
	b := &lockWakes{body: wsdashboard.LockWakeBody{Domain: job, Lane: "build", Profile: "target", Exclusive: true, EnqueuedAt: base}}
	relay := func(w *lockWakes) {
		t.Helper()
		if w.latest == nil {
			t.Fatal("no wake")
		}
		data, err := json.Marshal(w.latest)
		if err != nil {
			t.Fatal(err)
		}
		var meta wslockview.WakeMeta
		if err := json.Unmarshal(data, &meta); err != nil {
			t.Fatal(err)
		}
		if err := p.Wake(meta); err != nil {
			t.Fatal(err)
		}
	}
	queued := func(w *lockWakes, attempts ...wslock.Attempt) {
		t.Helper()
		lanes, err := json.Marshal(map[string]wslock.Snapshot{"build": {Attempts: attempts, Capacity: 1}})
		if err != nil {
			t.Fatal(err)
		}
		w.remote("queued", wslockremote.Control{State: "queued", Position: 1, Lane: "build", Lanes: lanes})
		relay(w)
	}
	queued(a, wslock.Attempt{ID: peer, Phase: "waiting", Position: 1, Liveness: wslock.Alive})
	a.remote("syncing", wslockremote.Control{State: "syncing", Lane: "build", Slots: []int{0}})
	relay(a)
	p.Track(job, execjob.LockMeta{Profile: "target", Lane: "build", Exclusive: true})
	queued(b,
		wslock.Attempt{ID: peer, Phase: "held", Liveness: wslock.Alive, Slots: []int{0}},
		wslock.Attempt{ID: job, Phase: "waiting", Exclusive: true, Liveness: wslock.Alive, Position: 1},
	)
	waiting := func(stage string) {
		t.Helper()
		if got := p.CachedLockQueue("target", "build", job); !got.ObservedWaiting || got.State != "queued" {
			t.Fatalf("%s: B lock observation = %+v", stage, got)
		}
	}
	waiting("after B queued wake")

	root := t.TempDir()
	store, err := execjob.OpenHostedStore(filepath.Join(root, "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := store.Put(execjob.HostedJobRow{
		ID: "exec_retained", HolderID: "h000000000001", Owner: "lead", Gen: 1,
		Tool: "exec.locked", Root: root, Cwd: root, Notify: true, State: execjob.HostedRunning,
		LockDomain: job, LockLane: "build", LockProfile: "target", LockExclusive: true, StartedAt: base,
	}); err != nil {
		t.Fatal(err)
	}
	var clock atomic.Int64
	clock.Store(base + (29 * time.Minute).Milliseconds())
	var tickMu sync.Mutex
	var tick func()
	setTick := func(f func()) {
		tickMu.Lock()
		tick = f
		tickMu.Unlock()
	}
	fire := func() {
		tickMu.Lock()
		f := tick
		tickMu.Unlock()
		if f == nil {
			t.Fatal("exclusive wait sweep timer was not armed")
		}
		f()
	}
	sessions := &recordingSessions{notices: make(chan string, 8)}
	h, err := execjob.NewHosted(execjob.HostedOptions{
		Holders: &retainedLaneHolders{}, Store: store, Sessions: sessions, ExitDir: root,
		Locks: p, Now: func() time.Time { return time.UnixMilli(clock.Load()) },
		DeadlineAfter: func(_ time.Duration, f func()) func() bool {
			setTick(f)
			return func() bool { return true }
		},
		Ring: execjob.RingOptions{IdleTTL: -1},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	})
	h.Start()
	waiting("after Hosted start")

	a.remote("running", wslockremote.Control{State: "running", Lane: "build", Slots: []int{0}})
	relay(a)
	waiting("after peer entered running without a new lane snapshot")
	relay(b)
	waiting("after identical B replay")

	clock.Add(time.Minute.Milliseconds())
	fire()
	var notice string
	wstestutil.Wait(t, "due exclusive wait reminder", func() (bool, string) {
		select {
		case notice = <-sessions.notices:
			return true, ""
		default:
			return false, "no exclusive wait reminder delivered"
		}
	})
	event, text, ok := strings.Cut(notice, "|")
	if !ok || event != "exec:exec_retained:exclusive-wait-nudge:1" {
		t.Fatalf("reminder identity = %q (full %q)", event, notice)
	}
	for _, want := range []string{
		"[ws exec] exec_retained is still queued after 30m.",
		"non-exclusive active=1, non-exclusive queued=0, exclusive ahead=0.",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("reminder text %q missing %q", text, want)
		}
	}
	fire()
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case extra := <-sessions.notices:
		t.Fatalf("due reminder delivered more than once: %q and %q", notice, extra)
	default:
	}
}
