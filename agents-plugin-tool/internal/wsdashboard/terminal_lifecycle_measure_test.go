package wsdashboard

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdertest"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Opt-in supporting measurements: the overlay script instruments actual direct
// os calls. A normal test run neither adds instrumentation nor waits for the
// intentionally retained baseline holder. File-handle and Python calls are
// outside these counters; this is not a syscall trace.
func terminalMeasureCounters() map[string]int64 {
	out := map[string]int64{}
	for k, v := range wsstate.FileIOCounters() {
		if strings.HasPrefix(k, "file_io_terminal_scope_") {
			out[strings.TrimPrefix(k, "file_io_terminal_scope_")] = v
		}
	}
	return out
}
func terminalMeasureReport(t *testing.T, action string, start time.Time, visible time.Duration, before map[string]int64, retained bool) {
	t.Helper()
	delta := terminalMeasureCounters()
	for k, v := range before {
		delta[k] -= v
	}
	raw, _ := json.Marshal(delta)
	t.Logf("MEASURE action=%s visible_ms=%.3f observation_ms=%.3f retained=%v direct_os_attempts=%s", action, float64(visible)/float64(time.Millisecond), float64(time.Since(start))/float64(time.Millisecond), retained, raw)
}

func TestTerminalLifecycleMeasurement(t *testing.T) {
	if os.Getenv("WS_TERMINAL_MEASURE") == "" {
		t.Skip("run scripts/measure-terminal-lifecycle.py")
	}
	prior := os.Getenv("WS_TERMINAL_MEASURE") == "before"
	for _, action := range []string{"exit", "detach", "close", "restart"} {
		t.Run(action, func(t *testing.T) {
			dir, python := termHoldersDir(t)
			f := startFrozenLegacyTermFixture(t, dir, python, 0)
			info := f.create(t, "{}")
			c := f.open(t, info.ID, 0)
			c.typeLine(t, "echo ready-$((1+1))")
			c.waitText(t, "ready-2")
			before := terminalMeasureCounters()
			start := time.Now()
			var visible time.Duration
			retained := false
			switch action {
			case "exit":
				c.typeLine(t, "echo final-$((40+2)); exit 7")
				termWait(t, "visible exit", func() bool { c.mu.Lock(); defer c.mu.Unlock(); return c.exit != nil })
				visible = time.Since(start)
				if prior {
					// The pre-reap baseline intentionally observes holder retention for 350ms.
					// testwait:allow opt-in pre-reap retention observation window
					time.Sleep(350 * time.Millisecond)
				} else {
					termWait(t, "exit cleanup", func() bool { _, err := os.Stat(filepath.Join(dir, info.ID)); return os.IsNotExist(err) })
				}
				_, err := os.Stat(filepath.Join(dir, info.ID))
				retained = err == nil
			case "detach":
				term := f.d.terminals.get(info.ID)
				c.conn.Close()
				termWait(t, "viewer detach", func() bool { term.mu.Lock(); defer term.mu.Unlock(); return len(term.viewers) == 0 })
				visible = time.Since(start)
			case "close":
				if _, err := f.d.terminals.close(info.ID); err != nil {
					t.Fatal(err)
				}
				visible = time.Since(start)
			case "restart":
				c.conn.Close()
				f.d.Close()
				f = startFrozenLegacyTermFixture(t, dir, python, 0)
				c = f.open(t, info.ID, 0)
				c.waitText(t, "ready-2")
				c.typeLine(t, "echo resumed-$((3+3))")
				c.waitText(t, "resumed-6")
				visible = time.Since(start)
			}
			terminalMeasureReport(t, action, start, visible, before, retained)
		})
	}
}

// OnExit is the real manager's persistence callback, called under unchanged
// opMu after stopping a real Python holder. The 100ms gate models slow exit
// persistence/AV and makes launch serialization observable without a new hook
// or a production lock change.
func TestTerminalLifecycleLaunchBehindRealReap(t *testing.T) {
	if os.Getenv("WS_TERMINAL_MEASURE") == "" {
		t.Skip("opt-in latency experiment")
	}
	if os.Getenv("WS_TERMINAL_MEASURE") == "before" {
		t.Skip("prior registry has no background reap")
	}
	dir, python := termHoldersDir(t)
	entered, release := make(chan struct{}), make(chan struct{})
	m := wsholdertest.New(wsholder.Options{Dir: dir, Python: python, OnExit: func(_ wsholder.Descriptor, _ wsholder.Exit) error {
		select {
		case <-entered:
		default:
			close(entered)
			<-release
		}
		return nil
	}})
	defer m.Close()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	ts := newTerminals(m, io.Discard)
	m.AddSink(ts)
	ts.firstScan()
	create := func() (TerminalInfo, error) { return ts.create("livesession", t.TempDir(), termTestShell(), 14, 80) }
	start := time.Now()
	info, err := create()
	if err != nil {
		t.Fatal(err)
	}
	isolated := time.Since(start)
	if err := m.Client(info.ID).Input([]byte("exit 0\n"), false); err != nil {
		t.Fatal(err)
	}
	watchdog1 := time.NewTimer(time.Until(wstestutil.Deadline(t, 5*time.Second)))
	defer watchdog1.Stop()
	select {
	case <-entered:
	case <-watchdog1.C:
		t.Fatal("real background reap did not reach OnExit")
	}
	type outcome struct {
		info    TerminalInfo
		err     error
		elapsed time.Duration
	}
	done := make(chan outcome, 1)
	begin := time.Now()
	go func() { i, e := create(); done <- outcome{i, e, time.Since(begin)} }()
	timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 100*time.Millisecond)))
	defer timer.Stop()
	select {
	case got := <-done:
		t.Fatalf("create passed opMu while reap callback held it: %+v", got)
	case <-timer.C:
	}
	blocked := time.Since(begin)
	close(release)
	var got outcome
	watchdog2 := time.NewTimer(time.Until(wstestutil.Deadline(t, 5*time.Second)))
	defer watchdog2.Stop()
	select {
	case got = <-done:
	case <-watchdog2.C:
		t.Fatal("create did not resume after reap released opMu")
	}
	if got.err != nil {
		t.Fatal(got.err)
	}
	t.Logf("CONTENTION isolated_create_ms=%.3f observed_block_ms=%.3f concurrent_create_ms=%.3f injected_callback_hold_ms=100", float64(isolated)/float64(time.Millisecond), float64(blocked)/float64(time.Millisecond), float64(got.elapsed)/float64(time.Millisecond))
	if _, err := ts.close(got.info.ID); err != nil {
		t.Fatal(err)
	}
}

// Observe ordinary holder shutdown as well as the deliberately slow callback
// experiment above. The host only timestamps Stop; Manager still owns opMu.
type terminalMeasureStopHost struct {
	frozenLegacyTerminalHost
	entered  chan struct{}
	finished chan time.Duration
	once     sync.Once
}

func (h *terminalMeasureStopHost) Stop(id string) error {
	start := time.Now()
	first := false
	h.once.Do(func() { first = true; close(h.entered) })
	err := h.Manager.Stop(id)
	if first {
		h.finished <- time.Since(start)
	}
	return err
}
func TestTerminalLifecycleNaturalReapContention(t *testing.T) {
	if os.Getenv("WS_TERMINAL_MEASURE") != "after" {
		t.Skip("current opt-in reap measurement")
	}
	dir, python := termHoldersDir(t)
	m := wsholdertest.New(wsholder.Options{Dir: dir, Python: python})
	defer m.Close()
	h := &terminalMeasureStopHost{frozenLegacyTerminalHost: m, entered: make(chan struct{}), finished: make(chan time.Duration, 1)}
	ts := newTerminals(h, io.Discard)
	m.AddSink(ts)
	ts.firstScan()
	cwd := t.TempDir()
	info, err := ts.create("livesession", cwd, termTestShell(), 14, 80)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Client(info.ID).Input([]byte("exit 0\n"), false); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "background reap entered Stop", h.entered)
	// The completion channel proves shutdown was still underway at launch.
	select {
	case elapsed := <-h.finished:
		t.Fatalf("holder shutdown finished before contention measurement: %s", elapsed)
	default:
	}
	start := time.Now()
	second, err := ts.create("livesession", cwd, termTestShell(), 14, 80)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	var stopElapsed time.Duration
	watchdog3 := time.NewTimer(time.Until(wstestutil.Deadline(t, 5*time.Second)))
	defer watchdog3.Stop()
	select {
	case stopElapsed = <-h.finished:
	case <-watchdog3.C:
		t.Fatal("background Stop did not finish")
	}
	t.Logf("NATURAL_CONTENTION real_reap_stop_ms=%.3f concurrent_create_ms=%.3f launch_delay_after_stop_entry_ms=10 injected_delay_ms=0", float64(stopElapsed)/float64(time.Millisecond), float64(elapsed)/float64(time.Millisecond))
	// Stop through Manager directly so the one-shot timestamp host is not reused.
	if err := m.Stop(second.ID); err != nil {
		t.Fatal(err)
	}
}
