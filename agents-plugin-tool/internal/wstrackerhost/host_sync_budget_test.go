package wstrackerhost

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsledger"
	"github.com/kang-sw/devenv/internal/wstracker"
)

// A host operation must pass the parent intact: phase budgets belong to the
// ledger, so time used by an earlier phase cannot cancel a later local step.
func TestAttemptPreservesParentContext(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		t.Run(map[bool]string{false: "live", true: "canceled"}[canceled], func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if canceled {
				cancel()
			}
			h := &Host{}
			st := &store{id: "team", retired: true}
			sentinel := errors.New("phase failed")
			err := h.attempt(ctx, st, "preread", preReadTimeout, func(got context.Context) (wsledger.SyncReport, error) {
				if got != ctx {
					t.Fatal("host replaced the parent with a whole-operation deadline")
				}
				if got.Err() != ctx.Err() {
					t.Fatalf("cancellation = %v, want %v", got.Err(), ctx.Err())
				}
				return wsledger.SyncReport{}, sentinel
			})
			if !errors.Is(err, sentinel) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestAttemptFailureLogsRouteStoreAndBudgets(t *testing.T) {
	var out bytes.Buffer
	h, err := New(Options{Root: t.TempDir(), Log: &out})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	st := &store{id: "team", retired: true}
	sentinel := errors.New("local apply: context deadline exceeded")
	for _, route := range []string{"check", "sync", "preread", "check-all", "poll"} {
		out.Reset()
		err := h.attempt(context.Background(), st, route, preReadTimeout, func(context.Context) (wsledger.SyncReport, error) {
			return wsledger.SyncReport{}, sentinel
		})
		if !errors.Is(err, sentinel) {
			t.Fatalf("%s: %v", route, err)
		}
		for _, want := range []string{"route=" + route, `store="team"`, "stage=ledger", "elapsed=", "budget=45s", "local_budget=1m0s", sentinel.Error()} {
			if !strings.Contains(out.String(), want) {
				t.Fatalf("%s: log %q lacks %q", route, out.String(), want)
			}
		}
	}
}

func TestAttemptRecordsFailureAndRecovery(t *testing.T) {
	w := newWorld(t)
	h := w.machine("a")
	w.register(h, "team", "ada", &wstracker.Profile{Given: "Ada"})
	st := h.stores["team"]
	sentinel := errors.New("local phase failed")
	call := func(context.Context) (wsledger.SyncReport, error) { return wsledger.SyncReport{}, sentinel }
	if err := h.attempt(context.Background(), st, "check", networkTimeout, call); !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	failed := readSyncState(st.entry.Dir)
	if failed.Error != sentinel.Error() || !failed.AttemptedAt.Equal(h.now()) {
		t.Fatalf("failed state = %+v", failed)
	}
	w.clock.Advance(time.Second)
	if err := h.attempt(context.Background(), st, "check", networkTimeout, func(context.Context) (wsledger.SyncReport, error) { return wsledger.SyncReport{}, nil }); err != nil {
		t.Fatal(err)
	}
	recovered := readSyncState(st.entry.Dir)
	if recovered.Error != "" || !recovered.SyncedAt.Equal(h.now()) || !recovered.AttemptedAt.Equal(h.now()) {
		t.Fatalf("recovered state = %+v", recovered)
	}
}

func TestSyncFailureLogRedactsCredentials(t *testing.T) {
	var out bytes.Buffer
	h, err := New(Options{Root: t.TempDir(), Log: &out})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.logSyncFailure("poll", "team", "fetch/network", time.Now(), networkTimeout, errors.New("git fetch https://user:secret-token@example.invalid/x.git/?token=hidden failed"))
	for _, secret := range []string{"user", "secret-token", "hidden"} {
		if strings.Contains(out.String(), secret) {
			t.Fatalf("log contains credential %q", secret)
		}
	}
	if !strings.Contains(out.String(), "example.invalid") {
		t.Fatal("log lost remote host")
	}
}
