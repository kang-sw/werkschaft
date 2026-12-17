//go:build linux || windows

package main

import (
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/cpubudget"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRemoteGuardProbeInFlightFencesImmediately(t *testing.T) {
	clock := newControllerTimerClock(time.Unix(1000, 0))
	var active atomic.Bool
	lister := guardListerFunc(func() ([]string, error) {
		if active.Load() {
			return []string{"app"}, nil
		}
		return nil, nil
	})
	cpuClock := &probeCPUClock{ticks: make(chan time.Time), samples: make(chan struct{}, 1)}
	s := remoteStart(t, wstestutil.CanonicalTempDir(t), "key", "lane", "hold", 0)
	s.Mode, s.GuardProcesses, s.StdinOpen = wslockremote.ModeProbe, []string{"app.exe"}, false
	s.Argv = []string{os.Args[0], "probe-fixture", "root"}
	p := directProbe(t, s, remoteProbeDeps{Guard: remoteGuardDeps{Lister: lister, Clock: clock}, CPUClock: cpuClock, Sampler: func(*remoteProbeTree) (cpubudget.Sampler, error) { return cpuClock, nil }})
	p.state(t, "running")
	probeTreePIDs(t, spikeResult(t, "guarded probe tree ready", p.lines))
	clock.waitTimer(t, remoteGuardPollInterval)
	active.Store(true)
	clock.advanceTimers(t, p.done, remoteGuardPollInterval)
	assertGuardExit(t, p.control(t, wslockremote.ControlExit), wslock.GuardReasonTerminated, wslock.OutcomeFenced, 76)
	p.wait(t, 0)
}

func TestRemoteGuardGlobProbeInFlightFencesImmediately(t *testing.T) {
	clock := newControllerTimerClock(time.Unix(1000, 0))
	var active atomic.Bool
	lister := guardListerFunc(func() ([]string, error) {
		if active.Load() {
			return []string{"APP-7.EXE"}, nil
		}
		return nil, nil
	})
	cpuClock := &probeCPUClock{ticks: make(chan time.Time), samples: make(chan struct{}, 1)}
	s := remoteStart(t, wstestutil.CanonicalTempDir(t), "key", "lane", "hold", 0)
	s.Mode, s.GuardProcessGlobs, s.StdinOpen = wslockremote.ModeProbe, []string{"app-*"}, false
	s.Argv = []string{os.Args[0], "probe-fixture", "root"}
	p := directProbe(t, s, remoteProbeDeps{Guard: remoteGuardDeps{Lister: lister, Clock: clock}, CPUClock: cpuClock, Sampler: func(*remoteProbeTree) (cpubudget.Sampler, error) { return cpuClock, nil }})
	p.state(t, "running")
	probeTreePIDs(t, spikeResult(t, "guarded probe tree ready", p.lines))
	clock.waitTimer(t, remoteGuardPollInterval)
	active.Store(true)
	clock.advanceTimers(t, p.done, remoteGuardPollInterval)
	assertGuardExitProcess(t, p.control(t, wslockremote.ControlExit), "app-*", wslock.GuardReasonTerminated, wslock.OutcomeFenced, 76)
	p.wait(t, 0)
}

func TestRemoteGuardGlobProbeWatcherErrorsThenMatch(t *testing.T) {
	clock := newControllerTimerClock(time.Unix(1000, 0))
	globs := []string{"app-*"}
	var mode atomic.Int32
	lister := guardListerFunc(func() ([]string, error) {
		switch mode.Load() {
		case 0:
			return nil, nil
		case 1:
			return nil, errors.New("injected probe watcher lister failure")
		case 2:
			globs[0] = "["
			return []string{"APP-7.EXE"}, nil
		default:
			return []string{"APP-7.EXE"}, nil
		}
	})
	cpuClock := &probeCPUClock{ticks: make(chan time.Time), samples: make(chan struct{}, 1)}
	s := remoteStart(t, wstestutil.CanonicalTempDir(t), "key", "lane", "hold", 0)
	s.Mode, s.GuardProcessGlobs, s.StdinOpen = wslockremote.ModeProbe, globs, false
	s.Argv = []string{os.Args[0], "probe-fixture", "root"}
	p := directProbe(t, s, remoteProbeDeps{Guard: remoteGuardDeps{Lister: lister, Clock: clock}, CPUClock: cpuClock, Sampler: func(*remoteProbeTree) (cpubudget.Sampler, error) { return cpuClock, nil }})
	p.state(t, "running")
	probeTreePIDs(t, spikeResult(t, "guarded probe tree ready", p.lines))
	timer := clock.waitTimer(t, remoteGuardPollInterval)
	mode.Store(1)
	clock.advanceTimers(t, p.done, remoteGuardPollInterval)
	if notice := expectGuardNotice(t, p, "injected probe watcher lister failure"); !strings.Contains(notice.Text, "injected probe watcher lister failure") {
		t.Fatal(notice)
	}
	waitGuardTimerRearmed(t, timer)
	mode.Store(2)
	clock.advanceTimers(t, p.done, remoteGuardPollInterval)
	if notice := expectGuardNotice(t, p, "guard process glob"); !strings.Contains(notice.Text, "syntax error") {
		t.Fatal(notice)
	}
	waitGuardTimerRearmed(t, timer)
	globs[0] = "app-*"
	mode.Store(3)
	clock.advanceTimers(t, p.done, remoteGuardPollInterval)
	assertGuardExitProcess(t, p.control(t, wslockremote.ControlExit), "app-*", wslock.GuardReasonTerminated, wslock.OutcomeFenced, 76)
	p.wait(t, 0)
}
