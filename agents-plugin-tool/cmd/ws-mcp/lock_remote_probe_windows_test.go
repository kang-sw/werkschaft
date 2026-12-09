//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/cpubudget"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/sys/windows"
)

const stillActiveExitCode = 259 // STILL_ACTIVE

func windowsPIDAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == stillActiveExitCode
}

func probeWindowsPIDsGone(t *testing.T, pids []int) {
	t.Helper()
	wstestutil.Wait(t, "probe root, child and grandchild gone on Windows", func() (bool, string) {
		for _, pid := range pids {
			if windowsPIDAlive(pid) {
				return false, fmt.Sprintf("pid %d still active", pid)
			}
		}
		return true, "all gone"
	})
}

func TestProbeWindowsCPUTripEventDriven(t *testing.T) {
	s := remoteStart(t, wstestutil.CanonicalTempDir(t), "key", "lane", "hold", 0)
	s.Mode, s.StdinOpen = wslockremote.ModeProbe, false
	s.Argv = []string{os.Args[0], "probe-fixture", "root"}
	// Real JobObject CPU deltas must drive the breaker. Wait for its exit
	// event rather than asserting scheduler latency or injecting CPU values.
	p := directProbe(t, s, remoteProbeDeps{
		Config: cpubudget.Config{Percent: 10, Window: time.Second, Interval: 100 * time.Millisecond},
	})
	p.state(t, "running")
	pids := probeTreePIDs(t, spikeResult(t, "Windows CPU tree ready", p.lines))
	exit := p.control(t, wslockremote.ControlExit)
	if exit.Outcome != wslock.OutcomeFenced || exit.Code != float64(1) || exit.CircuitBreaker != wslockremote.CircuitBreakerCPUBudget || exit.CPUPercent < 10 || exit.WindowSec < 1 || exit.ElapsedMs < 1000 {
		t.Fatalf("%+v", exit)
	}
	p.wait(t, 0)
	probeWindowsPIDsGone(t, pids)
}

func TestProbeWindowsAccountingFailureFencesTree(t *testing.T) {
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
	probeWindowsPIDsGone(t, pids)
}

func TestProbeWindowsCancelAndDisconnectFenceTree(t *testing.T) {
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
			probeWindowsPIDsGone(t, pids)
		})
	}
}
