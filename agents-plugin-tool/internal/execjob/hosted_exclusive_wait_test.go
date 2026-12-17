package execjob

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type exclusiveWaitQueue struct {
	survivorProjection
	current atomic.Pointer[LockQueueObservation]
}

func (p *exclusiveWaitQueue) CachedLockQueue(_, _, _ string) LockQueueObservation {
	return *p.current.Load()
}

type exclusiveWaitFixture struct {
	*hostedFixture
	clock  atomic.Int64
	queue  exclusiveWaitQueue
	timers deadlineTimers
}

func newExclusiveWait(t *testing.T) *exclusiveWaitFixture {
	t.Helper()
	f := &exclusiveWaitFixture{hostedFixture: &hostedFixture{
		t: t, holders: newFakeExecHolders(), store: newMemHostedStore(),
		sessions: newFakeExecSessions(), exitDir: t.TempDir(),
	}}
	f.clock.Store(1700000000000)
	f.queue.empty = true
	f.queue.current.Store(&LockQueueObservation{State: "queued", ObservedWaiting: true})
	f.start()
	return f
}

func (f *exclusiveWaitFixture) start() {
	f.t.Helper()
	h, err := NewHosted(HostedOptions{
		Holders: f.holders, Sessions: f.sessions, Store: f.store, ExitDir: f.exitDir,
		Locks: &f.queue, DeadlineAfter: f.timers.after, Ring: RingOptions{IdleTTL: -1},
		Now: func() time.Time { return time.UnixMilli(f.clock.Load()) },
	})
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() {
		if err := h.Close(); err != nil {
			f.t.Error(err)
		}
	})
	f.h = h
	f.holders.mu.Lock()
	f.holders.sink = h
	f.holders.mu.Unlock()
	h.Start()
}

func (f *exclusiveWaitFixture) launchExclusive() HostedView {
	f.t.Helper()
	return launchOutcomeJob(f.t, f.hostedFixture, &LockSpec{Exclusive: true})
}

// Fire the current timer synchronously, including after a restart.
func (f *exclusiveWaitFixture) tick() time.Duration {
	f.t.Helper()
	n := f.timers.count()
	if n == 0 || f.timers.call(f.t, n-1).canceled {
		f.t.Fatal("no active sweep timer")
	}
	f.timers.fire(f.t, n-1)
	if f.timers.count() != n+1 {
		f.t.Fatal("sweep did not arm exactly one successor")
	}
	return f.timers.call(f.t, n).d
}

// Start and each timer callback claim due jobs synchronously. Once the
// claim clears, even a deferred or rejected attempt has finished.
func (f *exclusiveWaitFixture) checkStep(id string, want int) {
	f.t.Helper()
	j := f.h.job(id)
	if j == nil {
		f.t.Fatalf("missing job %s", id)
	}
	var step int
	wstestutil.Wait(f.t, "exclusive wait worker finished", func() (bool, string) {
		f.h.mu.Lock()
		defer f.h.mu.Unlock()
		step = j.waitStep
		return !j.waitInFlight, fmt.Sprintf("job %s, step %d", id, step)
	})
	if step != want {
		f.t.Fatalf("job %s settled step %d, want %d; notices %+v", id, step, want, f.sessions.noticeList())
	}
}

func (f *exclusiveWaitFixture) checkEvents(id string, suffixes ...string) {
	f.t.Helper()
	got := f.sessions.noticeList()
	if len(got) != len(suffixes) {
		f.t.Fatalf("expected events %v, got %+v", suffixes, got)
	}
	for i, suffix := range suffixes {
		if n := got[i]; n.owner != "lead" || n.gen != 3 || n.event != "exec:"+id+":"+suffix {
			f.t.Fatalf("event %d = %+v, want %s for %s", i, n, suffix, id)
		}
	}
}

func TestExclusiveWaitTimerBoundaries(t *testing.T) {
	f := newExclusiveWait(t)
	v := f.launchExclusive()
	// The controller joined the queue later than its holder started.
	start := v.StartedAt + (2 * time.Minute).Milliseconds()
	active, queued, ahead := 2, 5, 1
	f.queue.current.Store(&LockQueueObservation{State: "queued", ObservedWaiting: true, EnqueuedAt: start,
		Counts: LockQueueCounts{NonExclusiveActive: &active, NonExclusiveQueued: &queued, ExclusiveAhead: &ahead}})
	for _, tc := range []struct {
		elapsed, next time.Duration
		step          int
	}{
		{30*time.Minute - time.Millisecond, time.Millisecond, 0},
		{30 * time.Minute, time.Minute, 1},
		{60*time.Minute - time.Millisecond, time.Millisecond, 1},
		{60 * time.Minute, time.Minute, 2},
	} {
		f.clock.Store(start + tc.elapsed.Milliseconds())
		got := f.tick()
		f.checkStep(v.ID, tc.step)
		if got != tc.next {
			t.Fatalf("at %s next timer = %s, want %s", tc.elapsed, got, tc.next)
		}
		if n := len(f.sessions.noticeList()); n != tc.step {
			t.Fatalf("at %s got %d notices", tc.elapsed, n)
		}
	}
	f.checkEvents(v.ID, "exclusive-wait-nudge:1", "exclusive-wait-nudge:2")
	for i, n := range f.sessions.noticeList() {
		for _, want := range []string{v.ID, fmt.Sprintf("still queued after %dm", 30*(i+1)),
			"non-exclusive active=2", "non-exclusive queued=5", "exclusive ahead=1",
			"ws/exec.stop", "without exclusive: true"} {
			if !strings.Contains(n.text, want) {
				t.Fatalf("missing %q in %q", want, n.text)
			}
		}
	}
	if v2, err := f.h.Get("lead", v.ID); err != nil || v2.Notice != NoticeNone || !v2.Notify {
		t.Fatalf("reminder changed in-memory completion state: %+v, %v", v2, err)
	}
	if row, ok := f.store.row(v.ID); !ok || row.Notice != NoticeNone || !row.Notify || row.DeadlineAt != 0 {
		t.Fatalf("periodic notice changed terminal or deadline state: %+v", row)
	}
}

func TestExclusiveWaitRestartCoalescesAndDeduplicates(t *testing.T) {
	f := newExclusiveWait(t)
	v := f.launchExclusive()
	var calls atomic.Int32
	f.sessions.beforeNotify = func(string) { calls.Add(1) }
	f.clock.Store(v.StartedAt + (95 * time.Minute).Milliseconds())
	// Start must not infer waiting from the synthetic queued display.
	if err := f.h.Close(); err != nil {
		t.Fatal(err)
	}
	f.queue.current.Store(&LockQueueObservation{State: "queued"})
	f.start()
	f.checkStep(v.ID, 0)
	f.checkEvents(v.ID)
	// A matching wake without an enqueue time uses the persisted start.
	f.queue.current.Store(&LockQueueObservation{State: "queued", ObservedWaiting: true})
	f.tick()
	f.checkStep(v.ID, 3)
	f.checkEvents(v.ID, "exclusive-wait-nudge:3")
	if text := f.sessions.noticeList()[0].text; !strings.Contains(text, "still queued after 95m") || !strings.Contains(text, "exclusive ahead=unknown") {
		t.Fatal(text)
	}
	// Only the session retains the event. A fresh scheduler must submit
	// step 3 again, settle its duplicate and skip further retries.
	if err := f.h.Close(); err != nil {
		t.Fatal(err)
	}
	f.start()
	f.checkStep(v.ID, 3)
	f.clock.Store(v.StartedAt + (120 * time.Minute).Milliseconds() - 1)
	delay := f.tick()
	f.checkStep(v.ID, 3)
	f.checkEvents(v.ID, "exclusive-wait-nudge:3")
	if delay != time.Millisecond || calls.Load() != 2 {
		t.Fatalf("next delay %s, attempts %d", delay, calls.Load())
	}
	f.clock.Add(1)
	f.tick()
	f.checkStep(v.ID, 4)
	f.checkEvents(v.ID, "exclusive-wait-nudge:3", "exclusive-wait-nudge:4")
}

func TestExclusiveWaitDeferredRetry(t *testing.T) {
	f := newExclusiveWait(t)
	v := f.launchExclusive()
	var calls atomic.Int32
	f.sessions.beforeNotify = func(string) { calls.Add(1) }
	f.sessions.outcome = NoticeDeferred
	f.clock.Store(v.StartedAt + (30 * time.Minute).Milliseconds())
	f.tick()
	f.checkStep(v.ID, 0)
	f.checkEvents(v.ID)
	if calls.Load() != 1 {
		t.Fatal("missing deferred attempt")
	}
	f.sessions.outcome = NoticeAccepted
	f.clock.Add(time.Minute.Milliseconds())
	f.tick()
	f.checkStep(v.ID, 1)
	f.checkEvents(v.ID, "exclusive-wait-nudge:1")

	f.sessions.outcome = NoticeDeferred
	f.clock.Store(v.StartedAt + time.Hour.Milliseconds())
	f.tick()
	f.checkStep(v.ID, 1)
	f.sessions.outcome = NoticeAccepted
	f.queue.current.Store(&LockQueueObservation{State: "running"})
	f.clock.Add(time.Minute.Milliseconds())
	f.tick()
	f.checkStep(v.ID, 1)
	f.checkEvents(v.ID, "exclusive-wait-nudge:1")
	if calls.Load() != 3 {
		t.Fatalf("got %d attempts, want two for step 1 and only one for step 2", calls.Load())
	}
}

func TestExclusiveWaitRestoredEligibility(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*HostedJobRow)
	}{
		{"user", func(r *HostedJobRow) { r.LockPriority = wslock.PriorityUser }},
		{"ordinary", func(r *HostedJobRow) { r.LockExclusive = false }},
		{"local payload", func(r *HostedJobRow) { r.PayloadPID = 77 }},
		{"remote hold payload", func(r *HostedJobRow) {
			r.LockProfile, r.LockMode, r.PayloadPID = "target", wslockremote.ModeHold, 78
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newExclusiveWait(t)
			v := f.launchExclusive()
			if err := f.h.Close(); err != nil {
				t.Fatal(err)
			}
			row, ok := f.store.row(v.ID)
			if !ok {
				t.Fatal("missing persisted job")
			}
			tc.change(&row)
			if err := f.store.Put(row); err != nil {
				t.Fatal(err)
			}
			f.clock.Add(time.Hour.Milliseconds())
			f.start()
			f.checkStep(v.ID, 0)
			f.tick()
			f.checkStep(v.ID, 0)
			f.checkEvents(v.ID)
		})
	}
}

// Bound the fixture gate as well as the test-side wait. If a callback
// ever runs under the hosted mutex, the test can still unwind.
func exclusiveWaitGate(t *testing.T) (entered <-chan struct{}, block, resume func()) {
	t.Helper()
	ready := make(chan struct{})
	ctx, cancel := wstestutil.WaitContext(t)
	return ready, func() {
		close(ready)
		<-ctx.Done()
		if ctx.Err() == context.DeadlineExceeded {
			t.Error("blocked callback prevented concurrent hosted work")
		}
	}, cancel
}

// Pause one owner lookup after the sweep has claimed the job, before
// the worker's second queue read and final lifecycle check.
func (f *exclusiveWaitFixture) pauseOwner() func() {
	f.t.Helper()
	entered, block, resume := exclusiveWaitGate(f.t)
	f.sessions.mu.Lock()
	first := f.sessions.ownerCalls + 1
	f.sessions.ownerHook = func(n int) {
		if n == first {
			block()
		}
	}
	f.sessions.mu.Unlock()
	f.clock.Add((30 * time.Minute).Milliseconds())
	f.tick()
	wstestutil.WaitSignal(f.t, "reminder resolving owner", entered)
	return resume
}

func TestExclusiveWaitRechecksBeforeNotify(t *testing.T) {
	for _, change := range []string{"running", "stale", "payload", "owner", "generation", "domain", "exit", "stop", "close"} {
		t.Run(change, func(t *testing.T) {
			f := newExclusiveWait(t)
			v := f.launchExclusive()
			resume := f.pauseOwner()
			var events []string
			switch change {
			case "running":
				f.queue.current.Store(&LockQueueObservation{State: "running"})
			case "stale":
				f.queue.current.Store(&LockQueueObservation{State: "queued"})
			case "payload":
				f.holders.emit(v.HolderID, wsholder.Event{Event: "payload_pid", PayloadPID: 77})
			case "owner", "generation":
				f.sessions.mu.Lock()
				o := f.sessions.owners["lead"]
				if change == "owner" {
					o.ID = "other"
				} else {
					o.Gen++
				}
				f.sessions.owners["lead"] = o
				f.sessions.mu.Unlock()
			case "domain":
				f.h.mu.Lock()
				f.h.jobs[v.ID].row.LockDomain = "replacement"
				f.h.mu.Unlock()
			case "exit":
				f.holders.exit(v.HolderID, 0)
				events = []string{"exit"}
			case "stop":
				if _, err := f.h.StopByUser("lead", v.ID); err != nil {
					t.Fatal(err)
				}
				events = []string{"stopped-by-user"}
			case "close":
				done := make(chan struct{})
				go func() {
					defer close(done)
					if err := f.h.Close(); err != nil {
						t.Error(err)
					}
				}()
				wstestutil.WaitSignal(t, "close fences delivery", f.h.quit)
				resume()
				wstestutil.WaitSignal(t, "close joins worker", done)
				if !f.timers.call(t, 1).canceled {
					t.Fatal("close left sweep timer armed")
				}
				// Cancellation can race a callback that already fired.
				f.timers.fire(t, 1)
				if n := f.timers.count(); n != 2 {
					t.Fatalf("late callback rearmed timer: %d calls", n)
				}
			}
			resume()
			f.checkStep(v.ID, 0)
			f.checkEvents(v.ID, events...)
		})
	}
}

func TestExclusiveWaitOneWorkerPerJob(t *testing.T) {
	f := newExclusiveWait(t)
	first := f.launchExclusive()
	resume := f.pauseOwner()
	second := f.launchExclusive()
	// Repeated sweeps while the first lookup is blocked must still
	// deliver for another job. Count attempts before session dedup.
	var firstCalls atomic.Int32
	f.sessions.mu.Lock()
	before := f.sessions.ownerCalls
	f.sessions.beforeNotify = func(event string) {
		if strings.HasPrefix(event, "exec:"+first.ID+":") {
			firstCalls.Add(1)
		}
	}
	f.sessions.mu.Unlock()
	f.clock.Store(first.StartedAt + (95 * time.Minute).Milliseconds())
	for range 3 {
		f.h.sweepExclusiveWait()
	}
	f.checkStep(second.ID, 2)
	f.checkEvents(second.ID, "exclusive-wait-nudge:2")
	resume()
	f.checkStep(first.ID, 3)
	// Join all workers, including any duplicate hidden by the session.
	if err := f.h.Close(); err != nil {
		t.Fatal(err)
	}
	if n := f.sessions.ownerCalls - before; n != 1 {
		t.Fatalf("got %d additional owner lookups, want one for the second job", n)
	}
	got := f.sessions.noticeList()
	if firstCalls.Load() != 1 || len(got) != 2 || got[1].event != "exec:"+first.ID+":exclusive-wait-nudge:3" {
		t.Fatalf("first job attempts %d, notices %+v", firstCalls.Load(), got)
	}
}

func TestExclusiveWaitTerminalDeliveryIndependent(t *testing.T) {
	for _, terminal := range []string{"exit", "stopped-by-user"} {
		t.Run(terminal, func(t *testing.T) {
			f := newExclusiveWait(t)
			v := f.launchExclusive()
			entered, block, resume := exclusiveWaitGate(t)
			// The reminder reached admission before the terminal event.
			// Hold its duplicate response while terminal delivery proceeds.
			event := "exec:" + v.ID + ":exclusive-wait-nudge:1"
			f.sessions.seen[event] = true
			f.sessions.beforeNotify = func(id string) {
				if id == event {
					block()
				}
			}
			f.clock.Add((30 * time.Minute).Milliseconds())
			f.tick()
			wstestutil.WaitSignal(t, "reminder in Notify", entered)
			want := NoticeDelivered
			if terminal == "exit" {
				f.holders.exit(v.HolderID, 0)
			} else {
				s, err := f.h.StopByUser("lead", v.ID)
				if err != nil || s.StopNotice != StopNoticeSent {
					t.Fatalf("stop = %+v, %v", s, err)
				}
				want = NoticeNone
			}
			f.checkEvents(v.ID, terminal)
			resume()
			f.checkStep(v.ID, 1)
			f.clock.Add((30 * time.Minute).Milliseconds())
			f.tick()
			f.checkStep(v.ID, 1)
			f.checkEvents(v.ID, terminal)
			if row, ok := f.store.row(v.ID); !ok || !row.Terminal() || row.Notice != want {
				t.Fatalf("terminal row after reminder returned: %+v", row)
			}
		})
	}
}
