//go:build linux

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/cpubudget"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestProbeLowCPUPastSeveralWindowsAndTimeout(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run(strconv.FormatBool(timeout), func(t *testing.T) {
			if runInProbeChild(t) {
				return
			}
			s := remoteStart(t, wstestutil.CanonicalTempDir(t), "key", "lane", "hold", 0)
			s.Mode, s.StdinOpen = wslockremote.ModeProbe, false
			clock := &probeCPUClock{ticks: make(chan time.Time), samples: make(chan struct{}, 1)}
			deadlineClock := newControllerTimerClock(time.Unix(1000, 0))
			if timeout {
				s.TimeoutSec = 1
			}
			p := directProbe(t, s, remoteProbeDeps{CPUClock: clock, DeadlineClock: deadlineClock, Config: cpubudget.Config{Window: 2 * time.Second, Interval: time.Second}, Sampler: func(*remoteProbeTree) (cpubudget.Sampler, error) { return clock, nil }})
			p.state(t, "running")
			wstestutil.WaitSignal(t, "CPU baseline", clock.samples)
			for second := 1; second <= 12; second++ {
				clock.step(t, second, time.Duration(second)*time.Millisecond)
			}
			// Sample acknowledgements prove twelve seconds of simulated low-CPU
			// monitoring completed. No actual observation delay is necessary.
			select {
			case <-p.done:
				t.Fatal("probe ended without caller action")
			default:
			}
			want := wslock.OutcomeStopped
			code := float64(130)
			if timeout {
				deadlineClock.waitTimer(t, time.Second)
				deadlineClock.advanceTimers(t, p.done, time.Second)
				want, code = wslock.OutcomeTimeout, float64(124)
			} else {
				if len(deadlineClock.timers) != 0 {
					t.Fatal("omitted timeout installed a wall timer")
				}
				p.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
			}
			exit := p.control(t, wslockremote.ControlExit)
			if exit.Outcome != want || exit.Code != code || exit.CircuitBreaker != "" {
				t.Fatalf("%+v", exit)
			}
			p.wait(t, 0)
		})
	}
}

func probePIDsGone(t *testing.T, pids []int) {
	t.Helper()
	wstestutil.Wait(t, "probe root, child and grandchild gone", func() (bool, string) {
		for _, pid := range pids {
			if err := syscall.Kill(pid, 0); err != syscall.ESRCH {
				return false, fmt.Sprintf("pid %d: %v", pid, err)
			}
		}
		return true, "all gone"
	})
}

func TestProbeRealCPUTreeTrip(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	p := startRemoteWorker(t, filepath.Join(root, "absent-locks"), filepath.Join(root, "absent-profile"), false)
	s := remoteStart(t, root, "key", "lane", "hold", 0)
	s.Mode, s.StdinOpen = wslockremote.ModeProbe, false
	s.Argv = []string{os.Args[0], "probe-fixture", "root"}
	s.ProbeCPUPercent, s.ProbeCPUWindowSec = 10, 1
	p.send(t, s)
	p.state(t, "running")
	pids := probeTreePIDs(t, spikeResult(t, "CPU tree ready", p.lines))
	exit := p.control(t, wslockremote.ControlExit)
	if exit.Outcome != wslock.OutcomeFenced || exit.CircuitBreaker != wslockremote.CircuitBreakerCPUBudget || exit.CPUPercent < 10 || exit.WindowSec < 1 || exit.ElapsedMs < 1000 {
		t.Fatalf("%+v", exit)
	}
	p.wait(t, 0)
	probePIDsGone(t, pids)
	if _, err := os.Stat(filepath.Join(root, "absent-locks")); !os.IsNotExist(err) {
		t.Fatal("probe created lock dir", err)
	}
}

func TestProbeAccountingFailureFencesTree(t *testing.T) {
	if runInProbeChild(t) {
		return
	}
	s := remoteStart(t, wstestutil.CanonicalTempDir(t), "key", "lane", "hold", 0)
	s.Mode, s.StdinOpen = wslockremote.ModeProbe, false
	s.Argv = []string{os.Args[0], "probe-fixture", "root"}
	clock := &probeCPUClock{ticks: make(chan time.Time), samples: make(chan struct{}, 1), fail: true}
	p := directProbe(t, s, remoteProbeDeps{CPUClock: clock, Sampler: func(*remoteProbeTree) (cpubudget.Sampler, error) { return clock, nil }})
	p.state(t, "running")
	pids := probeTreePIDs(t, spikeResult(t, "probe tree before accounting failure", p.lines))
	wstestutil.WaitSignal(t, "failed CPU baseline", clock.samples)
	clock.step(t, 1, 0)
	clock.step(t, 2, 0)
	exit := p.control(t, wslockremote.ControlExit)
	if exit.Outcome != wslock.OutcomeFenced || exit.CircuitBreaker != wslockremote.CircuitBreakerCPUAccounting {
		t.Fatalf("%+v", exit)
	}
	p.wait(t, 0)
	probePIDsGone(t, pids)
}

func TestProbeCancelAndSSHDisconnectFenceTree(t *testing.T) {
	for _, disconnect := range []bool{false, true} {
		t.Run(strconv.FormatBool(disconnect), func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			p := startRemoteWorker(t, filepath.Join(root, "locks"), filepath.Join(root, "profile"), false)
			s := remoteStart(t, root, "key", "lane", "hold", 0)
			s.Mode, s.StdinOpen = wslockremote.ModeProbe, false
			s.Argv = []string{os.Args[0], "probe-fixture", "root"}
			p.send(t, s)
			p.state(t, "running")
			pids := probeTreePIDs(t, spikeResult(t, "probe ready", p.lines))
			if disconnect {
				_ = p.stdin.Close()
			} else {
				p.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
				if exit := p.control(t, wslockremote.ControlExit); exit.Outcome != wslock.OutcomeStopped {
					t.Fatal(exit)
				}
			}
			p.wait(t, 0)
			probePIDsGone(t, pids)
		})
	}
}

func TestProbeRunsWhenAllRemoteSlotsHeld(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	locks, profile := filepath.Join(root, "locks"), filepath.Join(root, "profile")
	holder := startRemoteWorker(t, locks, profile, false)
	hold := remoteStart(t, root, "holder", "lane", "hold", 0)
	remoteHold(t, holder, hold) // Missing profile defaults to one exclusive slot.
	before := remoteSnapshotRequest(t, locks, profile, "lane")["lane"]
	p := startRemoteWorker(t, locks, profile, false)
	s := remoteStart(t, root, "probe", "lane", "hold", 0)
	s.Mode, s.StdinOpen = wslockremote.ModeProbe, false
	p.send(t, s)
	p.state(t, "running")
	spikeResult(t, "probe while saturated", p.lines)
	during := remoteSnapshotRequest(t, locks, profile, "lane")["lane"]
	if len(before.Attempts) != 1 || len(during.Attempts) != 1 || during.Attempts[0].ID != hold.Domain {
		t.Fatalf("before=%+v during=%+v", before, during)
	}
	p.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
	p.control(t, wslockremote.ControlExit)
	p.wait(t, 0)
	holder.send(t, wslockremote.Control{Type: wslockremote.ControlCancel})
	holder.state(t, "fetching")
	holder.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
	holder.control(t, wslockremote.ControlExit)
	holder.wait(t, 0)
}

func TestProbeControllerCPUTelemetry(t *testing.T) {
	f := newControllerFixture(t)
	f.storeProfiles(t, map[string]wslockremote.Profile{"build": {Host: "host", RemoteRoot: f.remote, RemoteBinPath: f.self, ProbeCPUPercent: 10, ProbeCPUWindowSec: 2}})
	opts := f.opts
	opts.Remote.Probe = true
	opts.Remote.Sync, opts.Remote.Fetch = nil, nil
	opts.Payload = []string{f.self, "probe-fixture", "root"}
	if err := os.MkdirAll(f.remote, 0755); err != nil {
		t.Fatal(err)
	}
	a := f.start(t, opts, lockRemoteControllerDeps{})
	a.wait(t, 1)
	result, ok := wslockremote.ParseProbeResult([]byte(a.stderr.String()), opts.Domain, 1)
	if !ok || result.CircuitBreaker != wslockremote.CircuitBreakerCPUBudget || result.CPUPercent < 10 || result.WindowSec < 2 || result.ElapsedMs < 2000 {
		t.Fatalf("%+v %v\n%s", result, ok, a.stderr.String())
	}
}
