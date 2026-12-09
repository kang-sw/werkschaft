package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func controllerWakeEvents(events chan<- wsdashboard.LockWakeBody) func(lockControllerOptions) *lockWakes {
	return func(opts lockControllerOptions) *lockWakes {
		return newLockWakesSender(opts, "", func(context.Context) func(context.Context, wsdashboard.LockWakeBody) {
			return func(_ context.Context, b wsdashboard.LockWakeBody) { events <- b }
		})
	}
}
func TestLockRemoteControllerCancelAndDisconnect(t *testing.T) {
	for _, mode := range []string{"queued", "running", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			f := newControllerFixture(t)
			// Queue contention and post-cancel slot release require a single-slot lane.
			if err := os.WriteFile(f.profile, []byte(`{"lanes":{"heavy":{"max_concurrent":1}}}`), 0600); err != nil {
				t.Fatal(err)
			}
			var holder *controllerAttempt
			if mode == "queued" {
				opts := f.opts
				opts.Domain = uuid.NewString()
				opts.Payload = []string{f.self, "remote-fixture", "hold", "0"}
				holder = f.start(t, opts, lockRemoteControllerDeps{})
				holder.out.line(t, "READY ")
			}
			opts := f.opts
			opts.Payload = []string{f.self, "remote-fixture", "tree", "0"}
			events := make(chan wsdashboard.LockWakeBody, 128)
			a := f.start(t, opts, lockRemoteControllerDeps{Wakes: controllerWakeEvents(events)})
			if mode == "queued" {
				for {
					if spikeResult(t, "queued wake", events).Event == "queued" {
						break
					}
				}
			} else {
				a.out.line(t, "READY ")
			}
			identity := remoteIdentity(t, f.root, opts.Lane, opts.Domain)
			if mode == "disconnect" {
				ssh := spikeResult(t, "SSH process", a.ssh)
				if err := ssh.Process.Kill(); err != nil {
					t.Fatal(err)
				}
				a.wait(t, 3)
				if !strings.Contains(a.stderr.String(), "remote worker connection lost") {
					t.Fatal(a.stderr.String())
				}
			} else {
				a.cancel()
				a.wait(t, 1)
			}
			close(events)
			terminalCount := 0
			for ev := range events {
				if ev.Event == "released" || ev.Event == "canceled" {
					terminalCount++
					if mode == "disconnect" && ev.Event != "canceled" {
						t.Fatalf("disconnect wake=%+v", ev)
					}
				}
			}
			if terminalCount != 1 {
				t.Fatalf("terminal wakes=%d", terminalCount)
			}
			wantOutcome, wantExit := wslock.OutcomeStopped, 1
			if mode == "queued" {
				wantOutcome = wslock.OutcomeCancelled
			}
			if mode == "disconnect" {
				wantOutcome, wantExit = wslock.OutcomeFail, 3
			}
			if !strings.HasSuffix(a.stderr.String(), wslock.FormatResult(opts.Domain, wantOutcome, wantExit, &wslock.FetchStatus{State: wslock.FetchSkipped})) || strings.Count(a.stderr.String(), "ws-mcp lock["+opts.Domain+"]: outcome=") != 1 {
				t.Fatalf("remote trailer: %s", a.stderr.String())
			}
			if holder != nil {
				holder.cancel()
				holder.wait(t, 1)
			}
			// A fresh real worker acquiring the lane establishes remote fence/release,
			// including after a connection loss where controller exit can precede it.
			next := startRemoteWorker(t, f.root, f.profile, false)
			start := remoteStart(t, f.remote, "next", opts.Lane, "hold", 0)
			next.send(t, start)
			next.state(t, "syncing")
			remoteDomainEmpty(t, identity)
			remoteEmpty(t, f.root, opts.Lane, opts.Domain)
			next.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
			next.control(t, wslockremote.ControlExit)
			next.wait(t, 0)
			want := 1
			if holder != nil {
				want++
			}
			f.connections(t, want)
		})
	}
}

type controllerClock struct {
	mu    sync.Mutex
	now   time.Time
	ticks chan time.Time
	ready chan struct{}
	once  sync.Once
}

func (c *controllerClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *controllerClock) NewTicker(time.Duration) wslockremote.Ticker {
	c.once.Do(func() { close(c.ready) })
	return controllerTicker{c.ticks}
}

type controllerTicker struct{ ticks <-chan time.Time }

func (t controllerTicker) C() <-chan time.Time { return t.ticks }
func (controllerTicker) Stop()                 {}
func TestLockRemoteControllerFrozenSSHKeepalive(t *testing.T) {
	f := newControllerFixture(t)
	opts := f.opts
	opts.Env = append(opts.Env, "LOCK_CONTROLLER_FREEZE=1")
	clock := &controllerClock{now: time.Unix(20, 0), ticks: make(chan time.Time, 1), ready: make(chan struct{})}
	a := f.start(t, opts, lockRemoteControllerDeps{Clock: clock, Keepalive: time.Minute})
	wstestutil.WaitSignal(t, "watchdog initialized", clock.ready)
	a.stderr.line(t, "FROZEN")
	clock.mu.Lock()
	clock.now = clock.now.Add(time.Minute)
	now := clock.now
	clock.mu.Unlock()
	clock.ticks <- now
	a.wait(t, 3)
	if !strings.Contains(a.stderr.String(), "remote worker connection lost") || !strings.Contains(a.stderr.String(), wslockremote.ErrKeepaliveTimeout.Error()) {
		t.Fatal(a.stderr.String())
	}
	f.connections(t, 1)
}

func TestLockRemoteControllerParallelWorkspaceKeys(t *testing.T) {
	f := newControllerFixture(t)
	first := filepath.Join(wstestutil.CanonicalTempDir(t), "same")
	second := filepath.Join(wstestutil.CanonicalTempDir(t), "same")
	for _, work := range []string{first, second} {
		if err := os.Mkdir(work, 0700); err != nil {
			t.Fatal(err)
		}
	}
	var attempts []*controllerAttempt
	keys := make(map[string]bool)
	for _, pair := range []struct{ work, lane string }{{first, "a"}, {first, "b"}, {second, "c"}} {
		opts := f.opts
		opts.Remote.Worktree = pair.work
		opts.Lane = pair.lane
		opts.Domain = uuid.NewString()
		opts.Payload = []string{f.self, "remote-fixture", "hold", "0"}
		a := f.start(t, opts, lockRemoteControllerDeps{})
		attempts = append(attempts, a)
		a.out.line(t, "READY ")
		key := wslockremote.WorktreeKey(pair.work) + "__" + pair.lane
		keys[key] = true
		if info, err := os.Stat(filepath.Join(f.remote, "Projects", "my-project", key)); err != nil || !info.IsDir() {
			t.Fatalf("workspace %s: %v", key, err)
		}
	}
	if len(keys) != 3 || wslockremote.WorktreeKey(first) == wslockremote.WorktreeKey(second) {
		t.Fatal("workspace alias")
	}
	for _, a := range attempts {
		a.cancel()
		a.wait(t, 1)
	}
	f.connections(t, 3)
}

func init() {
	if len(os.Args) < 2 || os.Args[1] != "lock-controller-payload" {
		return
	}
	switch os.Args[2] {
	case "output":
		fmt.Fprint(os.Stdout, strings.Repeat("o", 700000))
		fmt.Fprint(os.Stderr, strings.Repeat("e", 700000))
	case "orphan":
		child := exec.Command(os.Args[0], "remote-fixture", "child")
		child.Stdout, child.Stderr = os.Stdout, os.Stderr
		if child.Start() != nil {
			os.Exit(90)
		}
	}
	os.Exit(0)
}

func TestLockRemoteControllerOutputDrainAndFinishBeforeEOF(t *testing.T) {
	for _, mode := range []string{"output", "orphan"} {
		t.Run(mode, func(t *testing.T) {
			f := newControllerFixture(t)
			opts := f.opts
			opts.Stdin = nil
			opts.Payload = []string{f.self, "lock-controller-payload", mode}
			a := f.start(t, opts, lockRemoteControllerDeps{})
			a.wait(t, 0)
			if mode == "output" && (a.out.String() != strings.Repeat("o", 700000) || !strings.HasSuffix(a.stderr.String(), strings.Repeat("e", 700000)+wslock.FormatResult(a.opts.Domain, wslock.OutcomePass, 0, &wslock.FetchStatus{State: wslock.FetchSkipped}))) {
				t.Fatalf("output truncated: stdout=%d stderr=%d", len(a.out.String()), len(a.stderr.String()))
			}
			remoteEmpty(t, f.root, opts.Lane, opts.Domain)
			f.connections(t, 1)
		})
	}
}
