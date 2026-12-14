package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The real fence still joins/kills the fixture domain. Only its reported proof
// is faulted, so deterministic classification tests never leak descendants.
func installLockProofFault(fenceErr, releaseErr error) func() {
	oldFence, oldRelease := lockFenceDomain, lockReleaseLease
	lockFenceDomain = func(ctx context.Context, d wslock.Domain) error {
		if err := oldFence(ctx, d); err != nil {
			return err
		}
		return fenceErr
	}
	lockReleaseLease = func(ctx context.Context, lease *wslock.Lease) error {
		if releaseErr != nil {
			return releaseErr
		}
		return oldRelease(ctx, lease)
	}
	return func() { lockFenceDomain, lockReleaseLease = oldFence, oldRelease }
}

func TestLockControllerRetainedResult(t *testing.T) {
	churn := &wslock.ProofChurnError{Attempts: 5}
	for _, tc := range []struct {
		name                                            string
		fence, release                                  error
		retain, wantRetained, wantFetch, releasedInCore bool
		payload, wantCode                               int
	}{
		{"fence-pass", churn, errors.Join(wslock.ErrDomainNotEmpty, churn), true, true, true, false, 0, 0},
		{"fence-fail", churn, churn, true, true, true, false, 17, 17},
		{"release-pass", nil, churn, true, true, true, false, 0, 0},
		{"release-fail", nil, churn, true, true, true, false, 17, 17},
		{"late-proof", churn, nil, true, false, true, true, 0, 0},
		{"plain-error", errors.New("ambiguous"), nil, true, false, false, false, 0, 3},
		{"not-empty", wslock.ErrDomainNotEmpty, nil, true, false, false, false, 0, 3},
		{"untyped-churn", errors.New("process table churn prevented stable emptiness proof"), nil, true, false, false, false, 0, 3},
		{"legacy", churn, nil, false, false, false, false, 0, 3},
		{"release-ambiguous", nil, wslock.ErrDomainNotEmpty, true, false, true, false, 0, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer installLockProofFault(tc.fence, tc.release)()
			events := make(chan wsdashboard.LockWakeBody, 64)
			telemetryDaemonEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
				var b wsdashboard.LockWakeBody
				if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
					t.Error(err)
				}
				events <- b
				w.WriteHeader(http.StatusNoContent)
			})
			root := wstestutil.CanonicalTempDir(t)
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			profile := filepath.Join(root, "profile.json")
			controllerPut(t, profile, `{"lanes":{"default":{"max_concurrent":1}}}`)
			diag := newControllerCapture()
			opts := lockControllerOptions{Domain: uuid.NewString(), Lane: "default", LockRoot: root, ProfileFile: profile, Executable: self, Env: os.Environ(), Payload: []string{self, "remote-fixture", "hold-env", strconv.Itoa(tc.payload)}, Stdout: io.Discard, Stderr: diag}
			retained, notices, fetched, failed := 0, 0, false, 0
			var lease *wslock.Lease
			var resultOutcome string
			var resultCode int
			ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, time.Minute))
			defer cancel()
			code := runLockControllerCore(ctx, opts, nil, lockControllerHooks{
				RetainResult: tc.retain,
				Acquired:     func(l *wslock.Lease) { lease = l },
				ResultRetained: func(err error) {
					retained++
					var typed *wslock.ProofChurnError
					if !errors.As(err, &typed) {
						t.Error(err)
					}
				},
				Notice: func(s string) {
					if strings.Contains(s, "payload result kept") {
						notices++
					}
				},
				AfterFence: func(context.Context, int, string) error { fetched = true; return nil },
				Fail:       func(int, error) { failed++ },
				Result:     func(o string, c int) { resultOutcome, resultCode = o, c },
			})
			bounded, done := context.WithTimeout(context.Background(), lockDrainTimeout)
			if lease == nil {
				t.Error("lease not acquired")
			} else {
				err := lease.ReleaseContext(bounded)
				if tc.releasedInCore {
					if err != nil {
						t.Errorf("late ReleaseContext after in-controller release: %v", err)
					}
				} else if !errors.Is(err, wslock.ErrLeaseAbandoned) {
					t.Errorf("late ReleaseContext after Abandon: err=%v want ErrLeaseAbandoned", err)
				}
			}
			done()
			wantRetained := 0
			if tc.wantRetained {
				wantRetained = 1
			}
			if code != tc.wantCode || retained != wantRetained || notices != wantRetained || fetched != tc.wantFetch || resultCode != code {
				t.Fatalf("code=%d retained=%d notices=%d fetch=%v result=%s/%d diagnostic=%s", code, retained, notices, fetched, resultOutcome, resultCode, diag.String())
			}
			if tc.wantCode == 3 {
				if failed != 1 {
					t.Fatalf("Fail calls=%d", failed)
				}
				return
			}
			wantOutcome := wslock.OutcomeFromExit(tc.payload)
			if resultOutcome != wantOutcome {
				t.Fatalf("outcome=%s", resultOutcome)
			}
			// Read publications directly: Snapshot would reap the deliberately retained
			// dead fixture and hide the retention assertion.
			entries, err := os.ReadDir(filepath.Join(root, "default"))
			if err != nil {
				t.Fatal(err)
			}
			held := false
			for _, e := range entries {
				if strings.Contains(e.Name(), opts.Domain) && strings.Contains(e.Name(), "held") {
					held = true
				}
			}
			if held != tc.wantRetained {
				t.Fatalf("held=%v entries=%v", held, entries)
			}
			for {
				b := spikeResult(t, "terminal retained wake", events)
				if b.Event == "released" {
					if (b.ExitCode == nil || *b.ExitCode != tc.payload) || b.Outcome != wantOutcome {
						t.Fatalf("wake=%+v", b)
					}
					break
				}
			}

		})
	}
}

func TestLockControllerReleaseAfterPayloadStopHasLiveBudget(t *testing.T) {
	old := lockReleaseLease
	defer func() { lockReleaseLease = old }()
	called := false
	lockReleaseLease = func(ctx context.Context, l *wslock.Lease) error {
		called = true
		if ctx.Err() != nil {
			t.Errorf("release context canceled: %v", ctx.Err())
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Error("release lacks deadline")
		}
		return old(ctx, l)
	}
	stop := make(chan struct{})
	a := startLocalLockAttempt(t, t.TempDir(), 0, "hold", lockControllerHooks{PayloadStop: stop})
	spikeResult(t, "payload started", a.out.lines)
	close(stop)
	a.wait(t, 1, wslock.OutcomeStopped)
	if !called {
		t.Fatal("release not called")
	}
}
