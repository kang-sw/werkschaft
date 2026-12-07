package main

import (
	"os"
	"testing"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestLockControllerQueuedCancelWaitsForMarkedStop(t *testing.T) {
	root := t.TempDir()
	atGate, proceed, cancelled := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var identity wslock.Identity
	a := startLocalLockAttempt(t, root, 0, "hold", lockControllerHooks{Event: func(e wslock.Event) {
		switch e.Kind {
		case "held":
			identity = e.Identity
			close(atGate)
			<-proceed
		case "QueueCancelled":
			close(cancelled)
		}
	}})
	// Cleanup unblocks the fixture before startLocalLockAttempt joins it.
	released := false
	t.Cleanup(func() {
		if !released {
			close(proceed)
		}
	})
	wstestutil.WaitSignal(t, "controller paused at tentative acquisition", atGate)
	if err := wslock.CancelQueued(root, "p1", a.opts.Domain); err != nil {
		t.Fatal(err)
	}
	close(proceed)
	released = true
	wstestutil.WaitSignal(t, "controller awaiting marked user stop", cancelled)
	// A transient failed holder stop can retry the consumed token safely.
	if err := wslock.CancelQueued(root, "p1", a.opts.Domain); err != nil {
		t.Fatal(err)
	}
	select {
	case <-a.done:
		t.Fatal("controller exited before the caller could mark its user stop")
	default:
	}
	if a.out.String() != "" {
		t.Fatal("queued cancellation started payload", a.out.String())
	}
	a.stop <- os.Interrupt
	a.wait(t, lockSignalCode(os.Interrupt), wslock.OutcomeCancelled)
	assertLocalLockEmpty(t, a, identity)
}
