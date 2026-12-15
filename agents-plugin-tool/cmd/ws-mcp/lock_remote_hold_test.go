package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestLockRemoteHoldWorkerLifecycle(t *testing.T) {
	for _, end := range []string{"finish", "cancel", "disconnect"} {
		t.Run(end, func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			locks, profile := filepath.Join(root, "locks"), filepath.Join(root, "absent")
			p := startRemoteWorker(t, locks, profile, false)
			s := remoteStart(t, filepath.Join(root, "cache"), "key", "lane", "normal", 0)
			s.Mode = wslockremote.ModeHold
			// An executable that would leave evidence is present but MUST never run.
			never := filepath.Join(root, "payload-ran")
			s.Env["REMOTE_FIXTURE_FILE"] = never
			p.send(t, s)
			held := p.state(t, "held")
			if held.HoldLeaseID != s.Domain || held.Capacity != 1 || len(held.Slots) != 1 || held.Priority != wslock.PriorityNormal {
				t.Fatal(held)
			}
			identity := remoteIdentity(t, locks, s.Lane, s.Domain)
			switch end {
			case "finish":
				p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
			case "cancel":
				p.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
			case "disconnect":
				_ = p.stdin.Close()
			}
			if end != "disconnect" {
				p.control(t, wslockremote.ControlExit)
			}
			p.wait(t, 0)
			remoteDomainEmpty(t, identity)
			remoteEmpty(t, locks, s.Lane, s.Domain)
			if _, err := os.Stat(never); !os.IsNotExist(err) {
				t.Fatal("hold spawned payload", err)
			}
		})
	}
}

func holdControl(t *testing.T, c *wslockremote.Conn, kind string) wslockremote.Control {
	t.Helper()
	for {
		m := spikeResult(t, "hold "+kind, c.Controls())
		if m.Type == wslockremote.ControlError {
			t.Fatalf("worker error: %+v", m)
		}
		if m.Type == kind {
			return m
		}
	}
}

func TestLockRemoteHoldWorkerDeadline(t *testing.T) {
	setupSentinelHomeEndpoint(t)
	setLockTestHomes(t)
	root := wstestutil.CanonicalTempDir(t)
	nonce, _ := wslockremote.NewNonce()
	worker, controller := net.Pipe()
	clock := newControllerTimerClock(time.Unix(20, 0))
	done := make(chan int, 1)
	joined := make(chan struct{})
	var diagnostic bytes.Buffer
	go func() {
		defer close(joined)
		done <- lockRemoteWorkerWithClock([]string{"--nonce", nonce.String(), "--lock-root", filepath.Join(root, "locks"), "--profile-file", filepath.Join(root, "absent")}, worker, worker, &diagnostic, clock, 0)
	}()
	c := wslockremote.NewConn(controller, controller, nonce, wslockremote.ConnOptions{})
	t.Cleanup(func() {
		_ = c.Close()
		_ = worker.Close()
		wstestutil.WaitSignal(t, "deadline worker joined", joined)
	})
	if err := c.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	hello := holdControl(t, c, wslockremote.ControlHello)
	if !wslockremote.HasFeature(hello.Features, wslockremote.FeatureHold) {
		t.Fatal(hello)
	}
	s := remoteStart(t, filepath.Join(root, "cache"), "key", "lane", "normal", 0)
	s.Mode, s.Argv, s.TimeoutSec = wslockremote.ModeHold, nil, 7
	if err := c.SendControl(s); err != nil {
		t.Fatal(err)
	}
	held := holdControl(t, c, wslockremote.ControlState)
	for held.State != "held" {
		held = holdControl(t, c, wslockremote.ControlState)
	}
	timer := clock.waitTimer(t, 7*time.Second)
	// Fire only the worker's injected lease deadline; keepalive stays healthy.
	watchdog, cancelWatchdog := wstestutil.WaitContext(t)
	defer cancelWatchdog()
	select {
	case timer.ch <- clock.Now().Add(7 * time.Second):
	case <-watchdog.Done():
		t.Fatal("worker not waiting on deadline")
	}
	fetching := holdControl(t, c, wslockremote.ControlState)
	if fetching.State != "fetching" || fetching.Code != float64(wslock.TimeoutExitCode) || fetching.Outcome != wslock.OutcomeTimeout {
		t.Fatal(fetching)
	}
	// Remote lease must stay held until the controller sends ControlFinish
	// after fencing and waiting on the local hold process tree.
	remoteHeld(t, filepath.Join(root, "locks"), s.Lane, s.Domain)
	if err := c.SendControl(wslockremote.Control{Type: wslockremote.ControlFinish}); err != nil {
		t.Fatal(err)
	}
	exit := holdControl(t, c, wslockremote.ControlExit)
	if exit.Code != float64(124) || exit.Outcome != wslock.OutcomeTimeout {
		t.Fatal(exit)
	}
	if code := spikeResult(t, "worker deadline completion", done); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
	remoteEmpty(t, filepath.Join(root, "locks"), s.Lane, s.Domain)
}

func remoteHeld(t *testing.T, root, lane, domain string) {
	t.Helper()
	dir, err := wslock.LaneDir(root, lane)
	if err != nil {
		t.Fatal(err)
	}
	l, err := wslock.New(dir, wslock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	snapshot, err := l.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range snapshot.Attempts {
		if a.ID == domain && a.Phase == "held" {
			return
		}
	}
	t.Fatalf("expected held attempt %s in %+v", domain, snapshot.Attempts)
}

func TestLockRemoteHoldTerminatesLocalTreeBeforeRemoteRelease(t *testing.T) {
	for _, end := range []string{"cancel", "deadline"} {
		t.Run(end, func(t *testing.T) {
			f := newControllerFixture(t)
			if err := os.WriteFile(f.profile, []byte(`{"lanes":{"heavy":{"max_concurrent":1}}}`), 0600); err != nil {
				t.Fatal(err)
			}
			opts := f.opts
			opts.Remote.Hold = true
			opts.Payload = []string{f.self, "remote-fixture", "tree", "0"}
			opts.LockRoot = filepath.Join(wstestutil.CanonicalTempDir(t), "local-locks")
			wantControl := wslockremote.ControlCancel
			wantCode, wantOutcome := 1, wslock.OutcomeStopped
			if end == "deadline" {
				// Real worker lease deadline fired after the local tree reports READY.
				opts.Timeout = 2 * time.Second
				wantControl = wslockremote.ControlFinish
				wantCode, wantOutcome = wslock.TimeoutExitCode, wslock.OutcomeTimeout
			}
			identityCh := make(chan wslock.Identity, 1)
			events := make(chan wsdashboard.LockWakeBody, 128)
			beforeRelease := make(chan struct{}, 1)
			allowRelease := make(chan struct{})
			var releaseOnce sync.Once
			release := func() { releaseOnce.Do(func() { close(allowRelease) }) }
			t.Cleanup(release)

			a := f.start(t, opts, lockRemoteControllerDeps{
				LocalStarted: func(id wslock.Identity) { identityCh <- id },
				Wakes:        controllerWakeEvents(events),
				SendControl: func(c *wslockremote.Conn, m wslockremote.Control) error {
					if m.Type == wantControl {
						select {
						case beforeRelease <- struct{}{}:
						default:
						}
						<-allowRelease
					}
					return c.SendControl(m)
				},
			})
			identity := spikeResult(t, "local held domain", identityCh)
			line := a.out.line(t, "READY ")
			var pid, child int
			if _, err := fmt.Sscanf(line, "READY %d %d", &pid, &child); err != nil || pid <= 0 || child <= 0 {
				t.Fatal(line, err)
			}
			for {
				if spikeResult(t, "hold running wake", events).Event == "running" {
					break
				}
			}
			if end == "cancel" {
				a.cancel()
			}
			// Wait right before the release control leaves the controller.
			wstestutil.WaitSignal(t, "before remote release control", beforeRelease)
			remoteDomainEmpty(t, identity)
			remoteHeld(t, f.root, opts.Lane, opts.Domain)

			contender := startRemoteWorker(t, f.root, f.profile, false)
			next := remoteStart(t, f.remote, "contender", opts.Lane, "hold", 0)
			next.Mode, next.Argv = wslockremote.ModeHold, nil
			contender.send(t, next)
			contender.state(t, "queued")

			release()
			contender.state(t, "held")
			a.wait(t, wantCode)
			if got, _, ok := wslock.ParseResult([]byte(a.stderr.String()), opts.Domain, wantCode); !ok || got != wantOutcome {
				t.Fatal(a.stderr.String())
			}
			remoteEmpty(t, f.root, opts.Lane, opts.Domain)

			contender.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
			contender.control(t, wslockremote.ControlExit)
			contender.wait(t, 0)
		})
	}
}

func TestLockRemoteHoldEnvAndExit(t *testing.T) {
	f := newControllerFixture(t)
	opts := f.opts
	opts.Remote.Hold = true
	opts.Payload = []string{f.self, "remote-fixture", "hold-env", "23"}
	opts.Exclusive, opts.Priority = true, wslock.PriorityUser
	inherited, _ := wslockremote.AppendHoldContext("", wslockremote.HoldEntry{Profile: "outer", Host: "other", RemoteRoot: "/outer", Lane: "heavy", LeaseID: "outer-lease"})
	opts.Env = append(opts.Env, wslockremote.HoldContextEnv+"="+inherited)
	opts.LockRoot = filepath.Join(wstestutil.CanonicalTempDir(t), "local-locks")
	a := f.start(t, opts, lockRemoteControllerDeps{})
	a.wait(t, 23)
	var env map[string]string
	if err := json.Unmarshal([]byte(strings.TrimSpace(a.out.String())), &env); err != nil {
		t.Fatal(a.out.String(), err)
	}
	entries, err := wslockremote.ParseHoldContext(env[wslockremote.HoldContextEnv])
	if err != nil || len(entries) != 2 || entries[1].Profile != "build" || entries[1].Host != "fake-host" || entries[1].RemoteRoot != f.remote || entries[1].Lane != "heavy" || entries[1].LeaseID != opts.Domain || entries[0].LeaseID != "outer-lease" {
		t.Fatal(entries, err)
	}
	for key, want := range map[string]string{"WS_LOCK_SLOT": "0", "WS_LOCK_SLOTS": "0,1", "WS_LOCK_CAPACITY": "2", "WS_LOCK_EXCLUSIVE": "1", "WS_LOCK_PRIORITY": "user", "cwd": f.work} {
		if env[key] != want {
			t.Fatalf("%s=%q want=%q", key, env[key], want)
		}
	}
	if _, err := os.Stat(opts.LockRoot); !os.IsNotExist(err) {
		t.Fatal("hold touched local lock root", err)
	}
	if strings.Contains(a.stderr.String(), "ws-mcp lock["+opts.Domain+"]: fetch=") {
		t.Fatal(a.stderr.String())
	}
	if outcome, _, ok := wslock.ParseResult([]byte(a.stderr.String()), opts.Domain, 23); !ok || outcome != wslock.OutcomeFail {
		t.Fatal(a.stderr.String())
	}
	remoteEmpty(t, f.root, opts.Lane, opts.Domain)
}

func TestLockRemoteHoldControllerLeaseEnds(t *testing.T) {
	for _, end := range []string{"timeout", "disconnect", "cancel"} {
		t.Run(end, func(t *testing.T) {
			f := newControllerFixture(t)
			opts := f.opts
			opts.Remote.Hold = true
			opts.Payload = []string{f.self, "remote-fixture", "tree", "0"}
			opts.LockRoot = filepath.Join(wstestutil.CanonicalTempDir(t), "local-locks")
			if end == "timeout" {
				opts.Timeout = time.Second
			}
			identityCh := make(chan wslock.Identity, 1)
			events := make(chan wsdashboard.LockWakeBody, 128)
			a := f.start(t, opts, lockRemoteControllerDeps{LocalStarted: func(id wslock.Identity) { identityCh <- id }, Wakes: controllerWakeEvents(events)})
			identity := spikeResult(t, "local held domain", identityCh)
			line := a.out.line(t, "READY ")
			var pid, child int
			if _, err := fmt.Sscanf(line, "READY %d %d", &pid, &child); err != nil || pid <= 0 || child <= 0 {
				t.Fatal(line, err)
			}
			if _, err := os.Stat(opts.LockRoot); !os.IsNotExist(err) {
				t.Fatal("local lock holder created", err)
			}
			// Running wakes must mask held in both event and embedded state.
			for {
				wake := spikeResult(t, "hold running wake", events)
				if wake.Event == "running" {
					var remote struct {
						State string `json:"state"`
					}
					if json.Unmarshal(wake.Remote, &remote) != nil || remote.State != "running" || wake.StartedAt == 0 {
						t.Fatalf("%+v", wake)
					}
					break
				}
			}
			want, outcome := 124, wslock.OutcomeTimeout
			switch end {
			case "disconnect":
				ssh := spikeResult(t, "SSH", a.ssh)
				if err := ssh.Process.Kill(); err != nil {
					t.Fatal(err)
				}
				want, outcome = 3, wslock.OutcomeFail
			case "cancel":
				a.cancel()
				want, outcome = 1, wslock.OutcomeStopped
			}
			a.wait(t, want)
			remoteDomainEmpty(t, identity) // proves payload and grandchild domain is empty.
			if got, _, ok := wslock.ParseResult([]byte(a.stderr.String()), opts.Domain, want); !ok || got != outcome {
				t.Fatal(a.stderr.String())
			}
			if end == "disconnect" && !strings.Contains(a.stderr.String(), "connection lost") {
				t.Fatal(a.stderr.String())
			}
			// Wait for worker cleanup after SSH loss by acquiring the same lane.
			next := startRemoteWorker(t, f.root, f.profile, false)
			s := remoteStart(t, f.remote, "next", opts.Lane, "normal", 0)
			s.Mode, s.Argv = wslockremote.ModeHold, nil
			next.send(t, s)
			next.state(t, "held")
			remoteEmpty(t, f.root, opts.Lane, opts.Domain)
			next.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
			next.control(t, wslockremote.ControlExit)
			next.wait(t, 0)
		})
	}
}

func TestLockRemoteHoldFeatureGate(t *testing.T) {
	f := newControllerFixture(t)
	opts := f.opts
	opts.Remote.Hold = true
	path := filepath.Join(wstestutil.CanonicalTempDir(t), "start")
	opts.Env = append(opts.Env, "LOCK_CONTROLLER_PROTOCOL=old-worker", "LOCK_CONTROLLER_START="+path)
	a := f.start(t, opts, lockRemoteControllerDeps{})
	a.wait(t, 3)
	if !strings.Contains(a.stderr.String(), "lacks hold") || !strings.Contains(a.stderr.String(), "upgrade remote_bin_path") {
		t.Fatal(a.stderr.String())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("old worker received start", err)
	}
}

func TestLockRemoteHoldCLIRejections(t *testing.T) {
	for _, flag := range [][]string{{"--sync", "x"}, {"--fetch", "x"}, {"--sync-mode", "incremental"}, {"--job-breakaway"}, {"--job-breakaway=false"}} {
		var out, diagnostic bytes.Buffer
		args := append([]string{"run", "--profile", "absent", "--hold"}, flag...)
		args = append(args, "--", "echo")
		if got := lockMain(args, nil, &out, &diagnostic); got != 2 || !strings.Contains(diagnostic.String(), "--hold rejects") {
			t.Fatal(got, diagnostic.String())
		}
	}
	var out, diagnostic bytes.Buffer
	if got := lockMain([]string{"run", "--hold", "--", "echo"}, nil, &out, &diagnostic); got != 2 || !strings.Contains(diagnostic.String(), "--profile") {
		t.Fatal(got, diagnostic.String())
	}
}

func TestLockRemoteHoldNestingBeforeSSH(t *testing.T) {
	f := newControllerFixture(t)
	f.storeProfiles(t, map[string]wslockremote.Profile{
		"build": {Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self},
		"alias": {Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self},
	})
	raw, _ := wslockremote.AppendHoldContext("", wslockremote.HoldEntry{Profile: "build", Host: "fake-host", RemoteRoot: f.remote, Lane: "heavy", LeaseID: "held"})
	for _, profile := range []string{"build", "alias"} {
		for _, hold := range []bool{false, true} {
			opts := f.opts
			opts.Remote.Profile, opts.Remote.Hold = profile, hold
			opts.Env = append(opts.Env, wslockremote.HoldContextEnv+"="+raw)
			a := f.start(t, opts, lockRemoteControllerDeps{})
			a.wait(t, 2)
			if !strings.Contains(a.stderr.String(), "hold_nesting") {
				t.Fatal(a.stderr.String())
			}
		}
	}
	opts := f.opts
	opts.Env = append(opts.Env, wslockremote.HoldContextEnv+"=bad")
	a := f.start(t, opts, lockRemoteControllerDeps{})
	a.wait(t, 2)
	if !strings.Contains(a.stderr.String(), wslockremote.HoldContextEnv) {
		t.Fatal(a.stderr.String())
	}
	if _, err := os.Stat(f.counter); !os.IsNotExist(err) {
		t.Fatal("guard opened SSH", err)
	}
	// A local-only controller ignores even a malformed remote sentinel.
	opts.Remote = lockRemoteOptions{}
	opts.Env = append(os.Environ(), wslockremote.HoldContextEnv+"=bad")
	opts.Payload = []string{f.self, "remote-fixture", "hold-env", "0"}
	opts.Stdin = nil
	opts.LockRoot = filepath.Join(wstestutil.CanonicalTempDir(t), "local-locks")
	opts.ProfileFile = f.profile
	out, diagnostic := newControllerCapture(), newControllerCapture()
	opts.Stdout, opts.Stderr = out, diagnostic
	if code := runLockController(context.Background(), opts, nil); code != 0 {
		t.Fatal(code, diagnostic.String())
	}
}
