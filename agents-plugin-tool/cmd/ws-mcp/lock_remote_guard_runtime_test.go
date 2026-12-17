package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func directGuardWorker(t *testing.T, guard remoteGuardDeps) *remoteWorkerProcess {
	t.Helper()
	setLockTestHomes(t)
	a, b := net.Pipe()
	nonce, err := wslockremote.NewNonce()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	client := wslockremote.NewConn(a, a, nonce, wslockremote.ConnOptions{})
	if err := client.Start(ctx); err != nil {
		t.Fatal(err)
	}
	lines := make(chan string, 16)
	p := &remoteWorkerProcess{c: client, ctx: ctx, done: make(chan struct{}), lines: lines}
	root := wstestutil.CanonicalTempDir(t)
	profile := filepath.Join(root, "lanes.json")
	controllerPut(t, profile, `{"lanes":{"lane":{"max_concurrent":1}}}`)
	go func() {
		scanner := bufio.NewScanner(client.Channel(wslockremote.ChanStdout))
		for scanner.Scan() {
			lines <- scanner.Text()
		}
	}()
	go func() { _, _ = io.Copy(io.Discard, client.Channel(wslockremote.ChanStderr)) }()
	go func() {
		var diagnostic bytes.Buffer
		code := lockRemoteWorkerWithDeps([]string{"--nonce", nonce.String(), "--lock-root", filepath.Join(root, "locks"), "--profile-file", profile}, b, b, &diagnostic, nil, 0, guard)
		if code != 0 {
			p.err = fmt.Errorf("worker exit %d: %s", code, &diagnostic)
		}
		_ = b.Close()
		close(p.done)
	}()
	t.Cleanup(func() { cancel(); _ = client.Close(); wstestutil.WaitSignal(t, "guard worker joined", p.done) })
	p.control(t, wslockremote.ControlHello)
	return p
}

func assertGuardExit(t *testing.T, m wslockremote.Control, reason, outcome string, code int) {
	t.Helper()
	assertGuardExitProcess(t, m, "app.exe", reason, outcome, code)
}

func assertGuardExitProcess(t *testing.T, m wslockremote.Control, process, reason, outcome string, code int) {
	t.Helper()
	if m.GuardReason != reason || m.GuardProcess != process || m.Outcome != outcome || m.Code != float64(code) {
		t.Fatalf("guard exit=%+v want process=%q reason=%q outcome=%q code=%d", m, process, reason, outcome, code)
	}
}

func TestRemoteGuardPreflightAllModes(t *testing.T) {
	for _, mode := range []string{wslockremote.ModeRun, wslockremote.ModeProbe, wslockremote.ModeHold} {
		t.Run(mode, func(t *testing.T) {
			root := filepath.Join(wstestutil.CanonicalTempDir(t), "absent")
			p := directGuardWorker(t, remoteGuardDeps{Lister: fixedGuardLister("APP")})
			s := remoteStart(t, root, "key", "lane", "hold", 0)
			s.Mode, s.GuardProcesses, s.StdinOpen = mode, []string{"app.exe"}, false
			p.send(t, s)
			notice := p.control(t, wslockremote.ControlNotice)
			if notice.GuardReason != wslock.GuardReasonBlocked || !strings.Contains(notice.Text, "app.exe") {
				t.Fatal(notice)
			}
			assertGuardExit(t, p.control(t, wslockremote.ControlExit), wslock.GuardReasonBlocked, wslock.OutcomeFail, 75)
			p.wait(t, 0)
			pruneExists(t, root, false)
		})
	}
}

func TestRemoteGuardPostQueueRecheck(t *testing.T) {
	for _, mode := range []string{wslockremote.ModeRun, wslockremote.ModeHold} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			lister := guardListerFunc(func() ([]string, error) {
				if calls.Add(1) >= 2 {
					return []string{"app"}, nil
				}
				return nil, nil
			})
			p := directGuardWorker(t, remoteGuardDeps{Lister: lister})
			root := wstestutil.CanonicalTempDir(t)
			s := remoteStart(t, root, "key", "lane", "hold", 0)
			s.Mode, s.GuardProcesses, s.StdinOpen = mode, []string{"app.exe"}, false
			p.send(t, s)
			assertGuardExit(t, p.control(t, wslockremote.ControlExit), wslock.GuardReasonBlocked, wslock.OutcomeFail, 75)
			p.wait(t, 0)
			if calls.Load() != 2 {
				t.Fatal(calls.Load())
			}
			pruneExists(t, filepath.Join(root, ".ws-prune-last"), false)
		})
	}
}

func TestRemoteGuardOverrideBypassesPreflight(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	controllerPut(t, filepath.Join(root, "allow"), "enabled")
	p := directGuardWorker(t, remoteGuardDeps{Lister: guardListerFunc(func() ([]string, error) { return nil, fmt.Errorf("must not enumerate") })})
	s := remoteStart(t, root, "key", "lane", "hold", 0)
	s.GuardProcesses, s.GuardOverrideFile, s.StdinOpen = []string{"app.exe"}, "allow", false
	p.send(t, s)
	p.state(t, "syncing")
	p.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
	p.control(t, wslockremote.ControlExit)
	p.wait(t, 0)
}

func TestRemoteGuardRunInFlightFencesImmediately(t *testing.T) {
	setupSentinelHomeEndpoint(t)
	clock := newControllerTimerClock(time.Unix(1000, 0))
	var active atomic.Bool
	lister := guardListerFunc(func() ([]string, error) {
		if active.Load() {
			return []string{"app"}, nil
		}
		return nil, nil
	})
	p := directGuardWorker(t, remoteGuardDeps{Lister: lister, Clock: clock})
	s := remoteStart(t, wstestutil.CanonicalTempDir(t), "key", "lane", "tree", 0)
	s.GuardProcesses, s.StdinOpen = []string{"app.exe"}, false
	p.send(t, s)
	p.state(t, "syncing")
	p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
	p.state(t, "running")
	ready := spikeResult(t, "guarded tree ready", p.lines)
	if !strings.HasPrefix(ready, "READY ") {
		t.Fatal(ready)
	}
	timer := clock.waitTimer(t, remoteGuardPollInterval)
	for i := 0; i < 2; i++ {
		clock.advanceTimers(t, p.done, remoteGuardPollInterval)
		wstestutil.Wait(t, "guard timer rearmed", func() (bool, string) {
			timer.mu.Lock()
			defer timer.mu.Unlock()
			return !timer.fired, "waiting for Reset after clean poll"
		})
	}
	active.Store(true)
	clock.advanceTimers(t, p.done, remoteGuardPollInterval)
	fetching := p.state(t, "fetching")
	assertGuardExit(t, fetching, wslock.GuardReasonTerminated, wslock.OutcomeFenced, 76)
	p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
	assertGuardExit(t, p.control(t, wslockremote.ControlExit), wslock.GuardReasonTerminated, wslock.OutcomeFenced, 76)
	p.wait(t, 0)
	pruneExists(t, filepath.Join(s.RemoteRoot, ".ws-prune-last"), false)
}

func TestRemoteGuardOutcomeOutranksCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := wstestutil.CanonicalTempDir(t)
	var diagnostic bytes.Buffer
	triggered := make(chan string, 1)
	triggered <- "app.exe"
	notified := false
	opts := lockControllerOptions{Domain: "cbda489f-53f0-4c99-9948-e8058f5f1509", Lane: "lane", LockRoot: root, ProfileFile: filepath.Join(root, "missing"), Executable: self, Env: os.Environ(), Payload: []string{self, "remote-fixture", "hold", "0"}, Stdout: io.Discard, Stderr: &diagnostic}
	code := runLockControllerCore(ctx, isolatedLockOptions(t, opts), nil, lockControllerHooks{
		StartGuard: func(context.Context, wslock.Domain) (<-chan string, func()) { return triggered, cancel },
		OnGuardTerminated: func(proc string) {
			if proc != "app.exe" {
				t.Error(proc)
			}
			notified = true
		},
	})
	if code != 76 || !notified {
		t.Fatalf("code=%d notified=%v stderr=%s", code, notified, &diagnostic)
	}
	outcome, _, ok := wslock.ParseResult(diagnostic.Bytes(), opts.Domain, 76)
	if !ok || outcome != wslock.OutcomeFenced {
		t.Fatal(diagnostic.String())
	}
}

func expectGuardNotice(t *testing.T, p *remoteWorkerProcess, substr string) wslockremote.Control {
	t.Helper()
	for {
		m := p.control(t, wslockremote.ControlNotice)
		if strings.Contains(m.Text, substr) {
			return m
		}
	}
}

func TestRemoteGuardGlobPreflightAllModes(t *testing.T) {
	for _, mode := range []string{wslockremote.ModeRun, wslockremote.ModeProbe, wslockremote.ModeHold} {
		t.Run(mode, func(t *testing.T) {
			root := filepath.Join(wstestutil.CanonicalTempDir(t), "absent")
			p := directGuardWorker(t, remoteGuardDeps{Lister: fixedGuardLister("APP-7.EXE")})
			s := remoteStart(t, root, "key", "lane", "hold", 0)
			s.Mode, s.GuardProcessGlobs, s.StdinOpen = mode, []string{"APP-*.EXE"}, false
			p.send(t, s)
			notice := p.control(t, wslockremote.ControlNotice)
			if notice.GuardReason != wslock.GuardReasonBlocked || !strings.Contains(notice.Text, "APP-*.EXE") {
				t.Fatal(notice)
			}
			assertGuardExitProcess(t, p.control(t, wslockremote.ControlExit), "APP-*.EXE", wslock.GuardReasonBlocked, wslock.OutcomeFail, 75)
			p.wait(t, 0)
			pruneExists(t, root, false)
		})
	}
}

func TestRemoteGuardGlobPostQueueRecheck(t *testing.T) {
	for _, mode := range []string{wslockremote.ModeRun, wslockremote.ModeHold} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			lister := guardListerFunc(func() ([]string, error) {
				if calls.Add(1) >= 2 {
					return []string{"APP-7.EXE"}, nil
				}
				return nil, nil
			})
			p := directGuardWorker(t, remoteGuardDeps{Lister: lister})
			root := wstestutil.CanonicalTempDir(t)
			s := remoteStart(t, root, "key", "lane", "hold", 0)
			s.Mode, s.GuardProcessGlobs, s.StdinOpen = mode, []string{"app-*"}, false
			p.send(t, s)
			assertGuardExitProcess(t, p.control(t, wslockremote.ControlExit), "app-*", wslock.GuardReasonBlocked, wslock.OutcomeFail, 75)
			p.wait(t, 0)
			if calls.Load() != 2 {
				t.Fatal(calls.Load())
			}
			pruneExists(t, filepath.Join(root, ".ws-prune-last"), false)
		})
	}
}

func TestRemoteGuardGlobOverrideBypassesPreflight(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	controllerPut(t, filepath.Join(root, "allow"), "enabled")
	p := directGuardWorker(t, remoteGuardDeps{Lister: guardListerFunc(func() ([]string, error) { return nil, fmt.Errorf("must not enumerate") })})
	s := remoteStart(t, root, "key", "lane", "hold", 0)
	s.GuardProcessGlobs, s.GuardOverrideFile, s.StdinOpen = []string{"app-*"}, "allow", false
	p.send(t, s)
	p.state(t, "syncing")
	p.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
	p.control(t, wslockremote.ControlExit)
	p.wait(t, 0)
}

func TestRemoteGuardGlobRunInFlightFencesImmediately(t *testing.T) {
	setupSentinelHomeEndpoint(t)
	clock := newControllerTimerClock(time.Unix(1000, 0))
	var active atomic.Bool
	lister := guardListerFunc(func() ([]string, error) {
		if active.Load() {
			return []string{"APP-7.EXE"}, nil
		}
		return nil, nil
	})
	p := directGuardWorker(t, remoteGuardDeps{Lister: lister, Clock: clock})
	s := remoteStart(t, wstestutil.CanonicalTempDir(t), "key", "lane", "tree", 0)
	s.GuardProcessGlobs, s.StdinOpen = []string{"app-*"}, false
	p.send(t, s)
	p.state(t, "syncing")
	p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
	p.state(t, "running")
	ready := spikeResult(t, "guarded tree ready", p.lines)
	if !strings.HasPrefix(ready, "READY ") {
		t.Fatal(ready)
	}
	timer := clock.waitTimer(t, remoteGuardPollInterval)
	for i := 0; i < 2; i++ {
		clock.advanceTimers(t, p.done, remoteGuardPollInterval)
		waitGuardTimerRearmed(t, timer)
	}
	active.Store(true)
	clock.advanceTimers(t, p.done, remoteGuardPollInterval)
	fetching := p.state(t, "fetching")
	assertGuardExitProcess(t, fetching, "app-*", wslock.GuardReasonTerminated, wslock.OutcomeFenced, 76)
	p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
	assertGuardExitProcess(t, p.control(t, wslockremote.ControlExit), "app-*", wslock.GuardReasonTerminated, wslock.OutcomeFenced, 76)
	p.wait(t, 0)
	pruneExists(t, filepath.Join(s.RemoteRoot, ".ws-prune-last"), false)
}

func TestRemoteGuardGlobRunWatcherErrorsThenMatch(t *testing.T) {
	setupSentinelHomeEndpoint(t)
	clock := newControllerTimerClock(time.Unix(1000, 0))
	var mode atomic.Int32
	lister := guardListerFunc(func() ([]string, error) {
		switch mode.Load() {
		case 0:
			return nil, nil
		case 1:
			return nil, errors.New("injected watcher lister failure")
		default:
			return []string{"APP-7.EXE"}, nil
		}
	})
	p := directGuardWorker(t, remoteGuardDeps{Lister: lister, Clock: clock})
	s := remoteStart(t, wstestutil.CanonicalTempDir(t), "key", "lane", "tree", 0)
	s.GuardProcessGlobs, s.StdinOpen = []string{"app-*"}, false
	p.send(t, s)
	p.state(t, "syncing")
	p.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
	p.state(t, "running")
	ready := spikeResult(t, "guarded tree ready", p.lines)
	if !strings.HasPrefix(ready, "READY ") {
		t.Fatal(ready)
	}
	timer := clock.waitTimer(t, remoteGuardPollInterval)
	mode.Store(1)
	clock.advanceTimers(t, p.done, remoteGuardPollInterval)
	if notice := expectGuardNotice(t, p, "injected watcher lister failure"); !strings.Contains(notice.Text, "injected watcher lister failure") {
		t.Fatal(notice)
	}
	waitGuardTimerRearmed(t, timer)
	mode.Store(2)
	clock.advanceTimers(t, p.done, remoteGuardPollInterval)
	fetching := p.state(t, "fetching")
	assertGuardExitProcess(t, fetching, "app-*", wslock.GuardReasonTerminated, wslock.OutcomeFenced, 76)
	p.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
	assertGuardExitProcess(t, p.control(t, wslockremote.ControlExit), "app-*", wslock.GuardReasonTerminated, wslock.OutcomeFenced, 76)
	p.wait(t, 0)
	pruneExists(t, filepath.Join(s.RemoteRoot, ".ws-prune-last"), false)
}
