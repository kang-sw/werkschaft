package wsholder

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type fakeStopWaiter struct {
	deadline time.Time
	ch       chan time.Time
	stopped  bool
}

type fakeStopClock struct {
	mu      sync.Mutex
	cur     time.Time
	waiters []*fakeStopWaiter
	armed   chan struct{}
}

func newFakeStopClock(start time.Time) *fakeStopClock {
	return &fakeStopClock{
		cur:   start,
		armed: make(chan struct{}, 64),
	}
}

func (c *fakeStopClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cur
}

func (c *fakeStopClock) notifyArmed() {
	select {
	case c.armed <- struct{}{}:
	default:
	}
}

func (c *fakeStopClock) newTimer(d time.Duration) stopTimer {
	c.mu.Lock()
	w := &fakeStopWaiter{
		deadline: c.cur.Add(d),
		ch:       make(chan time.Time, 1),
	}
	if !w.deadline.After(c.cur) {
		w.ch <- c.cur
	} else {
		c.waiters = append(c.waiters, w)
	}
	c.mu.Unlock()
	c.notifyArmed()
	return &fakeStopTimer{clock: c, waiter: w}
}

func (c *fakeStopClock) advance(d time.Duration) {
	c.mu.Lock()
	c.cur = c.cur.Add(d)
	cur := c.cur
	var kept []*fakeStopWaiter
	var fire []*fakeStopWaiter
	for _, w := range c.waiters {
		if w.stopped {
			continue
		}
		if !w.deadline.After(cur) {
			fire = append(fire, w)
		} else {
			kept = append(kept, w)
		}
	}
	c.waiters = kept
	c.mu.Unlock()
	for _, w := range fire {
		select {
		case w.ch <- cur:
		default:
		}
	}
}

func (c *fakeStopClock) activeDeadlines() []time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]time.Time, 0, len(c.waiters))
	for _, w := range c.waiters {
		if !w.stopped {
			out = append(out, w.deadline)
		}
	}
	return out
}

type fakeStopTimer struct {
	clock  *fakeStopClock
	waiter *fakeStopWaiter
}

func (t *fakeStopTimer) channel() <-chan time.Time { return t.waiter.ch }

func (t *fakeStopTimer) reset(d time.Duration) {
	t.clock.mu.Lock()
	t.waiter.stopped = false
	for {
		select {
		case <-t.waiter.ch:
		default:
			goto drained
		}
	}
drained:
	t.waiter.deadline = t.clock.cur.Add(d)
	if !t.waiter.deadline.After(t.clock.cur) {
		t.waiter.ch <- t.clock.cur
	} else if !slices.Contains(t.clock.waiters, t.waiter) {
		t.clock.waiters = append(t.clock.waiters, t.waiter)
	}
	t.clock.mu.Unlock()
	t.clock.notifyArmed()
}

func (t *fakeStopTimer) stop() {
	t.clock.mu.Lock()
	t.waiter.stopped = true
	t.clock.mu.Unlock()
}

func startSilentStopServer(t *testing.T, holdersDir, id string, pid int, release <-chan struct{}) (*fakeHolderServer, <-chan struct{}) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	token := "tok-" + id
	desc := Descriptor{
		Schema:      1,
		ID:          id,
		PID:         pid,
		Port:        ln.Addr().(*net.TCPAddr).Port,
		Token:       token,
		Protocol:    protocolVersion,
		StartedAt:   float64(time.Now().Unix()),
		RestartSafe: true,
	}
	dir := filepath.Join(holdersDir, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		ln.Close()
		t.Fatal(err)
	}
	raw, err := json.Marshal(desc)
	if err != nil {
		ln.Close()
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, descriptorName), raw, 0o600); err != nil {
		ln.Close()
		t.Fatal(err)
	}
	stopEntered := make(chan struct{})
	var stopOnce sync.Once
	s := &fakeHolderServer{
		t:     t,
		ln:    ln,
		desc:  desc,
		dir:   dir,
		token: token,
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns = append(s.conns, c)
			s.mu.Unlock()
			go func(conn net.Conn) {
				defer conn.Close()
				enc := json.NewEncoder(conn)
				if err := enc.Encode(map[string]any{"hello": "ws-holder", "protocol": protocolVersion}); err != nil {
					return
				}
				sc := bufio.NewScanner(conn)
				for sc.Scan() {
					var req struct {
						Op string `json:"op"`
						ID int64  `json:"id"`
					}
					if json.Unmarshal(sc.Bytes(), &req) != nil {
						return
					}
					switch req.Op {
					case "attach":
						_ = enc.Encode(map[string]any{
							"reply":     req.ID,
							"ok":        true,
							"protocol":  protocolVersion,
							"child":     map[string]any{"state": "running", "pid": desc.PID},
							"first_seq": 0,
							"next_seq":  0,
						})
					case "replay":
						_ = enc.Encode(map[string]any{"reply": req.ID, "ok": true, "first_seq": 0, "next_seq": 0})
					case "stop":
						stopOnce.Do(func() { close(stopEntered) })
						<-release
						return
					}
				}
			}(c)
		}
	}()
	t.Cleanup(func() { s.closeAll() })
	return s, stopEntered
}

func fakeHistoricalStartHook(t *testing.T, aliveMap *sync.Map) func(string, []string, string, bool) (*exec.Cmd, error) {
	t.Helper()
	python := testPython(t)
	return func(_ string, args []string, _ string, _ bool) (*exec.Cmd, error) {
		var dir, id string
		for i := 0; i+1 < len(args); i++ {
			switch args[i] {
			case "--dir":
				dir = args[i+1]
			case "--id":
				id = args[i+1]
			}
		}
		cmd := exec.Command(python, "-c", "import sys; sys.stdin.read()")
		stdin, err := cmd.StdinPipe()
		if err != nil {
			return nil, err
		}
		if err := cmd.Start(); err != nil {
			_ = stdin.Close()
			return nil, err
		}
		t.Cleanup(func() {
			_ = stdin.Close()
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
		})
		pid := cmd.Process.Pid
		if aliveMap != nil {
			aliveMap.Store(pid, true)
		}
		srv := startFakeHolderServer(t, filepath.Dir(dir), id, pid, nil, false)
		_ = srv
		return cmd, nil
	}
}

// TestManagerBlockedStopDoesNotBlockScanLaunchOrOtherStop verifies
// deterministically (with zero time.Sleep) that a blocked Stop releases opMu
// after short admission so Scan, Launch, and Stop of other holders complete
// without waiting for the stalled Stop.
func TestManagerBlockedStopDoesNotBlockScanLaunchOrOtherStop(t *testing.T) {
	for _, mode := range []string{"protocol_stop_blocked", "kill_blocked"} {
		t.Run(mode, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), DirName)
			var alive sync.Map
			const (
				pidBlocked = 45001
				pidHealthy = 45002
				pidLate    = 45003
			)
			alive.Store(pidBlocked, true)
			alive.Store(pidHealthy, true)
			alive.Store(pidLate, true)

			stopEntered := make(chan struct{})
			releaseStop := make(chan struct{})
			var releaseOnce sync.Once
			unlockStop := func() { releaseOnce.Do(func() { close(releaseStop) }) }
			defer unlockStop()

			var started sync.Map
			if mode == "protocol_stop_blocked" {
				srvBlocked := startFakeHolderServer(t, dir, "01-blocked", pidBlocked, nil, false)
				started.Store(pidBlocked, srvBlocked.desc.StartedAt)
				var enteredOnce sync.Once
				srvBlocked.onStop = func() {
					enteredOnce.Do(func() { close(stopEntered) })
					<-releaseStop
					alive.Store(pidBlocked, false)
					srvBlocked.closeAll()
				}
			} else {
				srvBlocked := startFakeHolderServer(t, dir, "01-blocked", pidBlocked, nil, false)
				started.Store(pidBlocked, srvBlocked.desc.StartedAt)
				srvBlocked.closeAll()
			}

			srvHealthy := startFakeHolderServer(t, dir, "02-healthy", pidHealthy, nil, false)
			started.Store(pidHealthy, srvHealthy.desc.StartedAt)
			srvHealthy.onStop = func() {
				alive.Store(pidHealthy, false)
				srvHealthy.closeAll()
			}

			var killEnteredOnce sync.Once
			m := New(Options{
				Dir:            dir,
				Python:         testPython(t),
				RescanInterval: time.Hour,
				start:          fakeHistoricalStartHook(t, &alive),
				alive: func(pid int) bool {
					v, ok := alive.Load(pid)
					return ok && v.(bool)
				},
				procStart: func(pid int) (time.Time, error) {
					if v, ok := started.Load(pid); ok {
						return time.Unix(int64(v.(float64)), 0), nil
					}
					return time.Now(), nil
				},
				kill: func(pid int) error {
					if mode == "kill_blocked" && pid == pidBlocked {
						killEnteredOnce.Do(func() { close(stopEntered) })
						<-releaseStop
						alive.Store(pidBlocked, false)
					}
					return nil
				},
			})
			defer m.Close()

			m.Scan()
			if m.Client("02-healthy") == nil {
				t.Fatal("02-healthy did not attach on initial scan")
			}

			stopDone := make(chan error, 1)
			go func() {
				stopDone <- m.Stop("01-blocked")
			}()
			wstestutil.WaitSignal(t, "Stop(01-blocked) reached blocking point", stopEntered)

			// Write a new holder directory while Stop(01-blocked) is stalled;
			// Scan must attach it immediately.
			startFakeHolderServer(t, dir, "03-late", pidLate, nil, false)
			scanDone := make(chan struct{})
			go func() {
				m.Scan()
				close(scanDone)
			}()
			wstestutil.WaitSignal(t, "Scan completed while Stop(01-blocked) blocked", scanDone)
			if m.Client("03-late") == nil {
				t.Fatal("Scan did not attach 03-late while Stop(01-blocked) was blocked")
			}

			// Launch acquires opMu; it must succeed while Stop(01-blocked) is blocked.
			type launchRes struct {
				id  string
				err error
			}
			launchCh := make(chan launchRes, 1)
			launchDone := make(chan struct{})
			go func() {
				id, err := m.historicalLaunch(nil)
				launchCh <- launchRes{id, err}
				close(launchDone)
			}()
			wstestutil.WaitSignal(t, "Launch completed while Stop(01-blocked) blocked", launchDone)
			lr := <-launchCh
			if lr.err != nil || m.Client(lr.id) == nil {
				t.Fatalf("Launch while Stop blocked = (%q, %v), want attached holder", lr.id, lr.err)
			}

			// Stop of another holder must also complete while Stop(01-blocked) is blocked.
			otherErrCh := make(chan error, 1)
			otherDone := make(chan struct{})
			go func() {
				otherErrCh <- m.Stop("02-healthy")
				close(otherDone)
			}()
			wstestutil.WaitSignal(t, "Stop(02-healthy) completed while Stop(01-blocked) blocked", otherDone)
			if err := <-otherErrCh; err != nil {
				t.Fatalf("Stop(02-healthy) = %v", err)
			}

			// Verify Stop(01-blocked) was genuinely still blocked throughout.
			select {
			case err := <-stopDone:
				t.Fatalf("Stop(01-blocked) finished prematurely before release: %v", err)
			default:
			}

			unlockStop()
			timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
			defer timer.Stop()
			select {
			case err := <-stopDone:
				if err != nil {
					t.Fatalf("Stop(01-blocked) = %v", err)
				}
			case <-timer.C:
				t.Fatal("Stop(01-blocked) did not return after release")
			}
		})
	}
}

// TestManagerStopDeduplicatesConcurrentSameHolder verifies that concurrent
// Stop calls for the same holder execute only one stop/cleanup and share the
// outcome, while failures clear stop ownership so a retry can succeed.
func TestManagerStopDeduplicatesConcurrentSameHolder(t *testing.T) {
	t.Run("deduplicates_success", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), DirName)
		var alive atomic.Bool
		alive.Store(true)
		var stopCalls, killCalls, exitCalls atomic.Int32
		stopEntered := make(chan struct{})
		releaseStop := make(chan struct{})
		var releaseOnce sync.Once
		unlockStop := func() { releaseOnce.Do(func() { close(releaseStop) }) }
		defer unlockStop()

		srv := startFakeHolderServer(t, dir, "dedup-1", 45101, nil, false)
		var enteredOnce sync.Once
		srv.onStop = func() {
			stopCalls.Add(1)
			enteredOnce.Do(func() { close(stopEntered) })
			<-releaseStop
			alive.Store(false)
			srv.closeAll()
		}

		m := New(Options{
			Dir:            dir,
			RescanInterval: time.Hour,
			alive:          func(int) bool { return alive.Load() },
			kill: func(int) error {
				killCalls.Add(1)
				return nil
			},
			OnExit: func(Descriptor, Exit) error {
				exitCalls.Add(1)
				return nil
			},
		})
		defer m.Close()
		m.Scan()

		const callers = 3
		errs := make(chan error, callers)
		go func() { errs <- m.Stop("dedup-1") }()
		wstestutil.WaitSignal(t, "first Stop entered onStop", stopEntered)

		for range callers - 1 {
			go func() { errs <- m.Stop("dedup-1") }()
		}
		wstestutil.Wait(t, "all concurrent Stop callers joined in-flight stop", func() (bool, string) {
			m.mu.Lock()
			e := m.entries["dedup-1"]
			var n int32
			if e != nil && e.stop != nil {
				n = e.stop.waiters.Load()
			}
			m.mu.Unlock()
			return n == callers-1, "waiting for concurrent Stop callers to join"
		})
		// Scan must still complete immediately with all waiters queued outside opMu.
		m.Scan()

		unlockStop()
		timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
		defer timer.Stop()
		for range callers {
			select {
			case err := <-errs:
				if err != nil {
					t.Fatalf("concurrent Stop error = %v", err)
				}
			case <-timer.C:
				t.Fatal("concurrent Stop did not return")
			}
		}
		if stopCalls.Load() != 1 || killCalls.Load() != 0 || exitCalls.Load() != 1 {
			t.Fatalf("counts stop=%d kill=%d exit=%d, want 1/0/1", stopCalls.Load(), killCalls.Load(), exitCalls.Load())
		}
	})

	t.Run("failure_clears_ownership_for_retry", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), DirName)
		var alive atomic.Bool
		alive.Store(true)
		var exitCalls atomic.Int32
		exitEntered := make(chan struct{})
		releaseExit := make(chan struct{})
		var releaseOnce sync.Once
		unlockExit := func() { releaseOnce.Do(func() { close(releaseExit) }) }
		defer unlockExit()

		srv := startFakeHolderServer(t, dir, "dedup-fail", 45102, nil, false)
		srv.onStop = func() {
			alive.Store(false)
			srv.closeAll()
		}

		wantErr := errors.New("temporary exit persistence failure")
		m := New(Options{
			Dir:            dir,
			RescanInterval: time.Hour,
			alive:          func(int) bool { return alive.Load() },
			OnExit: func(Descriptor, Exit) error {
				n := exitCalls.Add(1)
				if n == 1 {
					close(exitEntered)
					<-releaseExit
					return wantErr
				}
				return nil
			},
		})
		defer m.Close()
		m.Scan()

		err1 := make(chan error, 1)
		err2 := make(chan error, 1)
		go func() { err1 <- m.Stop("dedup-fail") }()
		wstestutil.WaitSignal(t, "first Stop entered OnExit", exitEntered)
		go func() { err2 <- m.Stop("dedup-fail") }()
		wstestutil.Wait(t, "second Stop caller joined in-flight stop", func() (bool, string) {
			m.mu.Lock()
			e := m.entries["dedup-fail"]
			var n int32
			if e != nil && e.stop != nil {
				n = e.stop.waiters.Load()
			}
			m.mu.Unlock()
			return n == 1, "waiting for second Stop caller to join"
		})
		m.Scan()

		unlockExit()
		for i, ch := range []chan error{err1, err2} {
			timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
			select {
			case got := <-ch:
				timer.Stop()
				if !errors.Is(got, wantErr) {
					t.Fatalf("caller %d err = %v, want %v", i+1, got, wantErr)
				}
			case <-timer.C:
				timer.Stop()
				t.Fatalf("caller %d did not return", i+1)
			}
		}
		if exitCalls.Load() != 1 {
			t.Fatalf("exitCalls after failed concurrent Stop = %d, want 1", exitCalls.Load())
		}
		if len(m.List().Holders) != 1 {
			t.Fatalf("holder dropped after failed cleanup: %+v", m.List().Holders)
		}

		// Ownership cleared on failure so retry runs fresh and succeeds.
		if err := m.Stop("dedup-fail"); err != nil {
			t.Fatalf("retry Stop = %v", err)
		}
		if exitCalls.Load() != 2 || len(m.List().Holders) != 0 {
			t.Fatalf("after retry exitCalls=%d holders=%+v", exitCalls.Load(), m.List().Holders)
		}
	})
}

// TestManagerStopUnifiedDeadlineReservesKillConfirmation uses a deterministic
// fake clock to verify that a stalled protocol stop cancels at
// (stopWait - stopKillConfirm) and reserves stopKillConfirm for kill
// confirmation, while timing out at the unified stopWait deadline.
func TestManagerStopUnifiedDeadlineReservesKillConfirmation(t *testing.T) {
	t.Run("protocol_hang_reserves_kill_confirm", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), DirName)
		releaseStop := make(chan struct{})
		defer close(releaseStop)

		const pid = 45201
		srv, stopEntered := startSilentStopServer(t, dir, "unified-1", pid, releaseStop)

		var alive atomic.Bool
		alive.Store(true)
		var killCount atomic.Int32
		killEntered := make(chan struct{})
		var killOnce sync.Once

		start := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
		clock := newFakeStopClock(start)

		m := New(Options{
			Dir:             dir,
			RescanInterval:  time.Hour,
			clock:           clock,
			stopWait:        20 * time.Second,
			stopKillConfirm: 5 * time.Second,
			stopPoll:        time.Second,
			alive:           func(int) bool { return alive.Load() },
			procStart:       func(int) (time.Time, error) { return time.Unix(int64(srv.desc.StartedAt), 0), nil },
			kill: func(int) error {
				killCount.Add(1)
				killOnce.Do(func() { close(killEntered) })
				return nil
			},
		})
		defer m.Close()
		m.Scan()

		stopDone := make(chan error, 1)
		go func() { stopDone <- m.Stop("unified-1") }()

		wstestutil.WaitSignal(t, "silent stop server received stop", stopEntered)
		wstestutil.Wait(t, "graceful deadline timer armed at 15s", func() (bool, string) {
			deadlines := clock.activeDeadlines()
			if len(deadlines) != 1 {
				return false, "no timer armed"
			}
			want := start.Add(15 * time.Second)
			return deadlines[0].Equal(want), deadlines[0].String()
		})

		clock.advance(14 * time.Second)
		if killCount.Load() != 0 {
			t.Fatalf("kill fired before graceful deadline: count=%d", killCount.Load())
		}

		// Advancing to 15s ends graceful phase and triggers guarded kill,
		// still leaving 5s reserved until the 20s unified deadline.
		clock.advance(1 * time.Second)
		wstestutil.WaitSignal(t, "guarded kill entered after graceful deadline", killEntered)

		// Simulate process dying 3s into kill confirmation (at t=18s <= 20s).
		for range 2 {
			wstestutil.Wait(t, "kill-confirm poll timer armed", func() (bool, string) {
				return len(clock.activeDeadlines()) == 1, "waiting for poll timer"
			})
			clock.advance(time.Second)
		}
		wstestutil.Wait(t, "third kill-confirm poll timer armed", func() (bool, string) {
			return len(clock.activeDeadlines()) == 1, "waiting for 3rd poll timer"
		})
		alive.Store(false)
		clock.advance(time.Second)

		timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
		defer timer.Stop()
		select {
		case err := <-stopDone:
			if err != nil {
				t.Fatalf("Stop returned error within reserved kill-confirm window: %v", err)
			}
		case <-timer.C:
			t.Fatal("Stop did not complete after process died during reserved kill-confirm")
		}
		if got := clock.now().Sub(start); got != 18*time.Second {
			t.Fatalf("simulated elapsed = %s, want 18s", got)
		}
		if killCount.Load() != 1 || len(m.List().Holders) != 0 {
			t.Fatalf("killCount=%d holders=%+v", killCount.Load(), m.List().Holders)
		}
	})

	t.Run("times_out_at_unified_deadline", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), DirName)
		releaseStop := make(chan struct{})
		defer close(releaseStop)

		const pid = 45202
		srv, stopEntered := startSilentStopServer(t, dir, "unified-timeout", pid, releaseStop)

		killEntered := make(chan struct{})
		var killOnce sync.Once
		start := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
		clock := newFakeStopClock(start)

		m := New(Options{
			Dir:             dir,
			RescanInterval:  time.Hour,
			clock:           clock,
			stopWait:        20 * time.Second,
			stopKillConfirm: 5 * time.Second,
			stopPoll:        time.Second,
			alive:           func(int) bool { return true },
			procStart:       func(int) (time.Time, error) { return time.Unix(int64(srv.desc.StartedAt), 0), nil },
			kill: func(int) error {
				killOnce.Do(func() { close(killEntered) })
				return nil
			},
		})
		defer m.Close()
		m.Scan()

		stopDone := make(chan error, 1)
		go func() { stopDone <- m.Stop("unified-timeout") }()

		wstestutil.WaitSignal(t, "silent stop server received stop", stopEntered)
		wstestutil.Wait(t, "graceful deadline timer armed", func() (bool, string) {
			return len(clock.activeDeadlines()) == 1, "no timer armed"
		})
		clock.advance(15 * time.Second)
		wstestutil.WaitSignal(t, "guarded kill entered", killEntered)

		for range 5 {
			wstestutil.Wait(t, "kill-confirm poll timer armed", func() (bool, string) {
				return len(clock.activeDeadlines()) == 1, "waiting for poll timer"
			})
			clock.advance(time.Second)
		}

		timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
		defer timer.Stop()
		select {
		case err := <-stopDone:
			if err == nil || !strings.Contains(err.Error(), "did not end") {
				t.Fatalf("Stop err = %v, want did not end error", err)
			}
		case <-timer.C:
			t.Fatal("Stop did not fail at unified deadline")
		}
		if got := clock.now().Sub(start); got != 20*time.Second {
			t.Fatalf("unified deadline elapsed = %s, want 20s", got)
		}
	})

	t.Run("blocked_writeMu_closes_client_and_reserves_kill_confirm", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), DirName)
		srv := startFakeHolderServer(t, dir, "unified-writemu", 45203, nil, false)

		var alive atomic.Bool
		alive.Store(true)
		killEntered := make(chan struct{})
		var killOnce sync.Once
		start := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
		clock := newFakeStopClock(start)

		m := New(Options{
			Dir:             dir,
			RescanInterval:  time.Hour,
			clock:           clock,
			stopWait:        20 * time.Second,
			stopKillConfirm: 5 * time.Second,
			stopPoll:        time.Second,
			alive:           func(int) bool { return alive.Load() },
			procStart:       func(int) (time.Time, error) { return time.Unix(int64(srv.desc.StartedAt), 0), nil },
			kill: func(int) error {
				killOnce.Do(func() { close(killEntered) })
				alive.Store(false)
				return nil
			},
		})
		defer m.Close()
		m.Scan()
		client := m.Client("unified-writemu")
		if client == nil {
			t.Fatal("client did not attach")
		}

		// Hold writeMu until client.Close() terminates the connection, simulating
		// a concurrent caller blocked inside conn.Write.
		writerHeld := make(chan struct{})
		writerDone := make(chan struct{})
		go func() {
			defer close(writerDone)
			client.writeMu.Lock()
			close(writerHeld)
			<-client.Done()
			client.writeMu.Unlock()
		}()
		wstestutil.WaitSignal(t, "simulated blocked writer acquired writeMu", writerHeld)

		stopDone := make(chan error, 1)
		go func() { stopDone <- m.Stop("unified-writemu") }()

		wstestutil.Wait(t, "graceful deadline timer armed at 15s", func() (bool, string) {
			deadlines := clock.activeDeadlines()
			return len(deadlines) == 1 && deadlines[0].Equal(start.Add(15*time.Second)), "waiting for graceful timer"
		})

		clock.advance(15 * time.Second)
		wstestutil.WaitSignal(t, "blocked writer unblocked by client.Close", writerDone)
		wstestutil.WaitSignal(t, "guarded kill entered after blocked writeMu broken at graceful deadline", killEntered)

		timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
		defer timer.Stop()
		select {
		case err := <-stopDone:
			if err != nil {
				t.Fatalf("Stop = %v", err)
			}
		case <-timer.C:
			t.Fatal("Stop did not complete after breaking blocked writeMu")
		}
		if got := clock.now().Sub(start); got != 15*time.Second {
			t.Fatalf("elapsed = %s, want 15s (broken at graceful deadline)", got)
		}
	})
}

// TestManagerStopPIDAndStartTimeGuards covers concurrent exit during
// sameProcess inspection and PID reuse after guarded kill.
func TestManagerStopPIDAndStartTimeGuards(t *testing.T) {
	t.Run("exits_during_sameProcess_read_cleans_up", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), DirName)
		srv := startFakeHolderServer(t, dir, "guard-race", 45301, nil, false)
		srv.closeAll()

		var alive atomic.Bool
		alive.Store(true)
		killed := false
		m := New(Options{
			Dir:            dir,
			RescanInterval: time.Hour,
			alive:          func(int) bool { return alive.Load() },
			procStart: func(int) (time.Time, error) {
				// Simulate process exiting right between alive() and procStart().
				alive.Store(false)
				return time.Time{}, os.ErrNotExist
			},
			kill: func(int) error {
				killed = true
				return nil
			},
		})
		defer m.Close()
		m.Scan()

		if err := m.Stop("guard-race"); err != nil {
			t.Fatalf("Stop = %v, want nil when process died during start-time read", err)
		}
		if killed {
			t.Fatal("kill called after process died")
		}
		if _, err := os.Stat(srv.dir); !os.IsNotExist(err) {
			t.Fatalf("holder dir still exists: %v", err)
		}
	})

	t.Run("pid_reuse_after_kill_confirms_exit_immediately", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), DirName)
		srv := startFakeHolderServer(t, dir, "guard-reuse", 45302, nil, false)
		srv.closeAll()
		srv.desc.StartTicks = 10
		raw, err := json.Marshal(srv.desc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(srv.dir, descriptorName), raw, 0o600); err != nil {
			t.Fatal(err)
		}

		var reused atomic.Bool
		start := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
		clock := newFakeStopClock(start)
		m := New(Options{
			Dir:            dir,
			RescanInterval: time.Hour,
			clock:          clock,
			alive:          func(int) bool { return true },
			procTicks: func(int) (uint64, error) {
				if reused.Load() {
					return 11, nil
				}
				return 10, nil
			},
			kill: func(int) error {
				// Holder died from kill and OS immediately handed its PID to another process.
				reused.Store(true)
				return nil
			},
		})
		defer m.Close()
		m.Scan()

		if err := m.Stop("guard-reuse"); err != nil {
			t.Fatalf("Stop on post-kill PID reuse = %v, want nil", err)
		}
		if clock.now() != start {
			t.Fatalf("PID reuse waited until %s instead of confirming immediately", clock.now())
		}
		if _, err := os.Stat(srv.dir); !os.IsNotExist(err) {
			t.Fatalf("holder dir still exists after cleanup: %v", err)
		}
	})
}

// TestManagerStopRevalidatesEntryIdentityBeforeCleanup verifies that stale
// cleanups cannot remove a replacement entry or its descriptor directory, and
// concurrent Scan during in-flight Stop neither drops nor double-cleans it.
func TestManagerStopRevalidatesEntryIdentityBeforeCleanup(t *testing.T) {
	t.Run("replaced_entry_and_disk_descriptor_untouched", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), DirName)
		var alive atomic.Bool
		alive.Store(true)
		stopEntered := make(chan struct{})
		releaseStop := make(chan struct{})
		var releaseOnce sync.Once
		unlockStop := func() { releaseOnce.Do(func() { close(releaseStop) }) }
		defer unlockStop()

		srv1 := startFakeHolderServer(t, dir, "reval-1", 45401, nil, false)
		var enteredOnce sync.Once
		srv1.onStop = func() {
			enteredOnce.Do(func() { close(stopEntered) })
			<-releaseStop
			alive.Store(false)
			srv1.closeAll()
		}

		var exitCalls atomic.Int32
		m := New(Options{
			Dir:            dir,
			RescanInterval: time.Hour,
			alive:          func(int) bool { return alive.Load() },
			OnExit: func(Descriptor, Exit) error {
				exitCalls.Add(1)
				return nil
			},
		})
		defer m.Close()
		m.Scan()

		stopDone := make(chan error, 1)
		go func() { stopDone <- m.Stop("reval-1") }()
		wstestutil.WaitSignal(t, "Stop entered onStop", stopEntered)

		// Replace both the in-memory entry and the on-disk descriptor with a new
		// holder identity under the same ID.
		newDesc := srv1.desc
		newDesc.PID = 45402
		newDesc.Token = "tok-replacement"
		raw, err := json.Marshal(newDesc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(srv1.dir, descriptorName), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		replacement := &entry{desc: newDesc}
		m.mu.Lock()
		m.entries["reval-1"] = replacement
		m.mu.Unlock()

		unlockStop()
		timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
		defer timer.Stop()
		select {
		case err := <-stopDone:
			if err != nil {
				t.Fatalf("Stop = %v", err)
			}
		case <-timer.C:
			t.Fatal("Stop did not return")
		}

		m.mu.Lock()
		got := m.entries["reval-1"]
		m.mu.Unlock()
		if got != replacement {
			t.Fatalf("replacement entry was overwritten/deleted: got=%v", got)
		}
		diskGot, err := ReadDescriptor(srv1.dir)
		if err != nil || diskGot.PID != 45402 {
			t.Fatalf("replacement descriptor on disk was touched: desc=%+v err=%v", diskGot, err)
		}
		if exitCalls.Load() != 0 {
			t.Fatalf("stale OnExit called %d times, want 0", exitCalls.Load())
		}
	})

	t.Run("scan_during_in_flight_stop_does_not_drop_or_double_cleanup", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), DirName)
		var alive atomic.Bool
		alive.Store(true)
		srv := startFakeHolderServer(t, dir, "reval-scan", 45403, nil, false)
		srv.onStop = func() {
			alive.Store(false)
			srv.closeAll()
		}

		exitEntered := make(chan struct{})
		releaseExit := make(chan struct{})
		var releaseOnce sync.Once
		unlockExit := func() { releaseOnce.Do(func() { close(releaseExit) }) }
		defer unlockExit()

		var exitCalls atomic.Int32
		m := New(Options{
			Dir:            dir,
			RescanInterval: time.Hour,
			alive:          func(int) bool { return alive.Load() },
			OnExit: func(Descriptor, Exit) error {
				exitCalls.Add(1)
				close(exitEntered)
				<-releaseExit
				return nil
			},
		})
		defer m.Close()
		m.Scan()

		stopDone := make(chan error, 1)
		go func() { stopDone <- m.Stop("reval-scan") }()
		wstestutil.WaitSignal(t, "Stop entered OnExit", exitEntered)

		// Even though client is detached and process is dead, Scan must leave the
		// entry owned by the in-flight Stop untouched and not double-run OnExit.
		m.Scan()
		if holders := m.List().Holders; len(holders) != 1 || holders[0].ID != "reval-scan" {
			t.Fatalf("Scan dropped entry during in-flight Stop: %+v", holders)
		}

		unlockExit()
		timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
		defer timer.Stop()
		select {
		case err := <-stopDone:
			if err != nil {
				t.Fatalf("Stop = %v", err)
			}
		case <-timer.C:
			t.Fatal("Stop did not return")
		}
		if exitCalls.Load() != 1 || len(m.List().Holders) != 0 {
			t.Fatalf("exitCalls=%d holders=%+v", exitCalls.Load(), m.List().Holders)
		}
	})

	t.Run("descriptor_change_before_OnExit_skips_OnExit", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), DirName)
		var alive atomic.Bool
		alive.Store(true)
		srv := startFakeHolderServer(t, dir, "reval-pre-onexit", 45404, nil, false)
		srv.onStop = func() {
			newDesc := srv.desc
			newDesc.PID = 45405
			raw, err := json.Marshal(newDesc)
			if err == nil {
				_ = os.WriteFile(filepath.Join(srv.dir, descriptorName), raw, 0o600)
			}
			alive.Store(false)
			srv.closeAll()
		}

		var exitCalls atomic.Int32
		m := New(Options{
			Dir:            dir,
			RescanInterval: time.Hour,
			alive:          func(int) bool { return alive.Load() },
			OnExit: func(Descriptor, Exit) error {
				exitCalls.Add(1)
				return nil
			},
		})
		defer m.Close()
		m.Scan()

		if err := m.Stop("reval-pre-onexit"); err != nil {
			t.Fatalf("Stop = %v", err)
		}
		if exitCalls.Load() != 0 {
			t.Fatalf("OnExit called %d times for superseded disk descriptor, want 0", exitCalls.Load())
		}
		diskGot, err := ReadDescriptor(srv.dir)
		if err != nil || diskGot.PID != 45405 {
			t.Fatalf("replacement descriptor on disk was removed/altered: desc=%+v err=%v", diskGot, err)
		}
	})

	t.Run("corrupt_descriptor_refuses_dir_removal", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), DirName)
		var alive atomic.Bool
		alive.Store(true)
		srv := startFakeHolderServer(t, dir, "reval-corrupt", 45406, nil, false)
		srv.onStop = func() {
			_ = os.WriteFile(filepath.Join(srv.dir, descriptorName), []byte("{corrupt"), 0o600)
			alive.Store(false)
			srv.closeAll()
		}

		var exitCalls atomic.Int32
		m := New(Options{
			Dir:            dir,
			RescanInterval: time.Hour,
			alive:          func(int) bool { return alive.Load() },
			OnExit: func(Descriptor, Exit) error {
				exitCalls.Add(1)
				return nil
			},
		})
		defer m.Close()
		m.Scan()

		if err := m.Stop("reval-corrupt"); err == nil {
			t.Fatal("Stop succeeded despite unreadable descriptor during revalidation")
		}
		if exitCalls.Load() != 0 {
			t.Fatalf("OnExit called %d times on unreadable descriptor, want 0", exitCalls.Load())
		}
		if _, err := os.Stat(srv.dir); err != nil {
			t.Fatalf("holder dir was removed despite unreadable descriptor: %v", err)
		}
	})
}

// TestManagerStopAllPreservesFenceWithInFlightStop verifies that StopAllFenced
// deduplicates onto an already in-flight Stop and preserves its launch fence
// after a partial stop until release is called.
func TestManagerStopAllPreservesFenceWithInFlightStop(t *testing.T) {
	dir := filepath.Join(t.TempDir(), DirName)
	var alive1 atomic.Bool
	alive1.Store(true)
	var stopCalls1 atomic.Int32
	stopEntered := make(chan struct{})
	releaseStop := make(chan struct{})
	var releaseOnce sync.Once
	unlockStop := func() { releaseOnce.Do(func() { close(releaseStop) }) }
	defer unlockStop()

	srv1 := startFakeHolderServer(t, dir, "fence-1", 45501, nil, false)
	var enteredOnce sync.Once
	srv1.onStop = func() {
		stopCalls1.Add(1)
		enteredOnce.Do(func() { close(stopEntered) })
		<-releaseStop
		alive1.Store(false)
		srv1.closeAll()
	}

	// Unattachable second holder (CauseProtocol) whose kill is refused via ErrStartTimeMismatch.
	srv2 := startFakeHolderServer(t, dir, "fence-2", 45502, nil, false)
	srv2.closeAll()
	unattachable(t, dir, srv2.desc, CauseProtocol)

	var started sync.Map
	started.Store(45501, srv1.desc.StartedAt)
	started.Store(45502, srv2.desc.StartedAt)

	var alive sync.Map
	alive.Store(45502, true)
	m := New(Options{
		Dir:            dir,
		Python:         testPython(t),
		RescanInterval: time.Hour,
		start:          fakeHistoricalStartHook(t, &alive),
		alive: func(pid int) bool {
			if pid == 45501 {
				return alive1.Load()
			}
			v, ok := alive.Load(pid)
			return ok && v.(bool)
		},
		procStart: func(pid int) (time.Time, error) {
			if pid == 45502 {
				return time.Unix(int64(srv2.desc.StartedAt), 0).Add(time.Hour), nil
			}
			if v, ok := started.Load(pid); ok {
				return time.Unix(int64(v.(float64)), 0), nil
			}
			return time.Now(), nil
		},
	})
	defer m.Close()
	m.Scan()

	stop1Done := make(chan error, 1)
	go func() { stop1Done <- m.Stop("fence-1") }()
	wstestutil.WaitSignal(t, "Stop(fence-1) entered onStop", stopEntered)

	type fencedRes struct {
		res     StopAllResult
		release func()
	}
	fencedCh := make(chan fencedRes, 1)
	go func() {
		res, release := m.StopAllFenced()
		fencedCh <- fencedRes{res, release}
	}()

	wstestutil.Wait(t, "StopAllFenced joined in-flight Stop(fence-1)", func() (bool, string) {
		m.mu.Lock()
		e := m.entries["fence-1"]
		var waiters int32
		if e != nil && e.stop != nil {
			waiters = e.stop.waiters.Load()
		}
		stopping := m.stopping
		m.mu.Unlock()
		return stopping && waiters == 1, "waiting for StopAllFenced to snapshot and join fence-1"
	})

	unlockStop()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))
	defer timer.Stop()
	if err := <-stop1Done; err != nil {
		t.Fatalf("Stop(fence-1) = %v", err)
	}
	var got fencedRes
	select {
	case got = <-fencedCh:
	case <-timer.C:
		t.Fatal("StopAllFenced did not return")
	}
	if !slices.Equal(got.res.Stopped, []string{"fence-1"}) || len(got.res.Remaining) != 1 || got.res.Remaining[0].ID != "fence-2" {
		t.Fatalf("StopAllFenced = %+v, want stopped=[fence-1] remaining=[fence-2]", got.res)
	}
	if stopCalls1.Load() != 1 {
		t.Fatalf("StopAllFenced sent duplicate stop to in-flight holder: stopCalls=%d", stopCalls1.Load())
	}
	if _, err := m.historicalLaunch(nil); !errors.Is(err, ErrStopping) {
		t.Fatalf("Launch while fenced = %v, want ErrStopping", err)
	}
	got.release()
	if id, err := m.historicalLaunch(nil); err != nil {
		t.Fatalf("Launch after fence release = (%q, %v), want nil", id, err)
	}
}
