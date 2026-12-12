package execjob

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// deadlineTimers records scheduler calls. fire deliberately also runs canceled
// callbacks, modeling cancellation that loses a race with an already fired timer.
type deadlineTimers struct {
	mu    sync.Mutex
	calls []*deadlineTimer
}

type deadlineTimer struct {
	d        time.Duration
	f        func()
	canceled bool
}

func (ts *deadlineTimers) after(d time.Duration, f func()) func() bool {
	ts.mu.Lock()
	call := &deadlineTimer{d: d, f: f}
	ts.calls = append(ts.calls, call)
	ts.mu.Unlock()
	return func() bool {
		ts.mu.Lock()
		defer ts.mu.Unlock()
		was := call.canceled
		call.canceled = true
		return !was
	}
}

func (ts *deadlineTimers) count() int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return len(ts.calls)
}

func (ts *deadlineTimers) call(t *testing.T, i int) deadlineTimer {
	t.Helper()
	wstestutil.Wait(t, fmt.Sprintf("deadline timer %d armed", i), func() (bool, string) {
		n := ts.count()
		return n > i, fmt.Sprintf("%d timers armed", n)
	})
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return *ts.calls[i]
}

func (ts *deadlineTimers) fire(t *testing.T, i int) {
	t.Helper()
	ts.call(t, i).f()
}

func newDeadlineFixture(t *testing.T) (*hostedFixture, *deadlineTimers, *atomic.Int64) {
	t.Helper()
	ts := &deadlineTimers{}
	now := &atomic.Int64{}
	now.Store(1700000000000)
	fx := &hostedFixture{t: t, holders: newFakeExecHolders(), sessions: newFakeExecSessions(),
		store: newMemHostedStore(), exitDir: t.TempDir(), fastRetire: true,
		now: func() time.Time { return time.UnixMilli(now.Load()) }, deadlineAfter: ts.after}
	fx.open(time.Hour)
	t.Cleanup(func() { _ = fx.h.Close() })
	return fx, ts, now
}

func deadlineJob(t *testing.T, fx *hostedFixture, id string) *hostedJob {
	t.Helper()
	fx.h.mu.Lock()
	defer fx.h.mu.Unlock()
	j := fx.h.jobs[id]
	if j == nil {
		t.Fatalf("job %s missing", id)
	}
	return j
}

func deadlineEnd(t *testing.T, fx *hostedFixture, id, want string, notices int) HostedView {
	t.Helper()
	var v HostedView
	wstestutil.Wait(t, "deadline terminal state and notices", func() (bool, string) {
		var err error
		v, err = fx.h.Get("lead", id)
		n := len(fx.sessions.noticeList())
		return err == nil && v.State == want && n == notices, fmt.Sprintf("state %s, notices %d, error %v", v.State, n, err)
	})
	return v
}

func TestHostedDeadlineHandOver(t *testing.T) {
	for _, timeout := range []time.Duration{0, time.Nanosecond, 1500 * time.Millisecond} {
		t.Run(timeout.String(), func(t *testing.T) {
			fx, ts, now := newDeadlineFixture(t)
			fx.holders.beforeLaunch = func() {
				if ts.count() != 0 {
					t.Error("deadline armed before hand-over")
				}
			}
			fx.holders.beforeSpawn = func(holder string) {
				fx.h.mu.Lock()
				j := fx.h.byHolder[holder]
				row, starting := j.row, j.starting
				fx.h.mu.Unlock()
				if starting || row.StartedAt != now.Load() {
					t.Errorf("hand-over row %+v, starting %v", row, starting)
				}
				if timeout > 0 && (row.Timeout() != max(time.Millisecond, timeout) || ts.count() != 1) {
					t.Errorf("hand-over timeout %s, timers %d", row.Timeout(), ts.count())
				}
			}
			v := fx.asyncJob(HostedLaunch{Timeout: timeout})
			stored, ok := fx.store.row(v.ID)
			if !ok || stored.DeadlineAt != v.DeadlineAt || stored.StartedAt != v.StartedAt {
				t.Fatalf("post-spawn row %+v; view %+v", stored, v)
			}
			if timeout == 0 {
				if v.DeadlineAt != 0 || ts.count() != 0 || v.Timeout() != 0 {
					t.Fatalf("unlimited job armed deadline: %+v", v)
				}
			} else if got := ts.call(t, 0).d; got != max(time.Millisecond, timeout) {
				t.Fatalf("delay %s, timeout %s", got, timeout)
			}
		})
	}
}

func TestHostedDeadlineValidation(t *testing.T) {
	for name, req := range map[string]HostedLaunch{
		"negative": {Timeout: -1},
		"lock":     {Timeout: time.Second, Lock: &LockSpec{}},
		"probe":    {Timeout: time.Second, Probe: &ProbeSpec{}},
	} {
		t.Run(name, func(t *testing.T) {
			fx, ts, _ := newDeadlineFixture(t)
			if _, err := fx.launch(context.Background(), nil, req); err == nil {
				t.Fatal("invalid timeout accepted")
			}
			fx.h.mu.Lock()
			n := len(fx.h.jobs)
			fx.h.mu.Unlock()
			rows, err := fx.store.Load()
			if n != 0 || len(rows) != 0 || err != nil || ts.count() != 0 || len(fx.holders.launched) != 0 {
				t.Fatalf("invalid request admitted: jobs %d rows %d timers %d err %v", n, len(rows), ts.count(), err)
			}
		})
	}
}

func TestHostedDeadlineAsyncAndStdin(t *testing.T) {
	for _, stdin := range []bool{false, true} {
		t.Run(fmt.Sprint(stdin), func(t *testing.T) {
			fx, ts, _ := newDeadlineFixture(t)
			v := fx.asyncJob(HostedLaunch{Timeout: 2 * time.Second, StdinOpen: stdin})
			ts.fire(t, 0)
			g := deadlineEnd(t, fx, v.ID, HostedTimedOut, 1)
			if err := fx.h.Close(); err != nil {
				t.Fatal(err)
			}
			if !ts.call(t, 0).canceled || len(fx.holders.stops()) == 0 || g.Notice != NoticeDelivered {
				t.Fatalf("deadline end %+v, stops %v", g, fx.holders.stops())
			}
			ns := fx.sessions.noticeList()
			if len(ns) != 1 || !strings.Contains(ns[0].text, "timed out after timeout_sec=2") || len(stopNotices(fx)) != 0 {
				t.Fatalf("timeout notices %+v", ns)
			}
			if s := fx.h.Jobs("lead")[0]; s.StoppedByUser || s.StopNotice != StopNoticeNone || !strings.Contains(s.Error, "timed out after timeout_sec=2") {
				t.Fatalf("timeout summary %+v", s)
			}
		})
	}
}

func TestHostedDeadlineSyncWindow(t *testing.T) {
	fx, ts, _ := newDeadlineFixture(t)
	fx.holders.onSpawn = func(string) { ts.fire(t, 0) }
	v, err := fx.launch(context.Background(), nil, HostedLaunch{Timeout: time.Second})
	if err != nil || v.Outcome != OutcomeDone || v.State != HostedTimedOut || v.Notify {
		t.Fatalf("sync launch %+v, %v", v, err)
	}
	if err := fx.h.Close(); err != nil {
		t.Fatal(err)
	}
	if n := fx.sessions.noticeList(); len(n) != 0 {
		t.Fatalf("sync timeout sent notices %+v", n)
	}
}

func TestHostedDeadlineConvertedWindow(t *testing.T) {
	fx, ts, _ := newDeadlineFixture(t)
	// Window expiry is the behavior under test; only the deadline is fake.
	v, err := fx.launch(context.Background(), nil, HostedLaunch{Timeout: time.Second, Window: time.Millisecond})
	if err != nil || v.Outcome != OutcomeConverted || !v.Notify {
		t.Fatalf("converted launch %+v, %v", v, err)
	}
	ts.fire(t, 0)
	deadlineEnd(t, fx, v.ID, HostedTimedOut, 1)
}

func TestHostedDeadlineNaturalExitWins(t *testing.T) {
	fx, ts, _ := newDeadlineFixture(t)
	v := fx.asyncJob(HostedLaunch{Timeout: time.Second})
	fx.holders.exit(v.HolderID, 0)
	deadlineEnd(t, fx, v.ID, HostedExited, 1)
	// Join the natural-exit's holder retirement before counting late work.
	fx.h.background.Wait()
	fx.holders.mu.Lock()
	before := fx.holders.stopCalls
	fx.holders.mu.Unlock()
	if !ts.call(t, 0).canceled {
		t.Fatal("natural exit left timer armed")
	}
	ts.fire(t, 0)
	fx.h.background.Wait()
	fx.holders.mu.Lock()
	after := fx.holders.stopCalls
	fx.holders.mu.Unlock()
	g, _ := fx.h.Get("lead", v.ID)
	if g.State != HostedExited || after != before || len(fx.sessions.noticeList()) != 1 {
		t.Fatalf("late fire changed natural exit: %+v stops %d -> %d", g, before, after)
	}
}

// Deadline callbacks run under goBackground, so unlike an API stop caller their
// stack has no test frame. Observe the actual join to establish first-wins.
func waitDeadlineJoin(t *testing.T, expiry bool) {
	t.Helper()
	wstestutil.Wait(t, "deadline joins held stop", func() (bool, string) {
		buf := make([]byte, 1<<20)
		n := runtime.Stack(buf, true)
		for _, stack := range strings.Split(string(buf[:n]), "\n\n") {
			frames := strings.Split(stack, "\n")
			if len(frames) > 1 && strings.Contains(frames[0], "[chan receive]") &&
				strings.Contains(frames[1], "(*Hosted).stop(") && (strings.Contains(stack, "(*Hosted).expireDeadline(") == expiry) {
				return true, "deadline waiting for stop attempt"
			}
		}
		return false, "deadline not yet joined"
	})
}

func TestHostedDeadlineStopFirstWins(t *testing.T) {
	for _, user := range []bool{false, true} {
		for _, deadlineFirst := range []bool{false, true} {
			t.Run(fmt.Sprintf("user=%v/deadlineFirst=%v", user, deadlineFirst), func(t *testing.T) {
				fx, ts, _ := newDeadlineFixture(t)
				v := fx.asyncJob(HostedLaunch{Timeout: time.Second})
				entered, release := make(chan struct{}), make(chan struct{})
				unblock := sync.OnceFunc(func() { close(release) })
				t.Cleanup(unblock)
				var once sync.Once
				fx.holders.beforeStop = func(string) { once.Do(func() { close(entered); <-release }) }
				agentDone := make(chan error, 1)
				apiStop := func() {
					var err error
					if user {
						_, err = fx.h.StopByUser("lead", v.ID)
					} else {
						_, err = fx.h.Stop("lead", v.ID)
					}
					agentDone <- err
				}
				if deadlineFirst {
					ts.fire(t, 0)
					waitExecSignal(t, "deadline in holder stop", entered)
					go apiStop()
					waitDeadlineJoin(t, false)
				} else {
					go apiStop()
					waitExecSignal(t, "API in holder stop", entered)
					ts.fire(t, 0)
					waitDeadlineJoin(t, true)
				}
				unblock()
				if err := waitExecResult(t, agentDone); err != nil {
					t.Fatal(err)
				}
				fx.h.background.Wait()
				want, notices := HostedStopped, 0
				if deadlineFirst {
					want, notices = HostedTimedOut, 1
				} else if user {
					notices = 1
				}
				deadlineEnd(t, fx, v.ID, want, notices)
				if s := fx.h.Jobs("lead")[0]; s.StoppedByUser != (user && !deadlineFirst) {
					t.Fatalf("wrong stop owner: %+v", s)
				}
				if got := len(stopNotices(fx)); got != boolInt(user && !deadlineFirst) {
					t.Fatalf("user stop notices %d", got)
				}
			})
		}
	}
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func TestHostedDeadlineDuringLaunch(t *testing.T) {
	fx, ts, _ := newDeadlineFixture(t)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	fx.holders.beforeSpawn = func(string) { close(entered); <-release }
	var v HostedView
	var err error
	go func() {
		defer close(done)
		v, err = fx.launch(context.Background(), nil, HostedLaunch{Timeout: time.Second})
	}()
	waitExecSignal(t, "spawn hand-over entered", entered)
	ts.fire(t, 0)
	wstestutil.Wait(t, "deadline waiting for hand-over", func() (bool, string) {
		fx.h.mu.Lock()
		defer fx.h.mu.Unlock()
		for _, j := range fx.h.jobs {
			return j.stopping && j.timeoutIntent, fmt.Sprintf("stopping %v timeout %v", j.stopping, j.timeoutIntent)
		}
		return false, "no admitted job"
	})
	unblock()
	waitExecSignal(t, "launch completes", done)
	if err != nil || v.State != HostedTimedOut || v.Outcome != OutcomeDone {
		t.Fatalf("hand-over timeout %+v, %v", v, err)
	}
	deadlineEnd(t, fx, v.ID, HostedTimedOut, 0)
}

func TestHostedDeadlineNaturalExitRace(t *testing.T) {
	fx, ts, _ := newDeadlineFixture(t)
	for i := 0; i < 40; i++ {
		v := fx.asyncJob(HostedLaunch{Timeout: time.Second})
		start := make(chan struct{})
		done := make(chan struct{}, 2)
		go func() { <-start; fx.holders.exit(v.HolderID, 0); done <- struct{}{} }()
		go func() { <-start; ts.fire(t, i); done <- struct{}{} }()
		close(start)
		waitExecSignal(t, "natural exit racer", done)
		waitExecSignal(t, "deadline racer", done)
		fx.h.background.Wait()
		g, _ := fx.h.Get("lead", v.ID)
		if g.State != HostedExited && g.State != HostedTimedOut {
			t.Fatalf("race ended %+v", g)
		}
		count := 0
		for _, n := range fx.sessions.noticeList() {
			if n.event == "exec:"+v.ID+":exit" {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("race job %s has %d completion notices", v.ID, count)
		}
		stored, _ := fx.store.row(v.ID)
		if stored.State != g.State {
			t.Fatalf("terminal store %s != memory %s", stored.State, g.State)
		}
	}
}

func TestHostedDeadlineRetriesFailedStop(t *testing.T) {
	fx, ts, _ := newDeadlineFixture(t)
	v := fx.asyncJob(HostedLaunch{Timeout: time.Second})
	fx.holders.stopErr = errors.New("holder unreachable")
	for i, want := range []time.Duration{time.Millisecond, 2 * time.Millisecond, 4 * time.Millisecond, 4 * time.Millisecond} {
		ts.fire(t, i)
		call := ts.call(t, i+1)
		if call.d != want {
			t.Fatalf("retry %d delay %s, want %s", i, call.d, want)
		}
		fx.h.mu.Lock()
		j := fx.h.jobs[v.ID]
		bad := j.stopping || j.timeoutIntent || j.stopIntent || j.row.Terminal()
		fx.h.mu.Unlock()
		if bad {
			t.Fatal("failed stop retained intent or ended job")
		}
	}
	fx.holders.mu.Lock()
	fx.holders.stopErr = nil
	fx.holders.mu.Unlock()
	ts.fire(t, 4)
	deadlineEnd(t, fx, v.ID, HostedTimedOut, 1)
}

func TestHostedDeadlineCloseCancels(t *testing.T) {
	fx, ts, _ := newDeadlineFixture(t)
	v := fx.asyncJob(HostedLaunch{Timeout: time.Second})
	if err := fx.h.Close(); err != nil {
		t.Fatal(err)
	}
	if !ts.call(t, 0).canceled {
		t.Fatal("Close left timer armed")
	}
	ts.fire(t, 0)
	g, _ := fx.h.Get("lead", v.ID)
	if g.State != HostedRunning || len(fx.holders.stops()) != 0 || len(fx.sessions.noticeList()) != 0 {
		t.Fatalf("timer after Close changed job: %+v", g)
	}
}

func TestHostedDeadlineReloadRearms(t *testing.T) {
	for _, elapsed := range []time.Duration{time.Second, 3 * time.Second} {
		t.Run(elapsed.String(), func(t *testing.T) {
			fx, ts, now := newDeadlineFixture(t)
			v := fx.asyncJob(HostedLaunch{Timeout: 2 * time.Second})
			if err := fx.h.Close(); err != nil {
				t.Fatal(err)
			}
			now.Add(elapsed.Milliseconds())
			fx.open(time.Hour)
			if got, want := ts.call(t, 1).d, max(time.Duration(0), 2*time.Second-elapsed); got != want {
				t.Fatalf("reload delay %s, want %s", got, want)
			}
			ts.fire(t, 1)
			deadlineEnd(t, fx, v.ID, HostedTimedOut, 1)
		})
	}
}

func TestHostedDeadlineReloadUnlistedRearms(t *testing.T) {
	fx, ts, now := newDeadlineFixture(t)
	v := fx.asyncJob(HostedLaunch{Timeout: time.Second})
	if err := fx.h.Close(); err != nil {
		t.Fatal(err)
	}
	fx.holders.mu.Lock()
	delete(fx.holders.live, v.HolderID)
	fx.holders.incomplete = true
	fx.holders.mu.Unlock()
	now.Add(2000)
	fx.open(time.Hour)
	if got := ts.call(t, 1).d; got != 0 {
		t.Fatalf("unlisted delay %s", got)
	}
	ts.fire(t, 1)
	if got := ts.call(t, 2).d; got != time.Millisecond {
		t.Fatalf("unlisted retry %s", got)
	}
	// Keep reconciliation from racing this test's census settlement.
	fx.holders.mu.Lock()
	fx.holders.live[v.HolderID] = fx.holders.launched[v.HolderID].Session
	fx.holders.mu.Unlock()
	ts.fire(t, 2)
	deadlineEnd(t, fx, v.ID, HostedTimedOut, 1)
}

func TestHostedDeadlineReloadExitClassification(t *testing.T) {
	minus, zero, one, signal := -1, 0, 1, 15
	for _, route := range []string{"event", "gone", "copy"} {
		for _, tc := range []struct {
			name    string
			elapsed int64
			exit    wsholder.Exit
			want    string
		}{
			{"past_signal", 2000, wsholder.Exit{Signal: &signal}, HostedTimedOut},
			{"past_unix_signal_sentinel", 2000, wsholder.Exit{Signal: &signal, ExitCode: &minus}, HostedTimedOut},
			{"past_stop_reason", 2000, wsholder.Exit{Reason: "stop"}, HostedTimedOut},
			{"future_signal", 500, wsholder.Exit{Signal: &signal}, HostedExited},
			{"past_natural_zero", 2000, wsholder.Exit{ExitCode: &zero}, HostedExited},
			{"past_windows_code_one", 2000, wsholder.Exit{ExitCode: &one}, HostedExited},
			{"past_signal_with_real_code", 2000, wsholder.Exit{ExitCode: &one, Signal: &signal}, HostedExited},
		} {
			t.Run(route+"/"+tc.name, func(t *testing.T) {
				fx, ts, now := newDeadlineFixture(t)
				v := fx.asyncJob(HostedLaunch{Timeout: time.Second})
				if err := fx.h.Close(); err != nil {
					t.Fatal(err)
				}
				now.Add(tc.elapsed)
				if route == "copy" {
					fx.holders.mu.Lock()
					delete(fx.holders.live, v.HolderID)
					fx.holders.mu.Unlock()
					raw, err := json.Marshal(tc.exit)
					if err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(fx.exitDir, v.ID+".json"), raw, 0600); err != nil {
						t.Fatal(err)
					}
				} else {
					fx.holders.onReplay = func(holder string) {
						if route == "gone" {
							fx.holders.mu.Lock()
							spec := fx.holders.launched[holder]
							fx.holders.mu.Unlock()
							fx.holders.sink.HolderGone(wsholder.Descriptor{ID: holder, Session: spec.Session}, tc.exit)
						} else {
							fx.holders.emit(holder, wsholder.Event{Event: "exit", ExitCode: tc.exit.ExitCode, Signal: tc.exit.Signal, Reason: tc.exit.Reason})
						}
					}
				}
				fx.open(time.Hour)
				g := deadlineEnd(t, fx, v.ID, tc.want, 1)
				if tc.want == HostedTimedOut && (g.Error != "" || !strings.Contains(fx.sessions.noticeList()[0].text, "timed out after timeout_sec=1")) {
					t.Fatalf("restored timeout %+v notices %+v", g, fx.sessions.noticeList())
				}
				if ts.count() != 1 {
					t.Fatal("replay-settled exit rearmed deadline")
				}
			})
		}
	}
}

func TestHostedDeadlineTerminalTexts(t *testing.T) {
	fx, _, _ := newDeadlineFixture(t)
	row := HostedJobRow{State: HostedTimedOut, StartedAt: 1000, DeadlineAt: 3500}
	if got := endText(row); got != "timed out after timeout_sec=2.5" {
		t.Fatalf("end text %q", got)
	}
	if got := legacyStatus(row); got != stateFailed {
		t.Fatalf("legacy status %q", got)
	}
	if got := legacyError(row); got != "exec job timed out after timeout_sec=2.5" {
		t.Fatalf("legacy error %q", got)
	}
	row.Error = "specific error"
	if got := legacyError(row); got != row.Error {
		t.Fatalf("legacy error override %q", got)
	}
	s := fx.h.summaryLockView(HostedSummary{State: HostedTimedOut, lockDomain: "domain"})
	if s.LockState != "timed_out" {
		t.Fatalf("lock HUD %+v", s)
	}
	row.LockDomain = "domain"
	if v := fx.h.lockView(HostedView{HostedJobRow: row}); v.LockState != "timed_out" {
		t.Fatalf("lock view %+v", v)
	}
}

// Both a recovered exit copy and a holder that goes without any exit event
// must retain the timeout intent and deliver its completion notice.
func TestHostedDeadlineTerminalFallbacks(t *testing.T) {
	for _, copyExit := range []bool{false, true} {
		t.Run(fmt.Sprintf("exitCopy=%v", copyExit), func(t *testing.T) {
			fx, ts, _ := newDeadlineFixture(t)
			v := fx.asyncJob(HostedLaunch{Timeout: time.Second})
			// Suppress the fake holder's normal exit event, so only the
			// terminal path under test can settle this row.
			fx.holders.mu.Lock()
			fx.holders.exited[v.HolderID] = true
			fx.holders.mu.Unlock()
			entered, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			t.Cleanup(unblock)
			if copyExit {
				fx.holders.beforeStop = func(string) { close(entered); <-release }
			}
			ts.fire(t, 0)
			if copyExit {
				waitExecSignal(t, "deadline stop awaiting exit copy", entered)
				raw, err := json.Marshal(wsholder.Exit{Reason: "stop"})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(fx.exitDir, v.ID+".json"), raw, 0600); err != nil {
					t.Fatal(err)
				}
				if !fx.h.endFromExitCopy(deadlineJob(t, fx, v.ID), true) {
					t.Fatal("stop exit copy did not settle the job")
				}
				unblock()
			}
			deadlineEnd(t, fx, v.ID, HostedTimedOut, 1)
			fx.h.background.Wait()
			if len(fx.sessions.noticeList()) != 1 || len(stopNotices(fx)) != 0 {
				t.Fatalf("fallback notices %+v", fx.sessions.noticeList())
			}
		})
	}
}
