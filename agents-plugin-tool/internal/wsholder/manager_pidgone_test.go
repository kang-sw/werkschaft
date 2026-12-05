package wsholder

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPIDGoneRequiresStableIdentityOrDeadPID(t *testing.T) {
	for _, tc := range []struct {
		name                string
		recorded, current   uint64
		alive, detect, want bool
		tickErr             error
	}{
		{name: "live wall clock mismatch", alive: true, detect: true},
		{name: "proven reuse", recorded: 10, current: 11, alive: true, detect: true, want: true},
		{name: "ticks unavailable falls back to wall clock", recorded: 10, alive: true, detect: true},
		{name: "tick read fails", recorded: 10, alive: true, detect: true, tickErr: errors.New("unavailable")},
		{name: "same ticks", recorded: 10, current: 10, alive: true, detect: true},
		{name: "reuse detection disabled", recorded: 10, current: 11, alive: true},
		{name: "dead PID", detect: true, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			desc := Descriptor{PID: 123, StartedAt: 100, StartTicks: tc.recorded}
			m := New(Options{
				alive:     func(int) bool { return tc.alive },
				procTicks: func(int) (uint64, error) { return tc.current, tc.tickErr },
				procStart: func(int) (time.Time, error) { return time.Unix(110, 0), nil },
			})
			defer m.Close()
			if got := m.pidGone(desc, tc.detect); got != tc.want {
				t.Fatalf("pidGone = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestStopKeepsLiveHolderAfterWallClockStep(t *testing.T) {
	dir := filepath.Join(t.TempDir(), DirName)
	release := make(chan struct{})
	defer close(release)
	srv, entered := startSilentStopServer(t, dir, "clock-step", 45301, release)
	clock := newFakeStopClock(time.Now())
	var stepped atomic.Bool
	var kills atomic.Int32
	m := New(Options{
		Dir:             dir,
		clock:           clock,
		stopWait:        time.Second,
		stopKillConfirm: time.Second / 4,
		alive:           func(int) bool { return true },
		procStart: func(int) (time.Time, error) {
			start := time.Unix(0, int64(srv.desc.StartedAt*float64(time.Second)))
			if stepped.Load() {
				start = start.Add(10 * time.Second)
			}
			return start, nil
		},
		kill: func(int) error { kills.Add(1); return nil },
	})
	defer m.Close()
	m.Scan()
	done := make(chan struct{})
	var stopErr error
	go func() { stopErr = m.Stop(srv.desc.ID); close(done) }()
	wstestutil.WaitSignal(t, "protocol stop entered", entered)
	stepped.Store(true)
	clock.advance(time.Second)
	wstestutil.WaitSignal(t, "Stop refused after clock step", done)
	if !errors.Is(stopErr, ErrStartTimeMismatch) {
		t.Fatalf("Stop = %v, want ErrStartTimeMismatch", stopErr)
	}
	if kills.Load() != 0 {
		t.Fatalf("kill called %d times", kills.Load())
	}
	m.mu.Lock()
	retained := m.entries[srv.desc.ID] != nil
	m.mu.Unlock()
	if !retained {
		t.Fatal("live holder registration removed")
	}
	if _, err := os.Stat(filepath.Join(srv.dir, descriptorName)); err != nil {
		t.Fatalf("descriptor not retained: %v", err)
	}
}
