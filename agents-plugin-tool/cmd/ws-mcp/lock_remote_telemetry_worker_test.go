package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type telemetryTestTicker struct {
	ticks chan time.Time
	done  chan struct{}
	once  sync.Once
}

func (t *telemetryTestTicker) C() <-chan time.Time { return t.ticks }
func (t *telemetryTestTicker) Stop()               { t.once.Do(func() { close(t.done) }) }

type telemetryTestClock struct {
	mu      sync.Mutex
	tickers map[time.Duration][]*telemetryTestTicker
}

func newTelemetryTestClock() *telemetryTestClock {
	return &telemetryTestClock{tickers: make(map[time.Duration][]*telemetryTestTicker)}
}
func (*telemetryTestClock) Now() time.Time { return time.Unix(1000, 0) }
func (c *telemetryTestClock) NewTicker(d time.Duration) wslockremote.Ticker {
	t := &telemetryTestTicker{ticks: make(chan time.Time, 8), done: make(chan struct{})}
	c.mu.Lock()
	c.tickers[d] = append(c.tickers[d], t)
	c.mu.Unlock()
	return t
}
func (c *telemetryTestClock) count(d time.Duration) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.tickers[d])
}
func (c *telemetryTestClock) ticker(t *testing.T, d time.Duration) *telemetryTestTicker {
	t.Helper()
	wstestutil.Wait(t, "telemetry ticker created", func() (bool, string) {
		return c.count(d) == 1, "waiting for run-only ticker"
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.tickers[d][0]
}

type telemetryWorkerFixture struct {
	c          *wslockremote.Conn
	clock      *telemetryTestClock
	root       string
	remoteRoot string
	done       chan struct{}
	code       int
	diagnostic bytes.Buffer
	lines      chan string
	outputs    chan struct{}
	controls   []wslockremote.Control
}

func newTelemetryWorkerFixture(t *testing.T, lockRoots ...string) *telemetryWorkerFixture {
	t.Helper()
	// Serial fixtures join their workers before LIFO cleanup restores these homes.
	setLockTestHomes(t)
	// Allocate both stores before worker cleanup so LIFO cleanup joins the
	// worker before removing either directory, including on early failures.
	root := wstestutil.CanonicalTempDir(t)
	remoteRoot := filepath.Join(wstestutil.CanonicalTempDir(t), "remote")
	nonce, err := wslockremote.NewNonce()
	if err != nil {
		t.Fatal(err)
	}
	worker, controller := net.Pipe()
	f := &telemetryWorkerFixture{clock: newTelemetryTestClock(), root: filepath.Join(root, "locks"), remoteRoot: remoteRoot,
		done: make(chan struct{}), lines: make(chan string, 32), outputs: make(chan struct{}, 2)}
	if len(lockRoots) > 0 {
		f.root = lockRoots[0]
	}
	go func() {
		f.code = lockRemoteWorkerWithClock([]string{"--nonce", nonce.String(), "--lock-root", f.root,
			"--profile-file", filepath.Join(root, "absent")}, worker, worker, &f.diagnostic, f.clock, 0)
		close(f.done)
	}()
	f.c = wslockremote.NewConn(controller, controller, nonce, wslockremote.ConnOptions{})
	if err := f.c.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint32{wslockremote.ChanStdout, wslockremote.ChanStderr} {
		go func() {
			defer func() { f.outputs <- struct{}{} }()
			if id == wslockremote.ChanStderr {
				_, _ = io.Copy(io.Discard, f.c.Channel(id))
				return
			}
			scanner := bufio.NewScanner(f.c.Channel(id))
			for scanner.Scan() {
				f.lines <- scanner.Text()
			}
		}()
	}
	t.Cleanup(func() {
		_ = f.c.Close()
		_ = worker.Close()
		wstestutil.WaitSignal(t, "telemetry worker joined", f.done)
		spikeResult(t, "telemetry stdout joined", f.outputs)
		spikeResult(t, "telemetry stderr joined", f.outputs)
	})
	f.control(t, wslockremote.ControlHello)
	return f
}

func (f *telemetryWorkerFixture) send(t *testing.T, m wslockremote.Control) {
	t.Helper()
	if err := f.c.SendControl(m); err != nil {
		t.Fatal(err)
	}
}
func (f *telemetryWorkerFixture) control(t *testing.T, kind string) wslockremote.Control {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	for {
		var m wslockremote.Control
		var ok bool
		select {
		case m, ok = <-f.c.Controls():
		case <-timer.C:
			t.Fatalf("waiting for worker %s", kind)
		}
		if !ok {
			t.Fatalf("missing %s", kind)
		}
		f.controls = append(f.controls, m)
		if m.Type == wslockremote.ControlError {
			t.Fatalf("worker error: %+v", m)
		}
		if m.Type == kind {
			return m
		}
	}
}

func (f *telemetryWorkerFixture) state(t *testing.T, state string) {
	t.Helper()
	for {
		m := f.control(t, wslockremote.ControlState)
		if state == "syncing" && m.State == "queued" {
			continue // Waiting publication can reach the router before acquisition.
		}
		if m.State != state {
			t.Fatalf("state=%s want=%s", m.State, state)
		}
		return
	}
}

func (f *telemetryWorkerFixture) run(t *testing.T, token bool, mode string, lanes ...string) wslockremote.Control {
	t.Helper()
	s := remoteStart(t, f.remoteRoot, "key", "parallel", "normal", 23)
	if len(lanes) > 0 {
		s.Lane = lanes[0]
	}
	s.Mode = mode
	if token {
		s.Features = []string{wslockremote.FeatureTelemetry}
	}
	f.send(t, s)
	f.state(t, "syncing")
	if f.clock.count(remoteWorkerTelemetryInterval) != 0 {
		t.Fatal("telemetry started before running")
	}
	controllerPut(t, filepath.Join(s.RemoteRoot, "Projects", s.Project, s.WorktreeKey+"__"+s.Lane, "tree", "source"), "source")
	f.send(t, wslockremote.Control{Type: wslockremote.ControlRun})
	f.state(t, "running")
	spikeResult(t, "payload output before stdin completion", f.lines)
	return s
}

func (f *telemetryWorkerFixture) finish(t *testing.T) {
	t.Helper()
	if err := f.c.Channel(wslockremote.ChanStdin).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	f.state(t, "fetching")
	if f.clock.count(remoteWorkerTelemetryInterval) == 1 {
		select {
		case <-f.clock.ticker(t, remoteWorkerTelemetryInterval).done:
		default:
			t.Fatal("telemetry still active at fetching boundary")
		}
	}
	f.send(t, wslockremote.Control{Type: wslockremote.ControlFinish})
	m := f.control(t, wslockremote.ControlExit)
	if m.Code != float64(23) {
		t.Fatal(m)
	}
	wstestutil.WaitSignal(t, "worker telemetry completion", f.done)
	if f.code != 0 {
		t.Fatalf("worker=%d %s", f.code, f.diagnostic.String())
	}
	// The worker has returned and joined every sender. Drain all received
	// controls through transport EOF to prove no telemetry follows the trailer.
	for m := range f.c.Controls() {
		if m.Type == wslockremote.ControlTelemetry {
			t.Fatal("telemetry after exit", m)
		}
	}
}

func TestLockRemoteWorkerTelemetryLifecycle(t *testing.T) {
	for _, mode := range []string{"", wslockremote.ModeRun} {
		t.Run("mode="+mode, func(t *testing.T) {
			f := newTelemetryWorkerFixture(t)
			s := f.run(t, true, mode)
			ticker := f.clock.ticker(t, remoteWorkerTelemetryInterval)
			ticker.ticks <- f.clock.Now().Add(5 * time.Second)
			m := f.control(t, wslockremote.ControlTelemetry)
			if m.Telemetry == nil || m.Telemetry.SampledAt != f.clock.Now().Add(5*time.Second).UnixMilli() || m.Telemetry.Lanes != nil {
				t.Fatal(m)
			}
			if len(m.Telemetry.Slots) != 1 || m.Telemetry.Slots[0].Attempt != s.Domain {
				t.Fatal(m.Telemetry)
			}
			f.finish(t)
			wstestutil.WaitSignal(t, "telemetry ticker stopped before exit", ticker.done)
			running := false
			for _, m := range f.controls {
				if m.Type == wslockremote.ControlState && m.State == "running" {
					running = true
				}
				if m.Type == wslockremote.ControlTelemetry && !running {
					t.Fatal("telemetry before running")
				}
			}
		})
	}
}

func TestLockRemoteWorkerTelemetryOldController(t *testing.T) {
	setupSentinelHomeEndpoint(t)
	f := newTelemetryWorkerFixture(t)
	f.run(t, false, "")
	f.finish(t)
	if f.clock.count(remoteWorkerTelemetryInterval) != 0 {
		t.Fatal("unnegotiated telemetry ticker")
	}
	for _, m := range f.controls {
		if m.Type == wslockremote.ControlTelemetry {
			t.Fatal("old controller received telemetry")
		}
	}
}

func TestLockRemoteWorkerTelemetryModeGate(t *testing.T) {
	for _, mode := range []string{wslockremote.ModeHold, wslockremote.ModeProbe} {
		clock := newTelemetryTestClock()
		stop := startRemoteWorkerTelemetry(context.Background(), nil, wslockremote.Control{
			Mode: mode, Features: []string{wslockremote.FeatureTelemetry}}, wstestutil.CanonicalTempDir(t), clock)
		stop()
		if len(clock.tickers) != 0 {
			t.Fatalf("%s started telemetry", mode)
		}
	}
}
