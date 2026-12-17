package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Pause the real anchor at its first pre-commit context check. The test can
// expire just this child or stop the controller while Admit is on the stack.
type stalledAdmissionContext struct {
	context.Context
	wait func()
}

func (c stalledAdmissionContext) Err() error {
	c.wait()
	if context.Cause(c.Context) == context.DeadlineExceeded {
		return context.DeadlineExceeded
	}
	return c.Context.Err()
}

// A snapshot could reap a dead holder. Inspect the publication before any
// successor opens the lane, including after an intentionally failed proof.
func checkAdmissionRecord(t *testing.T, root, lane, domain string, wantHeld bool) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, lane))
	if err != nil {
		t.Fatal(err)
	}
	held := false
	for _, e := range entries {
		if strings.Contains(e.Name(), domain) && strings.Contains(e.Name(), "held") {
			held = true
		}
	}
	if held != wantHeld {
		t.Fatalf("held=%v want %v for %s, entries=%v", held, wantHeld, domain, entries)
	}
}

// Check the next timer in order. Skipping an unexpected timer could hide a
// payload deadline armed during queue drain or BeforeRun.
func nextAdmissionTimer(t *testing.T, clock *controllerTimerClock, done <-chan struct{}, want time.Duration) *controllerTimer {
	t.Helper()
	timer, ok := wstestutil.WaitSignalOr(t, "stage timer "+want.String(), done, clock.timerCh)
	if !ok {
		t.Fatalf("controller exited before arming %v timer", want)
	}
	timer.mu.Lock()
	defer timer.mu.Unlock()
	if timer.duration != want {
		t.Fatalf("next timer=%v want %v", timer.duration, want)
	}
	return timer
}

func TestLockAdmission(t *testing.T) {
	for _, tc := range []struct {
		name        string
		timeout     time.Duration
		inAdmit     bool
		outcome     string
		failedProof bool
	}{
		{"before-run/unlimited", 0, false, wslock.OutcomeFail, false},
		{"before-run/timed", time.Second, false, wslock.OutcomeFail, false},
		{"before-run/signal", time.Second, false, wslock.OutcomeStopped, false},
		{"admit/unlimited", 0, true, wslock.OutcomeFail, false},
		{"admit/timed", time.Second, true, wslock.OutcomeFail, false},
		{"admit/remote-cancel", time.Second, true, wslock.OutcomeCancelled, false},
		{"admit/failed-proof", 0, true, wslock.OutcomeFail, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			profile := filepath.Join(root, "profile.json")
			controllerPut(t, profile, `{"lanes":{"p1":{"max_concurrent":1,"elastic":{"max_slots":2}}}}`)
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(root, "ran")
			clock := newControllerTimerClock(time.Unix(20, 0))
			a := &localLockAttempt{out: newControllerCapture(), stderr: newControllerCapture(), stop: make(chan os.Signal, 1), done: make(chan struct{})}
			a.opts = isolatedLockOptions(t, lockControllerOptions{
				Domain: uuid.NewString(), Lane: "p1", LockRoot: root, ProfileFile: profile,
				Exclusive: true, Executable: self, Timeout: tc.timeout, clock: clock,
				Payload: []string{self, "remote-fixture", "hold-env", "0"},
				Env:     append(lockTestEnv(t, os.Environ()), "REMOTE_FIXTURE_FILE="+marker),
				Stdout:  a.out, Stderr: a.stderr,
			})
			ctx, cancel := wstestutil.WaitContext(t)
			entered := make(chan struct{})
			stall := func(stage context.Context) {
				close(entered)
				select {
				case <-stage.Done():
				case <-ctx.Done():
				}
			}
			var expire context.CancelCauseFunc
			var budget time.Duration
			var admissionStopped bool
			a.opts.admitContext = func(parent context.Context, d time.Duration) (context.Context, context.CancelFunc) {
				if !tc.inAdmit {
					t.Error("Admit called after BeforeRun cancellation")
					return context.WithCancel(parent)
				}
				child, stop := context.WithCancelCause(parent)
				budget, expire = d, stop
				return stalledAdmissionContext{child, sync.OnceFunc(func() { stall(child) })}, func() {
					admissionStopped = true
					stop(nil)
				}
			}

			var lease *wslock.Lease
			var failure error
			var offered, published, fetched int
			hooks := lockControllerHooks{
				Acquired: func(l *wslock.Lease) { lease = l },
				BeforeRun: func(stage context.Context) error {
					if !tc.inAdmit {
						stall(stage)
					}
					return nil // Even a late success must not open the gate.
				},
				Admitted:     func() { offered++ },
				OnPayloadPID: func(int) { published++ },
				AfterFence:   func(context.Context, int, string) error { fetched++; return nil },
				Fail:         func(_ int, err error) { failure = err },
				RetainResult: true,
			}
			payloadStop := make(chan struct{})
			if tc.outcome == wslock.OutcomeCancelled {
				hooks.PayloadStop = payloadStop
			}

			// Always fence the real domain. Only the reported proof is faulted.
			original := lockFenceDomain
			t.Cleanup(func() { lockFenceDomain = original })
			churn := &wslock.ProofChurnError{Attempts: 5}
			fences := 0
			lockFenceDomain = func(cleanup context.Context, d wslock.Domain) error {
				fences++
				if _, bounded := cleanup.Deadline(); !bounded || cleanup.Err() != nil {
					t.Errorf("fence budget: bounded=%v err=%v", bounded, cleanup.Err())
				}
				if err := original(cleanup, d); err != nil {
					return err
				}
				if tc.failedProof {
					return churn
				}
				return nil
			}
			go func() {
				defer close(a.done)
				a.code = runLockControllerCore(ctx, a.opts, a.stop, hooks)
			}()
			t.Cleanup(func() { cancel(); wstestutil.WaitSignal(t, "admission controller joined", a.done) })
			wstestutil.WaitSignal(t, "stalled admission stage", entered)
			id := localLockIdentity(t, a, "held")
			if !slices.Equal(lease.Slots, []int{0, 1}) {
				t.Fatalf("exclusive claim missed elastic slot: %v", lease.Slots)
			}
			guard := nextAdmissionTimer(t, clock, a.done, 5*time.Minute)
			if tc.inAdmit && (!guard.stopped.Load() || budget != lockAdmitTimeout || budget <= 0 || budget > 10*time.Second) {
				t.Fatalf("guard stopped=%v, Admit budget=%v", guard.stopped.Load(), budget)
			}

			code := 3
			switch tc.outcome {
			case wslock.OutcomeStopped:
				a.stop <- os.Interrupt
				code = lockSignalCode(os.Interrupt)
			case wslock.OutcomeCancelled:
				close(payloadStop)
				code = 1
			default:
				if tc.inAdmit {
					expire(context.DeadlineExceeded)
				} else {
					clock.advanceTimers(t, a.done, 5*time.Minute)
				}
			}
			a.wait(t, code, tc.outcome)
			if tc.failedProof {
				if !errors.Is(failure, churn) || !errors.Is(lease.ReleaseContext(ctx), wslock.ErrLeaseAbandoned) {
					t.Fatalf("missing failed proof or lease abandonment: %v", failure)
				}
			} else if tc.outcome == wslock.OutcomeFail {
				if !errors.Is(failure, context.DeadlineExceeded) || ctx.Err() != nil {
					t.Fatalf("expiry=%v parent=%v", failure, ctx.Err())
				}
			} else if failure != nil {
				t.Fatalf("stop became failure: %v", failure)
			}
			if fences != 1 || !guard.stopped.Load() || len(clock.timerCh) != 0 {
				t.Fatalf("fences=%d guard stopped=%v unexpected timers=%d", fences, guard.stopped.Load(), len(clock.timerCh))
			}
			wantOffers := 0
			if tc.inAdmit {
				wantOffers = 1
			}
			if offered != wantOffers || admissionStopped != tc.inAdmit || published != 0 || fetched != 0 {
				t.Fatalf("Admitted=%d child stopped=%v PID callbacks=%d fetches=%d", offered, admissionStopped, published, fetched)
			}
			remoteDomainEmpty(t, id)
			checkAdmissionRecord(t, root, a.opts.Lane, a.opts.Domain, tc.failedProof)
			if _, err := os.Stat(marker); !os.IsNotExist(err) || a.out.String() != "" {
				t.Fatalf("unexpected payload: marker=%v stdout=%q", err, a.out.String())
			}

			// A new exclusive attempt must reclaim both slots, including after
			// a fresh dead-holder proof for the abandoned publication.
			lockFenceDomain = original
			next := a.opts
			next.Domain, next.admitContext, next.Timeout = uuid.NewString(), nil, 0
			next.Payload = []string{self, "lock-p1-exit", "0"}
			var reused []int
			var pid int
			got := runLockControllerCore(ctx, next, nil, lockControllerHooks{
				Acquired:     func(l *wslock.Lease) { reused = slices.Clone(l.Slots) },
				OnPayloadPID: func(id int) { pid = id },
			})
			if pid <= 0 || len(clock.timerCh) != 0 {
				t.Fatalf("unlimited successor PID=%d unexpected timers=%d", pid, len(clock.timerCh))
			}
			if got != 0 || !slices.Equal(reused, lease.Slots) {
				t.Fatalf("successor exit=%d slots=%v: %s", got, reused, a.stderr.String())
			}
			checkAdmissionRecord(t, root, next.Lane, a.opts.Domain, false)
		})
	}
}
