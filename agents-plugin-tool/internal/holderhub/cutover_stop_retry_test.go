package holderhub

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// stubCutoverStopChild swaps the child Stop seam for one test and returns a
// call counter reader. The substitute is invoked synchronously on the
// caller's goroutine, so it may use the fixture helpers directly.
func stubCutoverStopChild(t *testing.T, fn func(ctx context.Context, client *core.Client, id string, epoch uint64) error) func() int {
	t.Helper()
	prev := cutoverStopChild
	var calls atomic.Int32
	cutoverStopChild = func(ctx context.Context, client *core.Client, id string, epoch uint64) error {
		calls.Add(1)
		return fn(ctx, client, id, epoch)
	}
	t.Cleanup(func() { cutoverStopChild = prev })
	return func() int { return int(calls.Load()) }
}

var errCutoverInjectedStop = errors.New("injected orphan stop failure")

// TestStopPriorMinorForDeadOwnerForceAfterFailedOrphanStop covers the
// verified-termination fallback reached directly from a failed orphan stop:
// the cutover connection already claimed the running orphan with
// AttachOrphan, so the fallback must reconnect before its fresh detachment
// claims instead of re-attaching on the same connection (which would
// self-deliver a detached event for the old epoch and trip the displaced
// guard). The child Stop failure is injected through the seam and holder
// termination is stubbed, so no real process is stopped or signalled.
func TestStopPriorMinorForDeadOwnerForceAfterFailedOrphanStop(t *testing.T) {
	t.Run("failed orphan stop reconnects and verified termination fires", func(t *testing.T) {
		state := t.TempDir()
		holder := startHolderPreflightService(t, state, "c", "d", "core")
		observer := holderPreflightDial(t, holder.svc)
		raw := spawnCutoverRunningOrphan(t, holder, observer)

		stubCutoverProcessExited(t, func(int) (bool, error) { return true, nil })
		stopCalls := stubCutoverStopChild(t, func(context.Context, *core.Client, string, uint64) error {
			return errCutoverInjectedStop
		})
		terminated := stubCutoverTerminate(t, func(o core.DiscoveryOptions, record core.Record) error {
			if o.Kind != "core" {
				t.Errorf("termination kind = %q, want core", o.Kind)
			}
			if record.PID != holder.record.PID || record.BinaryHash != holder.record.BinaryHash || record.ID != holder.record.ID {
				t.Errorf("termination record = %+v, want the holder record", record)
			}
			// Simulate the production seam's verified exit plus guarded
			// record reclaim: the dead holder can no longer unlink itself.
			return os.Remove(holder.recordPath)
		})
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		if err := StopPriorMinorHoldersForDeadOwner(ctx, state, cutoverForceProof("d")); err != nil {
			t.Fatalf("force fallback after failed orphan stop: %v", err)
		}
		if got := stopCalls(); got != 1 {
			t.Fatalf("injected stop calls = %d, want 1", got)
		}
		if got := terminated(); got != 1 {
			t.Fatalf("verified termination calls = %d, want 1", got)
		}
		if _, err := os.Stat(holder.recordPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("holder record remains after force fallback: %v", err)
		}
		// No exit was fabricated or Acked by the fallback: the injected
		// stop never finished the child, so it stays running and unacked.
		if st := holderPreflightWaitStatus(t, observer, raw, "running", false); st.Acked {
			t.Fatalf("force fallback acked the child: %+v", st)
		}
	})

	t.Run("foreign consumer claiming the child during the failed stop still refuses", func(t *testing.T) {
		state := t.TempDir()
		holder := startHolderPreflightService(t, state, "c", "d", "core")
		observer := holderPreflightDial(t, holder.svc)
		raw := spawnCutoverRunningOrphan(t, holder, observer)

		stubCutoverProcessExited(t, func(int) (bool, error) { return true, nil })
		var foreign *core.Client
		stopCalls := stubCutoverStopChild(t, func(context.Context, *core.Client, string, uint64) error {
			// A genuine foreign consumer attaches while the cutover
			// connection still holds its orphan claim, then the stop
			// fails. The reconnect must not launder this into a
			// provably detached claim.
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			foreign = holderPreflightDial(t, holder.svc)
			if _, err := foreign.Attach(ctx, raw, 0); err != nil {
				return err
			}
			return errCutoverInjectedStop
		})
		terminated := stubCutoverTerminate(t, func(core.DiscoveryOptions, core.Record) error { return nil })
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		err := StopPriorMinorHoldersForDeadOwner(ctx, state, cutoverForceProof("d"))
		if err == nil {
			t.Fatal("foreign-held force fallback succeeded, want refusal")
		}
		if !strings.Contains(err.Error(), "not provably detached") && !strings.Contains(err.Error(), "degraded or displaced") {
			t.Fatalf("foreign-held force fallback error = %v, want a detachment refusal", err)
		}
		if foreign == nil {
			t.Fatal("foreign consumer was never attached")
		}
		if got := stopCalls(); got != 1 {
			t.Fatalf("injected stop calls = %d, want 1", got)
		}
		if got := terminated(); got != 0 {
			t.Fatalf("verified termination calls = %d, want 0", got)
		}
		if _, err := os.Stat(holder.recordPath); err != nil {
			t.Fatalf("foreign-held stop retired the holder: %v", err)
		}
		if st := holderPreflightWaitStatus(t, observer, raw, "running", false); st.Acked {
			t.Fatalf("refused fallback acked the child: %+v", st)
		}
	})
}
