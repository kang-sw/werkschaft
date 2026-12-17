package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type stalledQueueWriter struct {
	*io.PipeWriter
	entered chan []byte
	cancel  context.CancelFunc
}

func (w stalledQueueWriter) Write(p []byte) (int, error) {
	w.entered <- bytes.Clone(p)
	n, err := w.PipeWriter.Write(p)
	// Force the worker's connection-loss cancellation before the writer exits.
	w.cancel()
	return n, err
}

func TestLockRemoteWaitingDrain(t *testing.T) {
	for _, tc := range []struct {
		name    string
		stop    bool
		code    int
		outcome string
	}{
		{"expired", false, 3, wslock.OutcomeFail},
		{"caller-stop", true, 1, wslock.OutcomeCancelled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := wstestutil.CanonicalTempDir(t)
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			clock := newControllerTimerClock(time.Unix(20, 0))
			opts := isolatedLockOptions(t, lockControllerOptions{
				Domain: uuid.NewString(), Lane: "default", LockRoot: root,
				ProfileFile: filepath.Join(root, "absent"), Executable: self,
				Payload: []string{self, "lock-p1-exit", "0"}, Stdout: io.Discard,
				Stderr: newControllerCapture(), clock: clock,
			})
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			parent, stop := context.WithCancel(ctx)
			reader, pipe := io.Pipe()
			writer := stalledQueueWriter{pipe, make(chan []byte, 1), stop}
			conn := wslockremote.NewConn(reader, writer, wslockremote.Nonce{}, wslockremote.ConnOptions{})
			run := newRemoteRun(parent, conn, wslockremote.Control{Domain: opts.Domain, Lane: opts.Lane}, "", stop, root)
			defer run.close()
			hooks := run.hooks()
			proceed := make(chan struct{})
			var identity wslock.Identity
			event := hooks.Event
			hooks.Event = func(e wslock.Event) {
				event(e)
				if e.Kind == "Published:waiting" {
					identity = e.Identity
					select {
					case <-proceed:
					case <-parent.Done():
					}
				}
			}
			var beforeRun, admitted bool
			hooks.BeforeRun = func(context.Context) error { beforeRun = true; return nil }
			hooks.Admitted = func() { admitted = true }
			var failure error
			hooks.Fail = func(_ int, err error) { failure = err }
			done := make(chan struct{})
			var code int
			go func() {
				defer close(done)
				code = runLockControllerCore(parent, opts, nil, hooks)
			}()
			defer func() {
				stop()
				_ = conn.Close()
				wstestutil.WaitSignal(t, "controller joined", done)
			}()

			frame, ok := wstestutil.WaitSignalOr(t, "queued snapshot write", done, writer.entered)
			if !ok || !bytes.Contains(frame, []byte(`"queued"`)) {
				t.Fatalf("expected queued snapshot, got %q, diagnostic %v", frame, opts.Stderr)
			}
			// Publication is paused before the tentative claim.
			select {
			case <-clock.timerCh:
				t.Fatal("drain timer armed while still queued")
			default:
			}
			close(proceed)
			timer, ok := wstestutil.WaitSignalOr(t, "post-acquisition drain timer", done, clock.timerCh)
			if !ok || timer.duration != remoteWaitingDrainTimeout {
				t.Fatalf("missing drain timer or wrong budget: %v", timer)
			}
			remoteHeld(t, root, opts.Lane, opts.Domain)
			if tc.stop {
				stop()
			}
			clock.advanceTimers(t, done, remoteWaitingDrainTimeout)
			wstestutil.WaitSignal(t, "stalled writer and controller drained", done)
			if code != tc.code || run.outcome != tc.outcome || beforeRun || admitted {
				t.Fatalf("code=%d outcome=%s beforeRun=%v admitted=%v diagnostic=%v", code, run.outcome, beforeRun, admitted, opts.Stderr)
			}
			if (tc.stop && failure != nil) || (!tc.stop && !errors.Is(failure, context.DeadlineExceeded)) {
				t.Fatalf("unexpected failure: %v", failure)
			}
			if conn.Err() == nil || parent.Err() == nil || !timer.stopped.Load() {
				t.Fatal("connection, writer or drain timer still active")
			}
			remoteDomainEmpty(t, identity)
			remoteEmpty(t, root, opts.Lane, opts.Domain)
		})
	}
}
