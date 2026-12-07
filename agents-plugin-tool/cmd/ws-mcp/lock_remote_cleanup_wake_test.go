package main

import (
	"encoding/json"
	"io"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func init() {
	if os.Getenv("LOCK_REMOTE_HELLO_HANG_TEST") != "1" {
		return
	}
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

// Canceling a remote controller during the hello phase before ControlStart
// must emit a single terminal wake carrying never_started, never a duplicate.
func TestLockRemoteControllerHelloCancelEmitsSingleNeverStartedWake(t *testing.T) {
	f := newControllerFixture(t)
	cancelCh := make(chan struct{})
	opts := f.opts
	opts.Domain = uuid.NewString()
	opts.Remote.Cancel = cancelCh
	opts.Env = append(os.Environ(), "LOCK_REMOTE_HELLO_HANG_TEST=1")

	clock := newControllerTimerClock(time.Unix(20, 0))
	events := make(chan wsdashboard.LockWakeBody, 16)
	a := f.start(t, opts, lockRemoteControllerDeps{
		Clock:     clock,
		Keepalive: time.Minute,
		Wakes:     controllerWakeEvents(events),
	})
	wstestutil.WaitSignal(t, "watchdog initialized", clock.ready)
	_ = clock.waitTimer(t, time.Minute)

	close(cancelCh)
	_ = clock.waitTimer(t, lockRemoteStopTimeout)
	clock.advanceTimers(t, a.done, lockRemoteStopTimeout)

	wantCode := lockSignalCode(os.Interrupt)
	a.wait(t, wantCode)
	close(events)

	var wakes []wsdashboard.LockWakeBody
	for ev := range events {
		wakes = append(wakes, ev)
	}
	if len(wakes) != 1 {
		t.Fatalf("expected 1 wake on hello cancel, got %d: %+v", len(wakes), wakes)
	}
	w := wakes[0]
	if w.Event != "canceled" || w.Outcome != wslock.OutcomeCancelled {
		t.Fatalf("unexpected wake event/outcome: %+v", w)
	}
	var remote map[string]any
	if err := json.Unmarshal(w.Remote, &remote); err != nil {
		t.Fatalf("unmarshal remote wake %q: %v", w.Remote, err)
	}
	if remote["cleanup_state"] != "never_started" || remote["cleanup_acknowledged"] != nil {
		t.Fatalf("unexpected remote proof payload: %s", w.Remote)
	}
}
