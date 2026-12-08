//go:build linux

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/cpubudget"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func init() {
	if len(os.Args) < 3 || os.Args[1] != "probe-fixture" {
		return
	}
	if os.Args[2] == "burn" {
		fmt.Fprintln(os.Stdout, os.Getpid())
		for {
			for i := 0; i < 1000000; i++ {
			}
		}
	}
	mode := "burn"
	if os.Args[2] == "root" {
		mode = "child"
	}
	child := exec.Command(os.Args[0], "probe-fixture", mode)
	out, err := child.StdoutPipe()
	if err != nil || child.Start() != nil {
		os.Exit(94)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		os.Exit(95)
	}
	if os.Args[2] == "child" {
		fmt.Fprintf(os.Stdout, "%d %s", os.Getpid(), line)
		_ = child.Wait()
		os.Exit(96)
	}
	fmt.Fprintf(os.Stdout, "TREE %d %s", os.Getpid(), line)
	_ = child.Wait()
	os.Exit(99)
}

type probeCPUClock struct {
	ticks   chan time.Time
	cpu     atomic.Int64
	samples chan struct{}
	fail    bool
}
type probeCPUTicker struct{ ticks <-chan time.Time }

func (c *probeCPUClock) Now() time.Time                           { return time.Unix(1000, 0) }
func (c *probeCPUClock) NewTicker(time.Duration) cpubudget.Ticker { return probeCPUTicker{c.ticks} }
func (t probeCPUTicker) C() <-chan time.Time                      { return t.ticks }
func (probeCPUTicker) Stop()                                      {}
func (c *probeCPUClock) CPUTime() (time.Duration, error) {
	v := time.Duration(c.cpu.Load())
	c.samples <- struct{}{}
	if c.fail {
		return 0, errors.New("injected CPU accounting failure")
	}
	return v, nil
}
func (c *probeCPUClock) step(t *testing.T, seconds int, cpu time.Duration) {
	t.Helper()
	c.cpu.Store(int64(cpu))
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	select {
	case c.ticks <- c.Now().Add(time.Duration(seconds) * time.Second):
	case <-timer.C:
		t.Fatal("CPU clock sample not consumed")
	}
	wstestutil.WaitSignal(t, "CPU sample", c.samples)
}

func directProbe(t *testing.T, s wslockremote.Control, deps remoteProbeDeps) *remoteWorkerProcess {
	t.Helper()
	a, b := net.Pipe()
	nonce, err := wslockremote.NewNonce()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	client := wslockremote.NewConn(a, a, nonce, wslockremote.ConnOptions{})
	server := wslockremote.NewConn(b, b, nonce, wslockremote.ConnOptions{})
	if err := client.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := server.Start(ctx); err != nil {
		t.Fatal(err)
	}
	lines := make(chan string, 16)
	p := &remoteWorkerProcess{c: client, done: make(chan struct{}), ctx: ctx, lines: lines}
	go func() {
		scanner := bufio.NewScanner(client.Channel(wslockremote.ChanStdout))
		for scanner.Scan() {
			lines <- scanner.Text()
		}
	}()
	go func() { _, _ = io.Copy(io.Discard, client.Channel(wslockremote.ChanStderr)) }()
	go func() {
		code := runRemoteProbe(ctx, server, s, deps)
		if code != 0 {
			p.err = fmt.Errorf("probe worker exit %d", code)
		}
		close(p.done)
		_ = server.Close()
	}()
	t.Cleanup(func() {
		cancel()
		_ = client.Close()
		wstestutil.WaitSignal(t, "direct probe join", p.done)
	})
	return p
}

func TestProbeLowCPUPastSeveralWindowsAndTimeout(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run(strconv.FormatBool(timeout), func(t *testing.T) {
			s := remoteStart(t, t.TempDir(), "key", "lane", "hold", 0)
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

func probeTreePIDs(t *testing.T, line string) []int {
	t.Helper()
	fields := strings.Fields(line)
	if len(fields) != 4 || fields[0] != "TREE" {
		t.Fatalf("tree ready: %q", line)
	}
	var pids []int
	for _, v := range fields[1:] {
		n, err := strconv.Atoi(v)
		if err != nil {
			t.Fatal(err)
		}
		pids = append(pids, n)
	}
	return pids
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
	root := t.TempDir()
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
	s := remoteStart(t, t.TempDir(), "key", "lane", "hold", 0)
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
			root := t.TempDir()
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
	root := t.TempDir()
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
