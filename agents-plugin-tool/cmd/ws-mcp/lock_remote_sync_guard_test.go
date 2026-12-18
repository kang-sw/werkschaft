package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Track the peer's writes without depending on frame encoding. After Start,
// only the keepalive ticker writes until the test explicitly closes stdin.
type syncPeerWriter struct {
	net.Conn
	wrote chan struct{}
}

func (w syncPeerWriter) Write(data []byte) (int, error) {
	n, err := w.Conn.Write(data)
	if err == nil {
		select {
		case w.wrote <- struct{}{}:
		default:
		}
	}
	return n, err
}

type syncGuardWorker struct {
	*remoteWorkerProcess
	clock, peer *controllerTimerClock
	wrote       chan struct{}
	code        int
}

func startSyncGuardWorker(t *testing.T, locks string) *syncGuardWorker {
	t.Helper()
	setLockTestHomes(t)
	nonce, err := wslockremote.NewNonce()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	worker, peer := net.Pipe()
	f := &syncGuardWorker{
		remoteWorkerProcess: &remoteWorkerProcess{ctx: ctx, done: make(chan struct{})},
		clock:               newControllerTimerClock(time.Unix(20, 0)),
		peer:                newControllerTimerClock(time.Unix(20, 0)),
		wrote:               make(chan struct{}, 1),
	}
	f.c = wslockremote.NewConn(peer, syncPeerWriter{peer, f.wrote}, nonce, wslockremote.ConnOptions{
		Keepalive: time.Minute, Clock: f.peer,
	})
	go func() {
		defer close(f.done)
		f.code = lockRemoteWorkerWithClock([]string{"--nonce", nonce.String(), "--lock-root", locks,
			"--profile-file", filepath.Join(locks, "absent")}, worker, worker, &f.stderr, f.clock, 0)
	}()
	t.Cleanup(func() {
		cancel()
		_ = f.c.Close()
		_ = worker.Close()
		wstestutil.WaitSignal(t, "sync worker joined", f.done)
	})
	if err := f.c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	f.control(t, wslockremote.ControlHello)
	return f
}

func (f *syncGuardWorker) syncing(t *testing.T, budget time.Duration) *controllerTimer {
	t.Helper()
	f.state(t, "syncing")
	drain := nextAdmissionTimer(t, f.clock, f.done, remoteWaitingDrainTimeout)
	guard := nextAdmissionTimer(t, f.clock, f.done, budget)
	if !drain.stopped.Load() || guard.stopped.Load() {
		t.Fatalf("at syncing: drain stopped=%v guard stopped=%v", drain.stopped.Load(), guard.stopped.Load())
	}
	return guard
}

func TestLockRemoteSyncGuardSilentWorker(t *testing.T) {
	for _, tc := range []struct {
		driver  string
		timeout int
		window  time.Duration
		reason  string
	}{
		{wslockremote.SyncDriverTar, 0, 5 * time.Minute, "sync stalled"},
		{wslockremote.SyncDriverRsync, 7, 30 * time.Minute, "opaque sync"},
		{wslockremote.SyncDriverExternal, 0, 30 * time.Minute, "opaque sync"},
	} {
		t.Run(tc.driver, func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			locks := filepath.Join(root, "locks")
			f := startSyncGuardWorker(t, locks)
			s := remoteStart(t, filepath.Join(root, "remote"), "key", "p1", "hold-env", 0)
			s.Transport, s.TimeoutSec = tc.driver, tc.timeout
			s.SyncMode = wslockremote.SyncModeEphemeral
			marker := filepath.Join(root, "ran")
			s.Env["REMOTE_FIXTURE_FILE"] = marker
			f.send(t, s)
			wstestutil.WaitSignal(t, "start written", f.wrote)
			guard := f.syncing(t, tc.window)
			remoteHeld(t, locks, s.Lane, s.Domain)
			ephemeral := filepath.Join(s.RemoteRoot, "Projects", s.Project, ".ws-ephemeral")
			if info, err := os.Stat(ephemeral); err != nil || !info.IsDir() {
				t.Fatalf("missing ephemeral workspace: %v", err)
			}

			// Withhold ControlRun. Drive a real mux ping just before expiry.
			// The subsequent pipe write proves the reader processed the ping.
			now := f.clock.advanceTimers(t, f.done, tc.window-time.Second)
			peerNow := f.peer.advanceTimers(t, f.done, 20*time.Second)
			f.peer.ackWatchdogTick(t, f.done, peerNow)
			wstestutil.WaitSignal(t, "keepalive delivered", f.wrote)
			if err := f.c.Channel(wslockremote.ChanStdin).CloseWrite(); err != nil {
				t.Fatal(err)
			}
			f.clock.ackWatchdogTick(t, f.done, now)
			f.clock.advanceTimers(t, f.done, time.Second)

			m := f.control(t, wslockremote.ControlError)
			if m.Code != "lock" || !strings.Contains(m.Text, tc.reason) || !strings.Contains(m.Text, context.DeadlineExceeded.Error()) {
				t.Fatalf("wrong worker error: %+v", m)
			}
			// Failure is reported only after the controller has cleaned up.
			checkAdmissionRecord(t, locks, s.Lane, s.Domain, false)
			wstestutil.WaitSignal(t, "silent worker drained", f.done)
			if f.code != 1 || !guard.stopped.Load() || len(f.clock.timerCh) != 0 {
				t.Fatalf("worker=%d guard stopped=%v extra timers=%d: %s", f.code, guard.stopped.Load(), len(f.clock.timerCh), f.stderr.String())
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("payload marker: %v", err)
			}
			if _, err := os.Stat(ephemeral); !os.IsNotExist(err) {
				t.Fatalf("ephemeral cleanup: %v", err)
			}
			remoteEmpty(t, locks, s.Lane, s.Domain)
		})
	}
}

func TestLockRemoteSyncGuardPayloadBudget(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	locks := filepath.Join(root, "locks")
	f := startSyncGuardWorker(t, locks)
	holder := startLocalLockAttempt(t, locks, 0, "hold", lockControllerHooks{})
	holder.out.line(t, "READY ")
	s := remoteStart(t, filepath.Join(root, "remote"), "key", "p1", "hold", 0)
	s.Transport, s.TimeoutSec, s.StdinOpen = wslockremote.SyncDriverTar, 7, false
	s.Sync = []string{"tree"}
	marker := filepath.Join(root, "ran")
	s.Env["REMOTE_FIXTURE_FILE"] = marker
	f.send(t, s)
	f.state(t, "queued")
	if len(f.clock.timerCh) != 0 {
		t.Fatal("worker armed a timer while queued")
	}
	f.clock.advanceTimers(t, f.done, time.Hour)
	holder.stop <- os.Interrupt
	holder.wait(t, lockSignalCode(os.Interrupt), wslock.OutcomeStopped)
	guard := f.syncing(t, 5*time.Minute)

	// A completed transfer at minute four renews the original five-minute
	// window. Cross its original deadline before permitting admission.
	f.clock.advanceTimers(t, f.done, 4*time.Minute)
	local := filepath.Join(root, "local")
	syncTestPut(t, local, "tree/input", "progress")
	op := remoteProcessOpener{t, f.remoteWorkerProcess}
	if err := wslockremote.PushSync(f.ctx, op, wslockremote.SyncOptions{LocalRoot: local, Dirs: s.Sync, Transport: s.Transport}); err != nil {
		t.Fatal(err)
	}
	now := f.clock.advanceTimers(t, f.done, 2*time.Minute)
	wstestutil.Wait(t, "worker renewed sync timer", func() (bool, string) {
		guard.mu.Lock()
		defer guard.mu.Unlock()
		// The worker may still be finishing its last reply when the clock advances.
		renewed := !guard.fired && !guard.stopped.Load() && guard.deadline.Sub(now) >= 3*time.Minute
		return renewed, fmt.Sprintf("deadline=%v now=%v", guard.deadline, now)
	})
	f.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
	f.state(t, "running")
	budget := time.Duration(s.TimeoutSec) * time.Second
	payload := nextAdmissionTimer(t, f.clock, f.done, budget)
	if !guard.stopped.Load() || !payload.deadline.Equal(now.Add(budget)) {
		t.Fatalf("guard stopped=%v payload deadline=%v want %v", guard.stopped.Load(), payload.deadline, now.Add(budget))
	}
	wstestutil.Wait(t, "admitted payload ran", func() (bool, string) {
		_, err := os.Stat(marker)
		return err == nil, fmt.Sprint(err)
	})
	f.clock.advanceTimers(t, f.done, budget-time.Nanosecond)
	remoteHeld(t, locks, s.Lane, s.Domain)
	f.clock.advanceTimers(t, f.done, time.Nanosecond)
	fetch := f.state(t, "fetching")
	if fetch.Code != float64(124) || fetch.Outcome != wslock.OutcomeTimeout || !payload.stopped.Load() {
		t.Fatalf("fetch=%+v timer stopped=%v", fetch, payload.stopped.Load())
	}
	f.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
	exit := f.control(t, wslockremote.ControlExit)
	wstestutil.WaitSignal(t, "payload worker joined", f.done)
	if exit.Code != float64(124) || exit.Outcome != wslock.OutcomeTimeout || f.code != 0 {
		t.Fatalf("exit=%+v worker=%d: %s", exit, f.code, f.stderr.String())
	}
	remoteEmpty(t, locks, s.Lane, s.Domain)
}

// Cross the sync deadline before the watchdog can tick. Even a successful
// driver return must be checked for expiry before the controller sends Run.
type syncCompletionClock struct{ *controllerTimerClock }

func (c syncCompletionClock) NewTimer(d time.Duration) wslockremote.Timer {
	timer := c.controllerTimerClock.NewTimer(d)
	if d == 5*time.Minute {
		c.mu.Lock()
		c.now = c.now.Add(d)
		c.mu.Unlock()
	}
	return timer
}

func TestLockRemoteSyncGuardController(t *testing.T) {
	f := newControllerFixture(t)
	controllerPut(t, filepath.Join(f.work, "tree", "input"), "input")
	opts := f.opts
	opts.Timeout = 7 * time.Second
	opts.Remote.Sync = []string{"tree"}
	clock := syncCompletionClock{newControllerTimerClock(time.Unix(20, 0))}
	var run, cancelled bool
	a := f.start(t, opts, lockRemoteControllerDeps{
		Clock: clock, LookRsync: func() string { return "" },
		SendControl: func(c *wslockremote.Conn, m wslockremote.Control) error {
			switch m.Type {
			case wslockremote.ControlRun:
				run = true
			case wslockremote.ControlCancel:
				cancelled = true
			}
			return c.SendControl(m)
		},
	})
	a.wait(t, 3)
	outcome, _, ok := wslock.ParseResult([]byte(a.stderr.String()), opts.Domain, 3)
	if !ok || outcome != wslock.OutcomeFail || run || !cancelled || !strings.Contains(a.stderr.String(), "sync stalled") {
		t.Fatalf("run=%v cancel=%v stderr=%s", run, cancelled, a.stderr.String())
	}
	if !clock.waitTimer(t, 5*time.Minute).stopped.Load() {
		t.Fatal("controller leaked sync timer")
	}
	remoteEmpty(t, f.root, opts.Lane, opts.Domain)
}

func TestLockRemoteSyncGuardControllerPayloadBudget(t *testing.T) {
	for _, tc := range []struct {
		name    string
		timeout time.Duration
		wantSec int
	}{
		{"explicit", 7 * time.Second, 7},
		{"profile-default", 0, 11},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newControllerFixture(t)
			f.storeProfiles(t, map[string]wslockremote.Profile{"build": {
				Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self,
				SyncDriver: wslockremote.SyncDriverSftp, DefaultTimeoutSec: 11,
			}})
			controllerPut(t, filepath.Join(f.work, "tree", "input"), "input")
			opts := f.opts
			opts.Timeout = tc.timeout
			opts.Remote.Sync, opts.Remote.SFTPProgram = []string{"tree"}, f.self
			opts.Env = append(opts.Env, "LOCK_CONTROLLER_FAKE_SFTP=1", "LOCK_CONTROLLER_UPLOAD="+filepath.Join(f.work, "upload"))

			clock := newControllerTimerClock(time.Unix(20, 0))
			syncing, resume := make(chan struct{}), make(chan struct{})
			var timeoutSec int
			a := f.start(t, opts, lockRemoteControllerDeps{
				Clock: clock, LookRsync: func() string { return "" },
				SendControl: func(c *wslockremote.Conn, m wslockremote.Control) error {
					if m.Type == wslockremote.ControlStart {
						timeoutSec = m.TimeoutSec
					}
					return c.SendControl(m)
				},
				PushSyncDrivers: func(ctx context.Context, drivers []wslockremote.SyncDriver, plan wslockremote.SyncPlan) error {
					if len(drivers) != 1 || drivers[0].Name() != wslockremote.SyncDriverSftp || !plan.Deadline.IsZero() {
						return fmt.Errorf("want direct sftp without a deadline, got drivers=%v deadline=%v", drivers, plan.Deadline)
					}
					close(syncing)
					select {
					case <-resume:
						return wslockremote.PushSyncDrivers(ctx, drivers, plan)
					case <-ctx.Done():
						return ctx.Err()
					}
				},
			})
			if code, exited := wstestutil.WaitSignalOr(t, "controller entered direct sync", syncing, a.result); exited {
				t.Fatalf("exit before sync=%d: %s", code, a.stderr.String())
			}
			clock.advanceTimers(t, a.done, 20*time.Second)
			close(resume)
			a.wait(t, 0)
			if timeoutSec != tc.wantSec {
				t.Fatalf("worker start timeout=%d want %d", timeoutSec, tc.wantSec)
			}
			remoteEmpty(t, f.root, opts.Lane, opts.Domain)
		})
	}
}
