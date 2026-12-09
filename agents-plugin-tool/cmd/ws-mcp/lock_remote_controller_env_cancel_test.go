package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func init() {
	if os.Getenv("LOCK_REMOTE_TEST_FAKE_SSH") != "1" || len(os.Args) < 2 || os.Args[1] != "-T" {
		return
	}
	argv := os.Args[1:]
	for len(argv) > 0 && argv[0] != "--" {
		argv = argv[1:]
	}
	if len(argv) < 7 {
		os.Exit(80)
	}
	argv = argv[2:] // --, host, bin, lock-remote-worker, --nonce, <nonce>, ...
	nonce, err := wslockremote.ParseNonce(argv[3])
	if err != nil {
		os.Exit(86)
	}
	mode := os.Getenv("LOCK_REMOTE_TEST_MODE")
	c := wslockremote.NewConn(os.Stdin, os.Stdout, nonce, wslockremote.ConnOptions{})
	_ = c.Start(context.Background())
	hello := wslockremote.Control{
		Type:     wslockremote.ControlHello,
		Version:  wslockremote.ProtocolVersion,
		Features: []string{"deadline", "fetch_always"},
	}
	if goos := os.Getenv("LOCK_REMOTE_TEST_OS"); goos != "" {
		hello.OS = goos
	}
	if features := os.Getenv("LOCK_REMOTE_TEST_FEATURES"); features != "" {
		hello.Features = strings.Split(features, ",")
	}
	_ = c.SendControl(hello)
	if mode == "close-stdin" {
		// Close only stdin while keeping stdout open so the controller's next
		// frame write fails with a pipe error instead of waiting for EOF.
		_ = os.Stdin.Close()
		<-c.Done()
		os.Exit(1)
	}
	_, ok := <-c.Controls()
	if !ok {
		_ = c.Close()
		os.Exit(1)
	}
	if mode == "guard-blocked" {
		_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlExit, Code: 75, Outcome: wslock.OutcomeFail, GuardReason: wslock.GuardReasonBlocked, GuardProcess: "app"})
		_ = c.Close()
		os.Exit(0)
	}
	if mode == "guard-terminated" {
		_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "syncing"})
		<-c.Controls()
		_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "running"})
		_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "fetching", Code: 76, Outcome: wslock.OutcomeFenced, GuardReason: wslock.GuardReasonTerminated, GuardProcess: "app"})
		for req := range c.Controls() {
			if req.Type == wslockremote.ControlFinish {
				_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlExit, Code: 76, Outcome: wslock.OutcomeFenced, GuardReason: wslock.GuardReasonTerminated, GuardProcess: "app"})
				break
			}
		}
		_ = c.Close()
		os.Exit(0)
	}
	if mode == "fetching-disconnect" {
		code := remoteTestCodeEnv()
		_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "syncing"})
		_, _ = <-c.Controls()
		_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "running"})
		_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "fetching", Code: code, Outcome: wslock.OutcomeFail})
		_ = c.Close()
		os.Exit(1)
	}
	if mode == "native-exit" {
		code := remoteTestCodeEnv()
		_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "syncing"})
		_, _ = <-c.Controls()
		_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "running"})
		_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "fetching", Code: code, Outcome: wslock.OutcomeFail})
		for req := range c.Controls() {
			if req.Type == wslockremote.ControlFinish {
				_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlExit, Code: code, Outcome: wslock.OutcomeFail})
				break
			}
		}
		_ = c.Close()
		os.Exit(0)
	}
	if mode == "cancel-stalled" {
		_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "syncing"})
		_, _ = <-c.Controls()
		_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "running"})
		_, _ = c.Channel(wslockremote.ChanStdout).Write([]byte("READY\n"))
		for req := range c.Controls() {
			if req.Type == wslockremote.ControlCancel {
				_, _ = c.Channel(wslockremote.ChanStderr).Write([]byte("CANCEL_SEEN\n"))
			}
		}
		_ = c.Close()
		os.Exit(0)
	}
	if mode == "gated-fetch" {
		_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "syncing"})
		_, _ = <-c.Controls()
		_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "running"})
		_, _ = c.Channel(wslockremote.ChanStdout).Write([]byte("READY\n"))
		for req := range c.Controls() {
			switch req.Type {
			case wslockremote.ControlCancel:
				_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "fetching", Code: -1, Outcome: wslock.OutcomeStopped})
			case wslockremote.ControlOpen:
				_, _ = c.Channel(wslockremote.ChanStderr).Write([]byte("FETCH_GATED\n"))
				stdinCh := c.Channel(wslockremote.ChanStdin)
				buf := make([]byte, 1)
				for {
					n, err := stdinCh.Read(buf)
					if n > 0 && buf[0] == 'P' {
						_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlNotice, Text: "FETCH_STILL_OPEN"})
						break
					}
					if err != nil {
						break
					}
				}
				_, _ = io.Copy(io.Discard, stdinCh)
				if err := (wslockremote.Workspace{Root: os.Getenv("LOCK_REMOTE_TEST_FETCH_ROOT")}).ServeOpen(context.Background(), c.Channel(req.Channel), req); err != nil {
					_ = c.Close()
					os.Exit(88)
				}
			case wslockremote.ControlFinish:
				_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlExit, Code: -1, Signal: "canceled", Outcome: wslock.OutcomeStopped})
				_ = c.Close()
				os.Exit(0)
			}
		}
		_ = c.Close()
		os.Exit(1)
	}
	if mode == "bad-exit" {
		_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "syncing"})
		_, _ = <-c.Controls()
		_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "running"})
		_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlState, State: "fetching", Outcome: wslock.OutcomeFail})
		for req := range c.Controls() {
			if req.Type == wslockremote.ControlFinish {
				var bad any = os.Getenv("LOCK_REMOTE_TEST_BAD_CODE")
				if f, err := strconv.ParseFloat(os.Getenv("LOCK_REMOTE_TEST_BAD_CODE"), 64); err == nil {
					bad = f
				}
				_ = c.SendControl(wslockremote.Control{Type: wslockremote.ControlExit, Code: bad, Outcome: wslock.OutcomeFail})
				// Keep stdin open until the controller rejects the exit frame.
				// Closing now can make a queued controller write win with EPIPE.
			}
		}
		_ = c.Close()
		os.Exit(0)
	}
	_ = c.Close()
	os.Exit(1)
}

func remoteTestCodeEnv() float64 {
	v, err := strconv.ParseFloat(os.Getenv("LOCK_REMOTE_TEST_CODE"), 64)
	if err != nil {
		os.Exit(87)
	}
	return v
}

func remoteTestEnv(f *controllerFixture, mode string, extra ...string) []string {
	var env []string
	for _, entry := range f.opts.Env {
		if !strings.HasPrefix(entry, "LOCK_CONTROLLER_FAKE_SSH=") {
			env = append(env, entry)
		}
	}
	env = append(env, "LOCK_REMOTE_TEST_FAKE_SSH=1", "LOCK_REMOTE_TEST_MODE="+mode)
	return append(env, extra...)
}

func TestLockRemoteControllerEnvOverlay(t *testing.T) {
	t.Run("explicit-only", func(t *testing.T) {
		f := newControllerFixture(t)
		startPath := filepath.Join(wstestutil.CanonicalTempDir(t), "start.json")
		opts := f.opts
		opts.Env = append(opts.Env,
			"CONTROLLER_ONLY_VAR=must-not-leak",
			"LOCK_CONTROLLER_PROTOCOL=fetch-failure",
			"LOCK_CONTROLLER_START="+startPath,
		)
		opts.Remote.Env = map[string]string{"FROM_GO": "base", "OVERRIDE_ME": "old"}
		opts.Remote.EnvJSON = `{"OVERRIDE_ME":"new","EXPLICIT_OVERLAY":"from_json","EMPTY_VAR":""}`

		a := f.start(t, opts, lockRemoteControllerDeps{})
		a.wait(t, 23)

		body, err := os.ReadFile(startPath)
		if err != nil {
			t.Fatal(err)
		}
		var framed wslockremote.Control
		if err := json.Unmarshal(body, &framed); err != nil {
			t.Fatal(err)
		}
		want := map[string]string{
			"FROM_GO":          "base",
			"OVERRIDE_ME":      "new",
			"EXPLICIT_OVERLAY": "from_json",
			"EMPTY_VAR":        "",
		}
		if len(framed.Env) != len(want) {
			t.Fatalf("framed.Env=%v want=%v", framed.Env, want)
		}
		for k, v := range want {
			if got, ok := framed.Env[k]; !ok || got != v {
				t.Fatalf("framed.Env[%q]=%q(%v) want=%q", k, got, ok, v)
			}
		}
		if _, leaked := framed.Env["CONTROLLER_ONLY_VAR"]; leaked {
			t.Fatalf("controller env leaked into start: %v", framed.Env)
		}
	})

	t.Run("real-worker-receives-overlay", func(t *testing.T) {
		f := newControllerFixture(t)
		opts := f.opts
		opts.Remote.Shell = true
		opts.Remote.EnvJSON = `{"WS_REMOTE_OVERLAY_CHECK":"release-check"}`
		opts.Payload = []string{`printf "%s" "$WS_REMOTE_OVERLAY_CHECK"`}
		opts.Stdin = nil
		a := f.start(t, opts, lockRemoteControllerDeps{})
		a.wait(t, 0)
		if !strings.Contains(a.out.String(), "release-check") {
			t.Fatalf("stdout=%q stderr=%q", a.out.String(), a.stderr.String())
		}
	})

	t.Run("invalid-env-json", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			raw  string
		}{
			{"null", "null"},
			{"array", `["A"]`},
			{"number", "123"},
			{"whitespace", "   "},
			{"malformed", `{"A":`},
			{"trailing", `{"A":"1"}{}`},
			{"null-value", `{"A":null}`},
			{"nonstring-value", `{"A":42}`},
			{"empty-key", `{"":"v"}`},
			{"equals-in-key", `{"A=B":"v"}`},
			{"nul-in-value", `{"A":"v\u0000x"}`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f := newControllerFixture(t)
				opts := f.opts
				opts.Remote.EnvJSON = tc.raw
				a := f.start(t, opts, lockRemoteControllerDeps{})
				a.wait(t, 2)
				if _, err := os.Stat(f.counter); !os.IsNotExist(err) {
					t.Fatalf("SSH invoked for invalid env json %s", tc.name)
				}
			})
		}
	})
}

func TestLockRemoteControllerTimeoutSet(t *testing.T) {
	for _, tc := range []struct {
		name       string
		timeout    time.Duration
		timeoutSet bool
		wantSec    int
	}{
		{"omitted-inherits-default", 0, false, 3},
		{"explicit-zero-disables-default", 0, true, 0},
		{"explicit-nonzero", 7 * time.Second, true, 7},
		{"direct-nonzero-without-flag", 5 * time.Second, false, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newControllerFixture(t)
			f.storeProfiles(t, map[string]wslockremote.Profile{
				"build": {Host: "fake-host", RemoteRoot: f.remote, RemoteBinPath: f.self, DefaultTimeoutSec: 3},
			})
			startPath := filepath.Join(wstestutil.CanonicalTempDir(t), "start.json")
			opts := f.opts
			opts.Timeout = tc.timeout
			opts.Remote.TimeoutSet = tc.timeoutSet
			opts.Env = append(opts.Env, "LOCK_CONTROLLER_PROTOCOL=fetch-failure", "LOCK_CONTROLLER_START="+startPath)

			_, start, err := prepareLockRemote(&opts)
			if err != nil {
				t.Fatalf("prepareLockRemote: %v", err)
			}
			if start.TimeoutSec != tc.wantSec || opts.Timeout != time.Duration(tc.wantSec)*time.Second {
				t.Fatalf("start.TimeoutSec=%d opts.Timeout=%v want=%ds", start.TimeoutSec, opts.Timeout, tc.wantSec)
			}

			events := make(chan wsdashboard.LockWakeBody, 128)
			a := f.start(t, opts, lockRemoteControllerDeps{Wakes: controllerWakeEvents(events)})
			a.wait(t, 23)

			body, err := os.ReadFile(startPath)
			var framed wslockremote.Control
			if err != nil || json.Unmarshal(body, &framed) != nil || framed.TimeoutSec != tc.wantSec {
				t.Fatalf("framed=%s err=%v", body, err)
			}
			var final wsdashboard.LockWakeBody
			for final.FinishedAt == 0 {
				final = spikeResult(t, "terminal wake", events)
			}
			if final.TimeoutSec != tc.wantSec {
				t.Fatalf("wake TimeoutSec=%d want=%d", final.TimeoutSec, tc.wantSec)
			}
		})
	}
}

func TestLockRemoteControllerCancelChannel(t *testing.T) {
	f := newControllerFixture(t)
	cancelCh := make(chan struct{})
	opts := f.opts
	opts.Remote.Cancel = cancelCh
	opts.Payload = []string{f.self, "remote-fixture", "hold", "0"}

	events := make(chan wsdashboard.LockWakeBody, 128)
	a := f.start(t, opts, lockRemoteControllerDeps{Wakes: controllerWakeEvents(events)})
	a.out.line(t, "READY ")

	close(cancelCh)
	wantCode := lockSignalCode(os.Interrupt)
	a.wait(t, wantCode)
	outcome, _, ok := wslock.ParseResult([]byte(a.stderr.String()), opts.Domain, wantCode)
	if !ok || outcome != wslock.OutcomeStopped {
		t.Fatalf("stderr=%s", a.stderr.String())
	}
	remoteEmpty(t, f.root, opts.Lane, opts.Domain)
}

func TestLockRemoteControllerOversizedAndSendError(t *testing.T) {
	t.Run("oversized-shell-rejected-before-ssh", func(t *testing.T) {
		f := newControllerFixture(t)
		opts := f.opts
		opts.Remote.Shell = true
		opts.Payload = []string{strings.Repeat("x", wslockremote.MaxFramePayload)}
		a := f.start(t, opts, lockRemoteControllerDeps{})
		a.wait(t, 2)
		if !strings.Contains(a.stderr.String(), "exceeds max frame size") {
			t.Fatalf("stderr=%s", a.stderr.String())
		}
		if _, err := os.Stat(f.counter); !os.IsNotExist(err) {
			t.Fatalf("SSH invoked for oversized shell")
		}
	})

	t.Run("oversized-env-rejected-before-ssh", func(t *testing.T) {
		f := newControllerFixture(t)
		opts := f.opts
		opts.Remote.Env = map[string]string{"BIG": strings.Repeat("v", wslockremote.MaxFramePayload)}
		a := f.start(t, opts, lockRemoteControllerDeps{})
		a.wait(t, 2)
		if _, err := os.Stat(f.counter); !os.IsNotExist(err) {
			t.Fatalf("SSH invoked for oversized env")
		}
	})

	t.Run("writer-send-error-start", func(t *testing.T) {
		f := newControllerFixture(t)
		opts := f.opts
		opts.Env = remoteTestEnv(f, "wait-start")
		a := f.start(t, opts, lockRemoteControllerDeps{
			SendControl: func(_ *wslockremote.Conn, m wslockremote.Control) error {
				if m.Type == wslockremote.ControlStart {
					return errors.New("injected start send failure")
				}
				return nil
			},
		})
		a.wait(t, 3)
		if !strings.Contains(a.stderr.String(), "injected start send failure") {
			t.Fatalf("stderr=%s", a.stderr.String())
		}
	})

	t.Run("writer-send-error-run", func(t *testing.T) {
		f := newControllerFixture(t)
		opts := f.opts
		opts.Env = remoteTestEnv(f, "native-exit", "LOCK_REMOTE_TEST_CODE=0")
		a := f.start(t, opts, lockRemoteControllerDeps{
			SendControl: func(c *wslockremote.Conn, m wslockremote.Control) error {
				if m.Type == wslockremote.ControlRun {
					return errors.New("injected run send failure")
				}
				return c.SendControl(m)
			},
		})
		a.wait(t, 3)
		if !strings.Contains(a.stderr.String(), "injected run send failure") {
			t.Fatalf("stderr=%s", a.stderr.String())
		}
	})

	t.Run("real-pipe-epipe-writer-error", func(t *testing.T) {
		f := newControllerFixture(t)
		opts := f.opts
		opts.Env = remoteTestEnv(f, "close-stdin")
		a := f.start(t, opts, lockRemoteControllerDeps{})
		a.wait(t, 3)
		if !strings.Contains(a.stderr.String(), "remote worker connection lost") {
			t.Fatalf("stderr=%s", a.stderr.String())
		}
	})
}

func TestLockRemoteControllerWindowsExitAndDisconnect(t *testing.T) {
	for _, tc := range []struct {
		name       string
		native     int64
		wantExit   int
		wantNative string
	}{
		{"code-256", 256, 1, "256"},
		{"uint32-c0000005", 3221225477, 1, "3221225477"},
		{"int32-negative-c0000005", -1073741819, 1, "-1073741819"},
		{"negative-one", -1, 1, "-1"},
		{"int32-min", math.MinInt32, 1, strconv.FormatInt(math.MinInt32, 10)},
		{"uint32-max", math.MaxUint32, 1, strconv.FormatInt(math.MaxUint32, 10)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newControllerFixture(t)
			opts := f.opts
			opts.Domain = uuid.NewString()
			opts.Env = remoteTestEnv(f, "native-exit", "LOCK_REMOTE_TEST_CODE="+tc.wantNative)
			events := make(chan wsdashboard.LockWakeBody, 128)

			a := f.start(t, opts, lockRemoteControllerDeps{Wakes: controllerWakeEvents(events)})
			a.wait(t, tc.wantExit)

			outcome, _, ok := wslock.ParseResult([]byte(a.stderr.String()), opts.Domain, tc.wantExit)
			if !ok || outcome != wslock.OutcomeFail {
				t.Fatalf("stderr=%s", a.stderr.String())
			}
			var final wsdashboard.LockWakeBody
			for final.FinishedAt == 0 {
				final = spikeResult(t, "terminal wake", events)
			}
			if final.Event != "released" || final.Outcome != wslock.OutcomeFail {
				t.Fatalf("final wake=%+v", final)
			}
			if strconv.IntSize == 64 && (final.ExitCode == nil || *final.ExitCode != int(tc.native)) {
				t.Fatalf("wake ExitCode=%v want=%d", final.ExitCode, tc.native)
			}
			var remote map[string]json.RawMessage
			if err := json.Unmarshal(final.Remote, &remote); err != nil {
				t.Fatalf("remote=%s err=%v", final.Remote, err)
			}
			if string(remote["code"]) != tc.wantNative {
				t.Fatalf("remote.code=%s want=%s", remote["code"], tc.wantNative)
			}
		})
	}

	t.Run("invalid-exit-codes-rejected", func(t *testing.T) {
		for _, bad := range []string{"-2147483649", "4294967296", "1.5", "notanumber"} {
			t.Run(bad, func(t *testing.T) {
				f := newControllerFixture(t)
				opts := f.opts
				opts.Env = remoteTestEnv(f, "bad-exit", "LOCK_REMOTE_TEST_BAD_CODE="+bad)
				a := f.start(t, opts, lockRemoteControllerDeps{})
				a.wait(t, 3)
				if !strings.Contains(a.stderr.String(), "invalid remote exit code") {
					t.Fatalf("stderr=%s", a.stderr.String())
				}
			})
		}
	})

	t.Run("fetching-disconnect-preserves-native-with-canceled-wake", func(t *testing.T) {
		f := newControllerFixture(t)
		opts := f.opts
		opts.Domain = uuid.NewString()
		opts.Env = remoteTestEnv(f, "fetching-disconnect", "LOCK_REMOTE_TEST_CODE=3221225477")
		events := make(chan wsdashboard.LockWakeBody, 128)

		a := f.start(t, opts, lockRemoteControllerDeps{Wakes: controllerWakeEvents(events)})
		a.wait(t, 1)

		outcome, _, ok := wslock.ParseResult([]byte(a.stderr.String()), opts.Domain, 1)
		if !ok || outcome != wslock.OutcomeFail {
			t.Fatalf("stderr=%s", a.stderr.String())
		}
		close(events)
		var last wsdashboard.LockWakeBody
		for ev := range events {
			if ev.Event == "released" {
				t.Fatalf("unexpected released wake without ControlExit: %+v", ev)
			}
			last = ev
		}
		if last.Event != "canceled" || last.Outcome != wslock.OutcomeFail {
			t.Fatalf("last wake=%+v", last)
		}
		if strconv.IntSize == 64 && (last.ExitCode == nil || *last.ExitCode != 3221225477) {
			t.Fatalf("last wake ExitCode=%v want=3221225477", last.ExitCode)
		}
		var remote map[string]json.RawMessage
		if err := json.Unmarshal(last.Remote, &remote); err != nil || string(remote["code"]) != "3221225477" || string(remote["cleanup_acknowledged"]) == "true" {
			t.Fatalf("last remote=%s err=%v", last.Remote, err)
		}
	})
}

func TestLockRemoteControllerStartFrameHelper(t *testing.T) {
	small := wslockremote.Control{Type: wslockremote.ControlStart, Shell: "echo ok"}
	if err := validateLockRemoteStartFrame(small); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var buf bytes.Buffer
	_ = json.NewEncoder(&buf).Encode(small)
	if buf.Len() > wslockremote.MaxFramePayload {
		t.Fatal("unexpected size")
	}
	big := wslockremote.Control{Type: wslockremote.ControlStart, Shell: strings.Repeat("a", wslockremote.MaxFramePayload)}
	if err := validateLockRemoteStartFrame(big); err == nil {
		t.Fatal("expected oversized error")
	}
}

type controllerTimer struct {
	clock     *controllerTimerClock
	duration  time.Duration
	deadline  time.Time
	ch        chan time.Time
	mu        sync.Mutex
	stopped   atomic.Bool
	fired     bool
	stoppedCh chan struct{}
	stopOnce  sync.Once
}

func (t *controllerTimer) C() <-chan time.Time { return t.ch }

func (t *controllerTimer) Stop() bool {
	t.mu.Lock()
	wasActive := !t.stopped.Swap(true) && !t.fired
	t.stopOnce.Do(func() { close(t.stoppedCh) })
	t.mu.Unlock()
	return wasActive
}

func (t *controllerTimer) Reset(d time.Duration) bool {
	now := t.clock.Now()
	t.mu.Lock()
	wasActive := !t.stopped.Swap(false) && !t.fired
	t.duration = d
	t.deadline = now.Add(d)
	t.fired = false
	t.mu.Unlock()
	return wasActive
}

type controllerTimerClock struct {
	mu      sync.Mutex
	now     time.Time
	ticks   chan time.Time
	ready   chan struct{}
	once    sync.Once
	nowAck  chan struct{}
	timers  []*controllerTimer
	timerCh chan *controllerTimer
}

func newControllerTimerClock(start time.Time) *controllerTimerClock {
	return &controllerTimerClock{
		now:     start,
		ticks:   make(chan time.Time),
		ready:   make(chan struct{}),
		nowAck:  make(chan struct{}, 1),
		timerCh: make(chan *controllerTimer, 16),
	}
}

func (c *controllerTimerClock) Now() time.Time {
	c.mu.Lock()
	now := c.now
	c.mu.Unlock()
	select {
	case c.nowAck <- struct{}{}:
	default:
	}
	return now
}

func (c *controllerTimerClock) NewTicker(time.Duration) wslockremote.Ticker {
	c.once.Do(func() { close(c.ready) })
	return controllerTicker{c.ticks}
}

func (c *controllerTimerClock) NewTimer(d time.Duration) wslockremote.Timer {
	c.mu.Lock()
	tm := &controllerTimer{
		clock:     c,
		duration:  d,
		deadline:  c.now.Add(d),
		ch:        make(chan time.Time),
		stoppedCh: make(chan struct{}),
	}
	c.timers = append(c.timers, tm)
	c.mu.Unlock()
	c.timerCh <- tm
	return tm
}

func (c *controllerTimerClock) waitTimer(t *testing.T, want time.Duration) *controllerTimer {
	t.Helper()
	deadline := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer deadline.Stop()
	for {
		select {
		case tm := <-c.timerCh:
			if tm.duration == want {
				return tm
			}
		case <-deadline.C:
			t.Fatalf("timed out waiting for injected timer %v", want)
			return nil
		}
	}
}

func (c *controllerTimerClock) advanceTimers(t *testing.T, done <-chan struct{}, d time.Duration) time.Time {
	t.Helper()
	c.mu.Lock()
	c.now = c.now.Add(d)
	now := c.now
	var due []*controllerTimer
	for _, tm := range c.timers {
		tm.mu.Lock()
		if !tm.stopped.Load() && !tm.fired && !tm.deadline.After(now) {
			tm.fired = true
			due = append(due, tm)
		}
		tm.mu.Unlock()
	}
	c.mu.Unlock()

	deadline := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer deadline.Stop()
	for _, tm := range due {
		select {
		case tm.ch <- now:
		case <-done:
			t.Fatalf("controller exited before consuming fired timer %v", tm.duration)
		case <-deadline.C:
			t.Fatalf("timed out waiting for controller to consume fired timer %v", tm.duration)
		}
	}
	return now
}

func (c *controllerTimerClock) ackWatchdogTick(t *testing.T, done <-chan struct{}, now time.Time) {
	t.Helper()
	for {
		select {
		case <-c.nowAck:
		default:
			goto sendFirst
		}
	}
sendFirst:
	deadline := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer deadline.Stop()
	select {
	case c.ticks <- now:
	case <-done:
		t.Fatal("controller exited before watchdog consumed tick")
	case <-deadline.C:
		t.Fatal("timed out waiting for watchdog to consume tick")
	}
	select {
	case <-c.nowAck:
	case <-done:
		t.Fatal("controller exited during watchdog tick evaluation")
	case <-deadline.C:
		t.Fatal("timed out waiting for watchdog clock read acknowledgement")
	}
	select {
	case c.ticks <- now:
	case <-done:
		t.Fatal("controller exited after evaluating watchdog tick")
	case <-deadline.C:
		t.Fatal("timed out waiting for watchdog to return to select")
	}
}

func TestLockRemoteControllerCancelAndGatedFetch(t *testing.T) {
	t.Run("stop-grace-fires-when-worker-stalls-before-fetching", func(t *testing.T) {
		f := newControllerFixture(t)
		cancelCh := make(chan struct{})
		opts := f.opts
		opts.Domain = uuid.NewString()
		opts.Remote.Cancel = cancelCh
		opts.Env = remoteTestEnv(f, "cancel-stalled")

		clock := newControllerTimerClock(time.Unix(20, 0))
		a := f.start(t, opts, lockRemoteControllerDeps{
			Clock:     clock,
			Keepalive: time.Minute,
		})
		wstestutil.WaitSignal(t, "watchdog initialized", clock.ready)
		helloTimer := clock.waitTimer(t, time.Minute)
		wstestutil.WaitSignal(t, "hello timer stopped", helloTimer.stoppedCh)
		a.out.line(t, "READY")

		close(cancelCh)
		a.stderr.line(t, "CANCEL_SEEN")
		stopTimer := clock.waitTimer(t, lockRemoteStopTimeout)
		if stopTimer.stopped.Load() {
			t.Fatal("stop timer stopped before entering fetching")
		}

		clock.advanceTimers(t, a.done, lockRemoteStopTimeout)
		wantCode := lockSignalCode(os.Interrupt)
		a.wait(t, wantCode)
		outcome, _, ok := wslock.ParseResult([]byte(a.stderr.String()), opts.Domain, wantCode)
		if !ok || outcome != wslock.OutcomeStopped {
			t.Fatalf("result=%s", a.stderr.String())
		}
	})

	t.Run("gated-fetch-survives-past-stop-grace", func(t *testing.T) {
		f := newControllerFixture(t)
		fetchRoot := wstestutil.CanonicalTempDir(t)
		controllerPut(t, filepath.Join(fetchRoot, "tree", "result"), "fetched-after-cancel")

		pr, pw := io.Pipe()
		t.Cleanup(func() { _ = pw.Close(); _ = pr.Close() })
		cancelCh := make(chan struct{})
		opts := f.opts
		opts.Domain = uuid.NewString()
		opts.Stdin = pr
		opts.Remote.Cancel = cancelCh
		opts.Remote.Fetch = []string{"tree"}
		opts.Env = remoteTestEnv(f, "gated-fetch", "LOCK_REMOTE_TEST_FETCH_ROOT="+fetchRoot)

		clock := newControllerTimerClock(time.Unix(20, 0))
		events := make(chan wsdashboard.LockWakeBody, 128)
		a := f.start(t, opts, lockRemoteControllerDeps{
			Clock:     clock,
			Keepalive: time.Minute,
			Wakes:     controllerWakeEvents(events),
		})
		wstestutil.WaitSignal(t, "watchdog initialized", clock.ready)
		helloTimer := clock.waitTimer(t, time.Minute)
		wstestutil.WaitSignal(t, "hello timer stopped", helloTimer.stoppedCh)
		a.out.line(t, "READY")

		close(cancelCh)
		a.stderr.line(t, "FETCH_GATED")

		stopTimer := clock.waitTimer(t, lockRemoteStopTimeout)
		wstestutil.WaitSignal(t, "stop timer stopped on fetching", stopTimer.stoppedCh)

		// Advance deterministic fake clock past 5s holder grace and 8s stop timer window,
		// requiring both watchdog consumption acknowledgement and live controller notice delivery.
		now := clock.advanceTimers(t, a.done, 10*time.Second)
		clock.ackWatchdogTick(t, a.done, now)

		if _, err := io.WriteString(pw, "P"); err != nil {
			t.Fatalf("probe write failed: %v", err)
		}
		a.stderr.line(t, "ws-mcp lock: notice: FETCH_STILL_OPEN")

		_ = pw.Close()
		wantCode := lockSignalCode(os.Interrupt)
		a.wait(t, wantCode)

		outcome, status, ok := wslock.ParseResult([]byte(a.stderr.String()), opts.Domain, wantCode)
		if !ok || outcome != wslock.OutcomeStopped || status == nil || status.State != wslock.FetchOK {
			t.Fatalf("result=%s status=%+v", a.stderr.String(), status)
		}
		raw, err := os.ReadFile(filepath.Join(f.work, "tree", "result"))
		if err != nil || string(raw) != "fetched-after-cancel" {
			t.Fatalf("fetched file=%q err=%v", raw, err)
		}
		var final wsdashboard.LockWakeBody
		for final.FinishedAt == 0 {
			final = spikeResult(t, "terminal wake", events)
		}
		if final.Outcome != wslock.OutcomeStopped || final.FetchStatus == nil || final.FetchStatus.State != wslock.FetchOK {
			t.Fatalf("final wake=%+v", final)
		}
		var remote map[string]json.RawMessage
		if err := json.Unmarshal(final.Remote, &remote); err != nil || string(remote["cleanup_acknowledged"]) != "true" {
			t.Fatalf("final remote=%s err=%v", final.Remote, err)
		}
	})
}

func TestLockRemoteControllerEnvOverlayReachesPayload(t *testing.T) {
	f := newControllerFixture(t)
	controllerPut(t, filepath.Join(f.work, "tree", "input"), "source")
	opts := f.opts
	opts.Remote.Sync = []string{"tree"}
	opts.Env = append(opts.Env, "REMOTE_OVERRIDE=controller-value")
	opts.Remote.EnvJSON = "{\"REMOTE_OVERRIDE\":\"explicit-overlay\"}"
	a := f.start(t, opts, lockRemoteControllerDeps{})
	a.wait(t, 0)
	if !strings.Contains(a.out.String(), "\"REMOTE_OVERRIDE\":\"explicit-overlay\"") {
		t.Fatalf("explicit overlay did not reach remote payload: %s", a.out.String())
	}
}
