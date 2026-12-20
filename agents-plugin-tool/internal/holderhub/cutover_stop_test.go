package holderhub

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// writeCutoverStopDeadRecord publishes a validated record for a holder
// process that cannot exist (PID 2147483647, closed port 1), so discovery
// proves death from OS identity instead of probing a plausible live PID.
func writeCutoverStopDeadRecord(t *testing.T, root, idDigit, hashDigit string) string {
	t.Helper()
	restartSafe := false
	record := core.Record{
		Schema: 1, ID: strings.Repeat(idDigit, 32), PID: 2147483647, Port: 1,
		Token: strings.Repeat("a", 64), Kind: "core", ProtocolVersion: core.ProtocolVersion,
		BinaryHash: strings.Repeat(hashDigit, 64),
		StartedAt:  time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339Nano),
		StartTicks: 1, RestartSafe: &restartSafe,
	}
	if err := record.Validate(record.Generation() + ".json"); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "holders-go")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, record.Generation()+".json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestStopPriorMinorHoldersArgumentsAndCanceledContext(t *testing.T) {
	if err := StopPriorMinorHolders(context.Background(), ""); err == nil {
		t.Fatal("empty dashboard directory accepted")
	}

	state := t.TempDir()
	if err := StopPriorMinorHolders(nil, state); err != nil {
		t.Fatalf("nil context over empty namespaces: %v", err)
	}

	deadPath := writeCutoverStopDeadRecord(t, state, "e", "9")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := StopPriorMinorHolders(ctx, state)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled stop = %v, want context canceled", err)
	}
	if _, statErr := os.Stat(deadPath); statErr != nil {
		t.Fatalf("canceled stop touched holder record: %v", statErr)
	}
}

func TestStopPriorMinorHoldersDeadOnlyReclamation(t *testing.T) {
	t.Run("dead record is reclaimed", func(t *testing.T) {
		state := t.TempDir()
		deadPath := writeCutoverStopDeadRecord(t, state, "e", "9")
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		if err := StopPriorMinorHolders(ctx, state); err != nil {
			t.Fatalf("dead-only stop: %v", err)
		}
		if _, err := os.Stat(deadPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("dead record remains after stop: %v", err)
		}
	})

	t.Run("dead sibling reclaimed while idle live holder retires", func(t *testing.T) {
		state := t.TempDir()
		deadPath := writeCutoverStopDeadRecord(t, state, "e", "9")
		holder := startHolderPreflightService(t, state, "c", "d", "core")
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		if err := StopPriorMinorHolders(ctx, state); err != nil {
			t.Fatalf("mixed dead and idle stop: %v", err)
		}
		if _, err := os.Stat(deadPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("dead record remains after mixed stop: %v", err)
		}
		if _, err := os.Stat(holder.recordPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("idle holder record remains after stop: %v", err)
		}
	})

	t.Run("unsupported record is preserved", func(t *testing.T) {
		state := t.TempDir()
		path := writeCutoverStopDeadRecord(t, state, "e", "9")
		broken := []byte("{broken\n")
		if err := os.WriteFile(path, broken, 0o600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		err := StopPriorMinorHolders(ctx, state)
		holderPreflightRequireError(t, err, "unsupported or unreadable")
		if errors.Is(err, ErrCutoverHoldersActive) {
			t.Fatalf("unsupported record classified as active holders: %v", err)
		}
		got, readErr := os.ReadFile(path)
		if readErr != nil || string(got) != string(broken) {
			t.Fatalf("unsupported record changed: %q (%v)", got, readErr)
		}
	})
}

func TestValidateHolderClientLifecycleClassification(t *testing.T) {
	state := t.TempDir()
	holder := startHolderPreflightService(t, state, "c", "d", "core")
	client := holderPreflightDial(t, holder.svc)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()

	if err := ValidateHolderClient(ctx, nil); err == nil || !strings.Contains(err.Error(), "nil") {
		t.Fatalf("nil client validation = %v, want nil-client error", err)
	}
	canceled, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if err := ValidateHolderClient(canceled, client); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled validation = %v, want context canceled", err)
	}
	if err := ValidateHolderClient(ctx, client); err != nil {
		t.Fatalf("empty holder validation: %v", err)
	}

	raw := holderPreflightSpawn(t, client, "core")
	holderPreflightWaitStatus(t, client, raw, "running", false)
	before := holderPreflightTree(t, state)
	if err := ValidateHolderClient(ctx, client); !errors.Is(err, ErrCutoverHoldersActive) {
		t.Fatalf("running validation = %v, want holders-active", err)
	}
	if after := holderPreflightTree(t, state); len(before) != len(after) {
		t.Fatalf("validation changed the holder namespace tree")
	}

	holder.finishAll()
	holderPreflightWaitStatus(t, client, raw, "exited", false)
	if err := ValidateHolderClient(ctx, client); !errors.Is(err, ErrCutoverHoldersActive) {
		t.Fatalf("unacked validation = %v, want holders-active", err)
	}

	if err := client.Ack(ctx, raw); err != nil {
		t.Fatal(err)
	}
	holderPreflightWaitStatus(t, client, raw, "exited", true)
	if err := ValidateHolderClient(ctx, client); err != nil {
		t.Fatalf("acked validation: %v", err)
	}
}

func TestStopPriorMinorHoldersRunningOrphanRefusalIsRecoverable(t *testing.T) {
	state := t.TempDir()
	holder := startHolderPreflightService(t, state, "c", "d", "core")

	spawner := holderPreflightDial(t, holder.svc)
	raw := holderPreflightSpawn(t, spawner, "core")
	holderPreflightWaitStatus(t, spawner, raw, "running", false)
	// Closing the spawner connection orphans the child: it stays running
	// with no consuming connection, so the stop routine may orphan-stop it.
	if err := spawner.Close(); err != nil {
		t.Fatal(err)
	}
	observer := holderPreflightDial(t, holder.svc)

	runCtx, runCancel := wstestutil.WaitContext(t)
	defer runCancel()
	ctx, cancel := context.WithCancel(runCtx)
	defer cancel()
	done := make(chan struct{})
	var stopErr error
	go func() {
		defer close(done)
		stopErr = StopPriorMinorHolders(ctx, state)
	}()

	// The exit observed here was produced by the stop routine itself.
	holderPreflightWaitStatus(t, observer, raw, "exited", false)
	if _, err := os.Stat(holder.recordPath); err != nil {
		t.Fatalf("holder retired before any original-consumer Ack: %v", err)
	}

	cancel()
	wstestutil.WaitSignal(t, "cutover stop returned after cancellation", done)
	if !errors.Is(stopErr, context.Canceled) {
		t.Fatalf("canceled stop = %v, want context canceled", stopErr)
	}
	if _, err := os.Stat(holder.recordPath); err != nil {
		t.Fatalf("canceled stop retired the holder: %v", err)
	}
	holderPreflightWaitStatus(t, observer, raw, "exited", false)

	// The preserved exit remains settleable: once the observing owner
	// Acks it, a fresh stop attempt may retire the now-idle holder.
	ackCtx, ackCancel := wstestutil.WaitContext(t)
	defer ackCancel()
	if err := observer.Ack(ackCtx, raw); err != nil {
		t.Fatal(err)
	}
	holderPreflightWaitStatus(t, observer, raw, "exited", true)
	if err := StopPriorMinorHolders(ackCtx, state); err != nil {
		t.Fatalf("retry stop after Ack: %v", err)
	}
	if _, err := os.Stat(holder.recordPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("holder record remains after retry stop: %v", err)
	}
}

func TestStopPriorMinorChildAckedClassification(t *testing.T) {
	for _, tc := range []struct {
		state string
		acked bool
		want  bool
		known bool
	}{
		{"exited", true, true, true},
		{"exited", false, false, true},
		{"pending", false, false, true},
		{"pending", true, false, true},
		{"running", false, false, true},
		{"cleanup_pending", false, false, true},
		{"reserved", false, false, true},
		{"", false, false, false},
		{"gone", true, false, false},
	} {
		acked, known := cutoverChildAcked(core.Status{State: tc.state, Acked: tc.acked})
		if acked != tc.want || known != tc.known {
			t.Errorf("cutoverChildAcked(%q, %v) = (%v, %v), want (%v, %v)",
				tc.state, tc.acked, acked, known, tc.want, tc.known)
		}
	}

	if got := nextCutoverStopPollInterval(100 * time.Millisecond); got != 200*time.Millisecond {
		t.Fatalf("poll backoff = %v, want 200ms", got)
	}
	if got := nextCutoverStopPollInterval(600 * time.Millisecond); got != time.Second {
		t.Fatalf("poll backoff cap = %v, want 1s", got)
	}
	if got := nextCutoverStopPollInterval(2 * time.Second); got != time.Second {
		t.Fatalf("poll backoff clamp = %v, want 1s", got)
	}
}
