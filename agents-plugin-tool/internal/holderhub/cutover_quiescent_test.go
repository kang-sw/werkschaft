package holderhub

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestVerifyCutoverQuiescentEmptyAndCanceled(t *testing.T) {
	state := t.TempDir()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if err := VerifyCutoverQuiescent(ctx, state); err != nil {
		t.Fatalf("empty namespaces: %v", err)
	}
	if err := VerifyCutoverQuiescent(nil, state); err != nil {
		t.Fatalf("nil context over empty namespaces: %v", err)
	}
	if err := VerifyCutoverQuiescent(ctx, ""); err == nil {
		t.Fatal("empty dashboard directory accepted")
	}

	deadPath := writeCutoverStopDeadRecord(t, state, "e", "9")
	canceled, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if err := VerifyCutoverQuiescent(canceled, state); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled quiescence = %v, want context canceled", err)
	}
	if _, err := os.Stat(deadPath); err != nil {
		t.Fatalf("canceled quiescence touched the record: %v", err)
	}
}

func TestVerifyCutoverQuiescentRefusesLiveEmptyAndPending(t *testing.T) {
	t.Run("dead record pending restart refuses read-only", func(t *testing.T) {
		state := t.TempDir()
		deadPath := writeCutoverStopDeadRecord(t, state, "e", "9")
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		err := VerifyCutoverQuiescent(ctx, state)
		if !errors.Is(err, ErrCutoverNotQuiescent) {
			t.Fatalf("dead-record quiescence = %v, want not-quiescent", err)
		}
		holderPreflightRequireError(t, err, "pending restart")
		if _, statErr := os.Stat(deadPath); statErr != nil {
			t.Fatalf("quiescence check mutated the pending record: %v", statErr)
		}
	})

	t.Run("live empty holder refuses until stopped", func(t *testing.T) {
		state := t.TempDir()
		holder := startHolderPreflightService(t, state, "c", "d", "core")
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		err := VerifyCutoverQuiescent(ctx, state)
		if !errors.Is(err, ErrCutoverNotQuiescent) {
			t.Fatalf("live-holder quiescence = %v, want not-quiescent", err)
		}
		holderPreflightRequireError(t, err, "live process and socket")
		if _, statErr := os.Stat(holder.recordPath); statErr != nil {
			t.Fatalf("quiescence check touched the live holder: %v", statErr)
		}

		if err := StopPriorMinorHolders(ctx, state); err != nil {
			t.Fatalf("stop empty holder: %v", err)
		}
		if err := VerifyCutoverQuiescent(ctx, state); err != nil {
			t.Fatalf("quiescence after stop: %v", err)
		}
	})

	t.Run("symlinked lock entry refuses", func(t *testing.T) {
		state := t.TempDir()
		dir := filepath.Join(state, "holders-go")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		holderPreflightSymlink(t, filepath.Join(state, "elsewhere"), filepath.Join(dir, "core-v1-test.owner.lock"))
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		if err := VerifyCutoverQuiescent(ctx, state); err == nil {
			t.Fatal("symlinked lock entry accepted")
		}
	})
}
