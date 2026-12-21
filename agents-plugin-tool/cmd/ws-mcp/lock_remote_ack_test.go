package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func ackTestWakes(opts lockControllerOptions, send func(context.Context, wsdashboard.LockWakeBody) error) *lockWakes {
	return newLockWakesWithErrSender(opts, "", func(context.Context) func(context.Context, wsdashboard.LockWakeBody) error {
		return send
	}, func() (<-chan time.Time, func()) { return make(chan time.Time), func() {} })
}

func controlExitBody(t *testing.T, w *lockWakes) {
	t.Helper()
	w.remote("released", wslockremote.Control{Type: wslockremote.ControlExit, State: "released", Code: float64(7)})
}

// A ControlExit terminal proof is retried synchronously until the daemon
// confirms it; close cannot return before that confirmation.
func TestLockRemoteAckRetryUntilSuccess(t *testing.T) {
	var attempts atomic.Int32
	var delivered []wsdashboard.LockWakeBody
	var stderr bytes.Buffer
	w := ackTestWakes(lockControllerOptions{Domain: "domain", Lane: "heavy", Remote: lockRemoteOptions{Profile: "build"}, Stderr: &stderr},
		func(_ context.Context, body wsdashboard.LockWakeBody) error {
			if attempts.Add(1) < 3 {
				return errors.New("daemon restarting secret-token-xyz")
			}
			delivered = append(delivered, body)
			return nil
		})
	controlExitBody(t, w)
	w.close()
	if got := attempts.Load(); got != 3 {
		t.Fatalf("attempts=%d, want 3 (2 failures + confirmation)", got)
	}
	if len(delivered) != 1 || delivered[0].Event != "released" {
		t.Fatalf("delivered=%+v", delivered)
	}
	var proof struct {
		Acknowledged bool `json:"cleanup_acknowledged"`
	}
	if err := json.Unmarshal(delivered[0].Remote, &proof); err != nil || !proof.Acknowledged {
		t.Fatalf("delivered remote=%s err=%v", delivered[0].Remote, err)
	}
	if stderr.Len() != 0 {
		t.Fatalf("unexpected diagnostic on eventual success: %q", stderr.String())
	}
}

// While the first terminal attempt is in flight, close waits for the pump's
// bounded retry instead of cancelling it, and a later wake cannot overwrite
// the queued proof (the final transition already won).
func TestLockRemoteAckCloseWaitsForRetry(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var once atomic.Bool
	var attempts atomic.Int32
	var delivered []wsdashboard.LockWakeBody
	w := ackTestWakes(lockControllerOptions{Domain: "domain", Lane: "heavy", Remote: lockRemoteOptions{Profile: "build"}},
		func(_ context.Context, body wsdashboard.LockWakeBody) error {
			n := attempts.Add(1)
			if n == 1 {
				if once.CompareAndSwap(false, true) {
					close(entered)
				}
				<-release
				return errors.New("daemon busy")
			}
			delivered = append(delivered, body)
			return nil
		})
	controlExitBody(t, w)
	done := make(chan struct{})
	go func() {
		w.close()
		close(done)
	}()
	wstestutil.WaitSignal(t, "first terminal attempt entered", entered)
	w.remote("queued", wslockremote.Control{State: "queued", Position: 99})
	close(release)
	wstestutil.WaitSignal(t, "close returned after confirmed proof", done)
	if got := attempts.Load(); got != 2 {
		t.Fatalf("attempts=%d, want 2", got)
	}
	if len(delivered) != 1 || delivered[0].Event != "released" {
		t.Fatalf("later wake displaced proof: %+v", delivered)
	}
	var proof struct {
		Acknowledged bool `json:"cleanup_acknowledged"`
	}
	if err := json.Unmarshal(delivered[0].Remote, &proof); err != nil || !proof.Acknowledged {
		t.Fatalf("delivered remote=%s err=%v", delivered[0].Remote, err)
	}
}

// Exhaustion after the bounded budget surfaces exactly one sanitized
// diagnostic: profile/domain and the attempt count, never the transport
// error, endpoint, or token text.
func TestLockRemoteAckExhaustionSanitizedDiagnostic(t *testing.T) {
	var attempts atomic.Int32
	var firstRemote json.RawMessage
	var stderr bytes.Buffer
	w := ackTestWakes(lockControllerOptions{Domain: "domain", Lane: "heavy", Remote: lockRemoteOptions{Profile: "build"}, Stderr: &stderr},
		func(_ context.Context, body wsdashboard.LockWakeBody) error {
			if attempts.Add(1) == 1 {
				firstRemote = body.Remote
			}
			return fmt.Errorf("dial failed authorization=Bearer secret-token-xyz")
		})
	w.result(wslock.OutcomeFail, 3, "")
	w.remoteNeverStarted("released")
	w.close()
	if got := attempts.Load(); got != terminalProofMaxAttempts {
		t.Fatalf("attempts=%d, want bounded %d", got, terminalProofMaxAttempts)
	}
	var proof struct {
		State string `json:"cleanup_state"`
	}
	if err := json.Unmarshal(firstRemote, &proof); err != nil || proof.State != "never_started" {
		t.Fatalf("proof remote=%s err=%v", firstRemote, err)
	}
	diag := stderr.String()
	if !strings.Contains(diag, "was not confirmed") || !strings.Contains(diag, `"build"`) || !strings.Contains(diag, "domain") {
		t.Fatalf("diagnostic=%q", diag)
	}
	if strings.Contains(diag, "secret-token-xyz") || strings.Contains(diag, "Bearer") || strings.Contains(diag, "dial failed") {
		t.Fatalf("diagnostic leaked transport secret: %q", diag)
	}
	if strings.Count(diag, "\n") != 1 {
		t.Fatalf("diagnostic lines=%d, want exactly 1: %q", strings.Count(diag, "\n"), diag)
	}
}

// Terminal retries rediscover the endpoint after a failed delivery, so a
// restarted daemon (new token) receives the proof within the same budget.
func TestLockRemoteWakeTerminalRediscoveryRetry(t *testing.T) {
	delivered := make(chan wsdashboard.LockWakeBody, 4)
	var discoveries atomic.Int32
	now := time.Unix(100, 0)
	sender := cachedLockWakeSender(func() (wsdashboard.Endpoint, error) {
		return wsdashboard.Endpoint{Token: fmt.Sprint(discoveries.Add(1))}, nil
	}, func(_ context.Context, ep wsdashboard.Endpoint, body wsdashboard.LockWakeBody) error {
		if ep.Token == "1" {
			return errors.New("401 rotated token secret-token-xyz")
		}
		delivered <- body
		return nil
	}, func() time.Time { return now })
	var stderr bytes.Buffer
	w := newLockWakesWithErrSender(lockControllerOptions{Domain: "domain", Lane: "heavy", Remote: lockRemoteOptions{Profile: "build"}, Stderr: &stderr}, "",
		func(context.Context) func(context.Context, wsdashboard.LockWakeBody) error { return sender },
		func() (<-chan time.Time, func()) { return make(chan time.Time), func() {} })
	controlExitBody(t, w)
	w.close()
	if got := discoveries.Load(); got != 2 {
		t.Fatalf("discoveries=%d, want rediscovery after failure", got)
	}
	select {
	case body := <-delivered:
		if body.Event != "released" {
			t.Fatalf("delivered=%+v", body)
		}
	default:
		t.Fatal("terminal proof not delivered after rediscovery")
	}
	if stderr.Len() != 0 {
		t.Fatalf("unexpected diagnostic: %q", stderr.String())
	}
}

// Non-terminal remote wakes keep the coalesced single-slot behavior: a
// failing sender gets one attempt for the coalesced latest snapshot, never a
// synchronous retry loop.
func TestLockRemoteAckNonterminalCoalescedSingleAttempt(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var once atomic.Bool
	var attempts atomic.Int32
	var lastEvent atomic.Value
	w := ackTestWakes(lockControllerOptions{Domain: "domain", Lane: "heavy", Remote: lockRemoteOptions{Profile: "build"}},
		func(_ context.Context, body wsdashboard.LockWakeBody) error {
			n := attempts.Add(1)
			lastEvent.Store(body.Event)
			if n == 1 {
				if once.CompareAndSwap(false, true) {
					close(entered)
				}
				<-release
			}
			return errors.New("daemon unavailable")
		})
	w.remote("queued", wslockremote.Control{State: "queued", Position: 1})
	wstestutil.WaitSignal(t, "first non-terminal attempt entered", entered)
	for i := 0; i < 20; i++ {
		w.remote("queued", wslockremote.Control{State: "queued", Position: i + 2})
	}
	w.remote("running", wslockremote.Control{State: "running"})
	close(release)
	wstestutil.Wait(t, "coalesced latest attempted", func() (bool, string) {
		if attempts.Load() >= 2 {
			return true, ""
		}
		return false, fmt.Sprintf("attempts=%d", attempts.Load())
	})
	w.close()
	if got := attempts.Load(); got != 2 {
		t.Fatalf("non-terminal attempts=%d, want 2 (first + coalesced latest, no retries)", got)
	}
	if lastEvent.Load() != "running" {
		t.Fatalf("last attempted event=%v, want running", lastEvent.Load())
	}
}

// Local wakes preserve their retained-transition behavior even when delivery
// fails: one attempt per retained transition, no terminal-proof retry.
func TestLockLocalWakeNoRetryOnFailure(t *testing.T) {
	var attempts atomic.Int32
	var events []string
	w := ackTestWakes(lockControllerOptions{Payload: []string{"build"}, Cwd: "workspace"},
		func(_ context.Context, body wsdashboard.LockWakeBody) error {
			attempts.Add(1)
			events = append(events, body.Event)
			return errors.New("daemon unavailable")
		})
	w.send("waiting")
	w.send("acquired")
	w.finish("released", wslock.OutcomeTimeout, 124, "")
	w.close()
	if got := attempts.Load(); got != 3 {
		t.Fatalf("local attempts=%d, want 3 retained transitions", got)
	}
	if len(events) != 3 || events[2] != "released" {
		t.Fatalf("local events=%v", events)
	}
}
