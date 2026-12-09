package wsholdergo

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// uncooperativeProcess ignores every stop signal, so the holder's bounded
// cleanup wait must expire and report cleanup_pending.
type uncooperativeProcess struct{ *fakeProcess }

func (p *uncooperativeProcess) SignalTree(string) error { return nil }

// TestStopCleanupPendingCarriesRetryGuidance: a stop whose process tree does
// not drain within the cleanup budget reports cleanup_pending with the retry
// contract, so callers do not mistake an in-flight drain for a terminal failure.
func TestStopCleanupPendingCarriesRetryGuidance(t *testing.T) {
	clock := newClock()
	p := &uncooperativeProcess{fakeProcess: newProcess()}
	s := testService(t, Options{Clock: clock, Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil })})
	// Registered after the service cleanup so the fixture child is reaped
	// before the service shuts down.
	t.Cleanup(p.finish)
	c := testClient(t, s)
	ctx := testContext(t)
	id, err := c.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	st, err := c.Spawn(ctx, fakeSpec(t, id))
	if err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 1)
	go func() { errs <- c.Stop(ctx, id, st.AttachmentEpoch) }()
	// The TERM grace wait expires first; the post-KILL cleanup budget follows.
	wstestutil.Wait(t, "stop TERM grace armed", func() (bool, string) {
		return clock.count() == 1, fmt.Sprintf("timers=%d", clock.count())
	})
	clock.Advance(5 * time.Second)
	wstestutil.Wait(t, "stop cleanup budget armed", func() (bool, string) {
		return clock.count() == 1, fmt.Sprintf("timers=%d", clock.count())
	})
	clock.Advance(2 * time.Second)
	err = <-errs
	var refusal *Error
	if !errors.As(err, &refusal) || refusal.Code != "cleanup_pending" {
		t.Fatalf("stop error=%v, want cleanup_pending", err)
	}
	const guidance = "owned child has not completed cleanup (cleanup in flight; retry exec.stop or exec.tail — the job ends stopped once the process tree drains)"
	if refusal.Message != guidance {
		t.Fatalf("message=%q, want %q", refusal.Message, guidance)
	}
	if !strings.HasPrefix(err.Error(), "cleanup_pending: ") || !strings.Contains(err.Error(), "owned child has not completed cleanup") {
		t.Fatalf("error=%q", err.Error())
	}
	// Let the service reap the fixture child before the service cleanup.
	p.finish()
	waitState(t, s, id, "exited")
}
