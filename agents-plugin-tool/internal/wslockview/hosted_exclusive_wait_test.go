package wslockview

import (
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type exclusiveWaitHolders struct{ cleanupStubHolders }

func (*exclusiveWaitHolders) List() wsholder.Listing {
	return wsholder.Listing{Holders: []wsholder.Info{{
		ID: "h000000000001", Attached: true, Child: &wsholder.ChildStatus{State: "running"},
		Session: []byte(`{"kind":"exec","exec_id":"exec_wait"}`),
	}}}
}

type exclusiveWaitSessions struct {
	cleanupStubSessions
	lookups, calls atomic.Int32
	notified       chan struct{}
	event, text    string
}

func (s *exclusiveWaitSessions) Owner(id string) (execjob.HostedOwner, error) {
	s.lookups.Add(1)
	return s.cleanupStubSessions.Owner(id)
}

func (s *exclusiveWaitSessions) Notify(_ string, _ uint64, event, text string) (execjob.NoticeOutcome, error) {
	if s.calls.Add(1) == 1 {
		s.event, s.text = event, text
		close(s.notified)
	}
	return execjob.NoticeAccepted, nil
}

func TestExclusiveWaitHostedProjectionRecovery(t *testing.T) {
	for _, tc := range []struct{ name, profile, state string }{
		{"failed local refresh then queued", "", "queued"},
		{"failed local refresh then admitted", "", "running"},
		{"synthetic remote then fallback queued", "target", "queued"},
		{"synthetic remote then fallback admitted", "target", "running"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, local := fixture(t)
			const started = int64(1700000000000)
			var clock atomic.Int64
			clock.Store(started + (95 * time.Minute).Milliseconds())
			p.now = func() time.Time { return time.UnixMilli(clock.Load()) }
			if tc.profile == "" {
				// Retain a formerly valid queued display through the failed
				// refresh when Start re-registers the restored job.
				local.attempts = []wslock.Attempt{{ID: "peer", Phase: "held"}, {ID: "self", Phase: "waiting", Position: 1}}
				if err := p.Refresh(); err != nil {
					t.Fatal(err)
				}
				p.lanes["build"] = &hudChangesFailObserver{err: errors.New("snapshot failed")}
			}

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
				ID: "exec_wait", HolderID: "h000000000001", Owner: "lead", Gen: 1,
				Tool: "exec.locked", Root: root, Cwd: root, Notify: true, State: execjob.HostedRunning,
				LockDomain: "self", LockLane: "build", LockProfile: tc.profile, LockExclusive: true, StartedAt: started,
			}); err != nil {
				t.Fatal(err)
			}
			s := &exclusiveWaitSessions{notified: make(chan struct{})}
			var tick func()
			h, err := execjob.NewHosted(execjob.HostedOptions{
				Store: store, ExitDir: root, Holders: &exclusiveWaitHolders{}, Sessions: s, Locks: p,
				Now: p.now, Ring: execjob.RingOptions{IdleTTL: -1},
				DeadlineAfter: func(_ time.Duration, f func()) func() bool {
					tick = f
					return func() bool { tick = nil; return true }
				},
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
			if state, _ := p.CachedStatus("build", "self"); state != "queued" || tick == nil {
				t.Fatalf("expected queued display and armed scheduler, got %q, armed=%v", state, tick != nil)
			}
			if q := p.CachedLockQueue(tc.profile, "build", "self"); q.ObservedWaiting {
				t.Fatalf("unexpected waiting evidence before recovery: %+v", q)
			}

			if tc.profile == "" {
				p.mu.Lock()
				if tc.state == "running" {
					local.attempts[1].Phase = "held"
				}
				p.lanes["build"] = local
				p.mu.Unlock()
				if err := p.Refresh(); err != nil {
					t.Fatal(err)
				}
			} else {
				p.Track("wrong-lane", execjob.LockMeta{Profile: tc.profile, Lane: "build"})
				p.Track("wrong-profile", execjob.LockMeta{Profile: "other", Lane: wslock.DefaultLane})
				queueWake(t, p, WakeMeta{Domain: "peer", Profile: tc.profile, Lane: wslock.DefaultLane, Event: "running"})
				w := WakeMeta{Domain: "self", Profile: tc.profile, Lane: wslock.DefaultLane, Event: "queued",
					Remote: []byte(`{"state":"queued","position":1}`)}
				queueWake(t, p, w)
				tick() // A matching domain alone cannot authorize a lane change.
				w.RequestedLane, w.LaneFallback, w.Event = "build", true, tc.state
				queueWake(t, p, w)
			}
			if q := p.CachedLockQueue(tc.profile, "build", "self"); q.State != tc.state || q.ObservedWaiting != (tc.state == "queued") {
				t.Fatalf("recovered projection = %+v", q)
			}
			clock.Add(time.Minute.Milliseconds())
			before, _ := p.CountFileIO()
			tick()
			if tc.state == "queued" {
				wstestutil.WaitSignal(t, "deferred reminder after confirmed wait", s.notified)
			}
			// Close joins every claimed worker. Even one that discarded
			// stale advice before Notify would have looked up the owner.
			if err := h.Close(); err != nil {
				t.Fatal(err)
			}
			if tick != nil {
				t.Fatal("scheduler timer survived close")
			}
			if after, _ := p.CountFileIO(); after != before {
				t.Fatal("periodic observation refreshed the lock root")
			}
			if tc.state == "running" {
				if s.lookups.Load() != 0 || s.event != "" {
					t.Fatalf("admitted job triggered %d lookups and event %q", s.lookups.Load(), s.event)
				}
				return
			}
			if s.lookups.Load() != 1 || s.calls.Load() != 1 || s.event != "exec:exec_wait:exclusive-wait-nudge:3" ||
				!strings.Contains(s.text, "exec_wait is still queued after 96m") ||
				!strings.Contains(s.text, "non-exclusive active=1, non-exclusive queued=0, exclusive ahead=0") {
				t.Fatalf("lookups %d, calls %d, event %q, text %q", s.lookups.Load(), s.calls.Load(), s.event, s.text)
			}
		})
	}
}
