package wsdashboard

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// A detached successor that exits before readiness must end the wait at
// once — on the next loop-top check — instead of burning the phased
// detached budget. The empty tick/expired channels prove termination came
// from the exit arm, and exactly two observations (initial + final) prove
// no polling continued past the exit.
func TestWaitForSuccessorDonePreBufferedExit(t *testing.T) {
	for _, exitErr := range []error{nil, errors.New("exit status 1")} {
		name := "exit code 0"
		if exitErr != nil {
			name = "nonzero exit"
		}
		t.Run(name, func(t *testing.T) {
			done := make(chan error, 1)
			done <- exitErr
			var calls atomic.Int32
			var log strings.Builder
			opts := EnsureOptions{
				Version:       "1.0.0",
				SuccessorDone: func() <-chan error { return done },
			}
			got := waitForSuccessorObserved(context.Background(), testClient(), opts, "old", false, &log,
				newSuccessorWaitBudget(time.Unix(0, 0), DefaultStartWait, false),
				make(chan time.Time), nil, func(time.Duration) {},
				func() (Endpoint, error, time.Time) {
					calls.Add(1)
					return Endpoint{}, os.ErrNotExist, time.Unix(0, 0)
				})
			if got {
				t.Fatal("exited detached successor reported ready")
			}
			if calls.Load() != 2 {
				t.Fatalf("observations = %d, want 2 (initial + one final check)", calls.Load())
			}
			if !strings.Contains(log.String(), "detached successor exited before becoming ready") {
				t.Fatalf("log = %q, want detached-exit observation", log.String())
			}
		})
	}
}

// The same fast termination when the exit lands while the wait is blocked
// in its select: the unbuffered send is received only by the wait's exit
// arm, which is the causal barrier for the returned result.
func TestWaitForSuccessorDoneMidWaitExit(t *testing.T) {
	for _, exitErr := range []error{nil, errors.New("exit status 1")} {
		name := "exit code 0"
		if exitErr != nil {
			name = "nonzero exit"
		}
		t.Run(name, func(t *testing.T) {
			done := make(chan error)
			entered := make(chan struct{})
			var enterOnce sync.Once
			finished := make(chan struct{})
			var log strings.Builder
			var got atomic.Bool
			opts := EnsureOptions{
				Version:       "1.0.0",
				SuccessorDone: func() <-chan error { return done },
			}
			go func() {
				defer close(finished)
				got.Store(waitForSuccessorObserved(context.Background(), testClient(), opts, "old", false, &log,
					newSuccessorWaitBudget(time.Unix(0, 0), DefaultStartWait, false),
					make(chan time.Time), nil, func(time.Duration) {},
					func() (Endpoint, error, time.Time) {
						enterOnce.Do(func() { close(entered) })
						return Endpoint{}, os.ErrNotExist, time.Unix(0, 0)
					}))
			}()
			wstestutil.WaitSignal(t, "successor wait entered select", entered)
			done <- exitErr
			wstestutil.WaitSignal(t, "successor wait returned after exit", finished)
			if got.Load() {
				t.Fatal("exited detached successor reported ready")
			}
			if !strings.Contains(log.String(), "detached successor exited before becoming ready") {
				t.Fatalf("log = %q, want detached-exit observation", log.String())
			}
		})
	}
}

// An exit racing an already-healthy endpoint succeeds: the exit arm runs
// exactly one final readiness check before declaring failure.
func TestWaitForSuccessorDoneExitRacingHealthyEndpoint(t *testing.T) {
	d, err := StartDaemon(DaemonOptions{Dir: t.TempDir(), Port: 0, Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	done := make(chan error, 1)
	done <- errors.New("exit status 1")
	observations := []Endpoint{{Token: "old"}, d.endpoint}
	i := 0
	var log strings.Builder
	opts := EnsureOptions{
		Version:       "1.0.0",
		SuccessorDone: func() <-chan error { return done },
	}
	got := waitForSuccessorObserved(context.Background(), testClient(), opts, "old", false, &log,
		newSuccessorWaitBudget(time.Unix(0, 0), DefaultStartWait, false),
		make(chan time.Time), nil, func(time.Duration) {},
		func() (Endpoint, error, time.Time) {
			if i >= len(observations) {
				t.Fatal("wait consumed all fixture observations")
			}
			ep := observations[i]
			i++
			return ep, nil, time.Unix(0, 0)
		})
	if !got {
		t.Fatalf("healthy racing endpoint rejected (log %s)", log.String())
	}
	if i != 2 {
		t.Fatalf("observations = %d, want 2", i)
	}
}

// A healthy daemon whose exit channel never fires during the wait succeeds
// on the first check, and the spawner's cap-1 channel still accepts the
// later exit send without blocking (no reaper goroutine leak).
func TestWaitForSuccessorDoneHealthyNeverFiresDuringWait(t *testing.T) {
	d, err := StartDaemon(DaemonOptions{Dir: t.TempDir(), Port: 0, Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	done := make(chan error, 1)
	var log strings.Builder
	opts := EnsureOptions{
		Version:       "1.0.0",
		SuccessorDone: func() <-chan error { return done },
	}
	got := waitForSuccessorObserved(context.Background(), testClient(), opts, "old", false, &log,
		newSuccessorWaitBudget(time.Unix(0, 0), DefaultStartWait, false),
		make(chan time.Time), nil, func(time.Duration) {},
		func() (Endpoint, error, time.Time) { return d.endpoint, nil, time.Unix(0, 0) })
	if !got {
		t.Fatalf("healthy successor rejected (log %s)", log.String())
	}
	done <- errors.New("later exit")
	if len(done) != 1 {
		t.Fatalf("buffered exits = %d, want 1", len(done))
	}
}

// A nil SuccessorDone hook (and a hook returning a nil channel, as launchd
// spawns do) preserves the existing tick-driven polling behavior. The
// prepared wait never consults the hook: its readiness-pipe admission owns
// failure detection.
func TestWaitForSuccessorDoneNilPreservesPolling(t *testing.T) {
	d, err := StartDaemon(DaemonOptions{Dir: t.TempDir(), Port: 0, Version: "1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	for name, doneFn := range map[string]func() <-chan error{
		"nil hook":    nil,
		"nil channel": func() <-chan error { return nil },
		"never fired": func() <-chan error { return make(chan error) },
		"prepared ignores": func() <-chan error {
			ch := make(chan error, 1)
			ch <- errors.New("prepared exit must be ignored")
			return ch
		},
	} {
		t.Run(name, func(t *testing.T) {
			prepared := name == "prepared ignores"
			ticks := make(chan time.Time, 2)
			ticks <- time.Unix(0, 0)
			ticks <- time.Unix(0, 0)
			observations := []Endpoint{{Token: "old"}, {Token: "old"}, d.endpoint}
			i := 0
			var log strings.Builder
			opts := EnsureOptions{Version: "1.0.0", SuccessorDone: doneFn}
			got := waitForSuccessorObserved(context.Background(), testClient(), opts, "old", prepared, &log,
				newSuccessorWaitBudget(time.Unix(0, 0), DefaultStartWait, false),
				ticks, nil, func(time.Duration) {},
				func() (Endpoint, error, time.Time) {
					if i >= len(observations) {
						t.Fatal("wait consumed all fixture observations")
					}
					ep := observations[i]
					i++
					return ep, nil, time.Unix(0, 0)
				})
			if !got || i != 3 {
				t.Fatalf("got = %v after %d observations, want healthy after 3 (log %s)", got, i, log.String())
			}
		})
	}
}

// Through Ensure, a pre-buffered detached exit returns immediately into
// the existing unavailable classification: the bounded census (injected
// preflight here) owns the typed refusal, with exactly one spawn.
func TestEnsureDetachedExitClassifiesViaCensus(t *testing.T) {
	dir := t.TempDir()
	writeTestMinorFloor(t, dir, "0.55\n")
	done := make(chan error, 1)
	done <- errors.New("exit status 1")
	var spawnCalls, preflightCalls atomic.Int32
	hooks := holderCutoverStartHooks{
		preflight: func(context.Context, string) error {
			preflightCalls.Add(1)
			return ErrCutoverHoldersActive
		},
	}
	opts := ensureOpts(dir, "0.56.0-dev", func([]string) error {
		spawnCalls.Add(1)
		return nil
	})
	opts.SuccessorDone = func() <-chan error { return done }
	var log strings.Builder
	opts.Log = &log
	outcome, err := ensureWithHooks(context.Background(), opts, hooks)
	if outcome != OutcomeUnavailable || !errors.Is(err, ErrCutoverHoldersActive) {
		t.Fatalf("Ensure = (%s, %v), want unavailable holders-active census refusal; log %q", outcome, err, log.String())
	}
	if spawnCalls.Load() != 1 || preflightCalls.Load() != 1 {
		t.Fatalf("spawn/preflight calls = %d/%d, want 1/1", spawnCalls.Load(), preflightCalls.Load())
	}
	if !strings.Contains(log.String(), "detached successor exited") {
		t.Fatalf("log = %q, want detached-exit observation before classification", log.String())
	}
}
