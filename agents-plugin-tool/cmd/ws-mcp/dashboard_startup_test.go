package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRemoteMailAfterRefresh(t *testing.T) {
	refreshed := make(chan struct{})
	waiting := make(chan struct{})
	reconciled := make(chan struct{})
	started := make(chan struct{})
	var reconcileCalls, bridgeCalls atomic.Int32
	stop := startRemoteMailAfterRefreshWithWaitHook(context.Background(), refreshed, func() {
		close(waiting)
	}, func(context.Context) error {
		select {
		case <-refreshed:
		default:
			t.Error("reconcile ran before initial refresh completed")
		}
		reconcileCalls.Add(1)
		close(reconciled)
		return nil
	}, func(context.Context) error {
		select {
		case <-reconciled:
		default:
			t.Error("bridge before reconcile")
		}
		bridgeCalls.Add(1)
		close(started)
		return nil
	}, io.Discard)
	defer stop()
	wstestutil.WaitSignal(t, "worker reached refresh wait gate", waiting)
	// Yield so a missing refresh select would enter reconcile immediately.
	for range 16 {
		runtime.Gosched()
	}
	if reconcileCalls.Load() != 0 || bridgeCalls.Load() != 0 {
		t.Fatalf("callbacks ran before refresh closed: reconcile=%d bridge=%d", reconcileCalls.Load(), bridgeCalls.Load())
	}
	close(refreshed)
	wstestutil.WaitSignal(t, "bridge started after reconcile", started)
	if reconcileCalls.Load() != 1 || bridgeCalls.Load() != 1 {
		t.Fatalf("unexpected callback counts: reconcile=%d bridge=%d", reconcileCalls.Load(), bridgeCalls.Load())
	}
}

func TestRemoteMailAfterRefreshCancelWhileWaiting(t *testing.T) {
	refreshed := make(chan struct{})
	waiting := make(chan struct{})
	var reconcileCalls, bridgeCalls atomic.Int32
	stop := startRemoteMailAfterRefreshWithWaitHook(context.Background(), refreshed, func() {
		close(waiting)
	}, func(context.Context) error {
		reconcileCalls.Add(1)
		return nil
	}, func(context.Context) error {
		bridgeCalls.Add(1)
		return nil
	}, io.Discard)
	wstestutil.WaitSignal(t, "worker reached refresh wait gate", waiting)
	// Yield so a broken gate would run callbacks before stop cancels the live parent.
	for range 16 {
		runtime.Gosched()
	}
	done := make(chan struct{})
	go func() { stop(); close(done) }()
	wstestutil.WaitSignal(t, "stop joined live waiter without refresh", done)
	if reconcileCalls.Load() != 0 || bridgeCalls.Load() != 0 {
		t.Fatalf("callbacks ran while waiting for refresh: reconcile=%d bridge=%d", reconcileCalls.Load(), bridgeCalls.Load())
	}
}

func TestRemoteMailAfterRefreshCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	stop := startRemoteMailAfterRefresh(ctx, make(chan struct{}), func(context.Context) error { t.Error("reconcile after cancellation"); return nil }, func(context.Context) error { t.Error("bridge after cancellation"); return nil }, io.Discard)
	done := make(chan struct{})
	go func() { stop(); close(done) }()
	wstestutil.WaitSignal(t, "cancelled waiter joined without refresh", done)
}

func TestHashExecutableStableInfo(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "exe")
	if err := os.WriteFile(exe, []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	sum, info := hashExecutableWithStableInfo(exe)
	if sum == "" || info == nil {
		t.Fatal("stable file lost identity")
	}
	_, info = hashExecutableWithInfo(exe, func(string) string {
		if err := os.WriteFile(exe, []byte("changed size"), 0600); err != nil {
			t.Fatal(err)
		}
		return sum
	})
	if info != nil {
		t.Fatal("changed file retained identity")
	}
}

func TestRemoteMailAfterRefreshStopJoinsReconcile(t *testing.T) {
	refreshed := make(chan struct{})
	close(refreshed)
	entered := make(chan struct{})
	exited := make(chan struct{})
	stop := startRemoteMailAfterRefresh(context.Background(), refreshed, func(ctx context.Context) error {
		close(entered)
		<-ctx.Done()
		close(exited)
		return ctx.Err()
	}, func(context.Context) error { t.Error("bridge started during shutdown"); return nil }, io.Discard)
	defer stop()
	wstestutil.WaitSignal(t, "reconcile entered", entered)
	stop()
	select {
	case <-exited:
	default:
		t.Fatal("stop did not join reconcile")
	}
}

func TestStartupReadyBarrier(t *testing.T) {
	t.Run("initial_refresh_before_post_start", func(t *testing.T) {
		initialRefreshDone := make(chan struct{})
		postStartDone := make(chan struct{})
		daemonDone := make(chan struct{})
		waits := make(chan struct{}, 4)
		readyCh := make(chan struct{})
		var readyCalls, abortCalls atomic.Int32

		stop := startStartupReadyBarrierWithWaitHook(
			initialRefreshDone,
			postStartDone,
			daemonDone,
			func() { waits <- struct{}{} },
			func() {
				select {
				case <-initialRefreshDone:
				default:
					t.Error("onReady fired before initialRefreshDone closed")
				}
				select {
				case <-postStartDone:
				default:
					t.Error("onReady fired before postStartDone closed")
				}
				if readyCalls.Add(1) == 1 {
					close(readyCh)
				}
			},
			func() { abortCalls.Add(1) },
		)
		defer stop()

		wstestutil.WaitSignal(t, "barrier entered first wait", waits)
		close(initialRefreshDone)
		wstestutil.WaitSignal(t, "barrier advanced to second wait after initialRefreshDone", waits)
		if readyCalls.Load() != 0 || abortCalls.Load() != 0 {
			t.Fatalf("callbacks fired early: ready=%d abort=%d", readyCalls.Load(), abortCalls.Load())
		}

		close(postStartDone)
		wstestutil.WaitSignal(t, "onReady fired after both channels closed", readyCh)
		stop()
		if readyCalls.Load() != 1 || abortCalls.Load() != 0 {
			t.Fatalf("unexpected callback counts: ready=%d abort=%d", readyCalls.Load(), abortCalls.Load())
		}
	})

	t.Run("post_start_before_initial_refresh", func(t *testing.T) {
		initialRefreshDone := make(chan struct{})
		postStartDone := make(chan struct{})
		daemonDone := make(chan struct{})
		waits := make(chan struct{}, 4)
		readyCh := make(chan struct{})
		var readyCalls, abortCalls atomic.Int32

		stop := startStartupReadyBarrierWithWaitHook(
			initialRefreshDone,
			postStartDone,
			daemonDone,
			func() { waits <- struct{}{} },
			func() {
				select {
				case <-initialRefreshDone:
				default:
					t.Error("onReady fired before initialRefreshDone closed")
				}
				select {
				case <-postStartDone:
				default:
					t.Error("onReady fired before postStartDone closed")
				}
				if readyCalls.Add(1) == 1 {
					close(readyCh)
				}
			},
			func() { abortCalls.Add(1) },
		)
		defer stop()

		wstestutil.WaitSignal(t, "barrier entered first wait", waits)
		close(postStartDone)
		wstestutil.WaitSignal(t, "barrier advanced to second wait after postStartDone", waits)
		if readyCalls.Load() != 0 || abortCalls.Load() != 0 {
			t.Fatalf("callbacks fired early: ready=%d abort=%d", readyCalls.Load(), abortCalls.Load())
		}

		close(initialRefreshDone)
		wstestutil.WaitSignal(t, "onReady fired after both channels closed", readyCh)
		stop()
		if readyCalls.Load() != 1 || abortCalls.Load() != 0 {
			t.Fatalf("unexpected callback counts: ready=%d abort=%d", readyCalls.Load(), abortCalls.Load())
		}
	})

	t.Run("daemon_done_aborts_before_both_complete", func(t *testing.T) {
		initialRefreshDone := make(chan struct{})
		postStartDone := make(chan struct{})
		daemonDone := make(chan struct{})
		waits := make(chan struct{}, 4)
		abortCh := make(chan struct{})
		var readyCalls, abortCalls atomic.Int32

		stop := startStartupReadyBarrierWithWaitHook(
			initialRefreshDone,
			postStartDone,
			daemonDone,
			func() { waits <- struct{}{} },
			func() { readyCalls.Add(1) },
			func() {
				if abortCalls.Add(1) == 1 {
					close(abortCh)
				}
			},
		)
		defer stop()

		wstestutil.WaitSignal(t, "barrier entered first wait", waits)
		close(initialRefreshDone)
		wstestutil.WaitSignal(t, "barrier advanced to second wait", waits)
		close(daemonDone)
		wstestutil.WaitSignal(t, "onAbort fired on daemonDone", abortCh)
		stop()
		if readyCalls.Load() != 0 || abortCalls.Load() != 1 {
			t.Fatalf("unexpected callback counts: ready=%d abort=%d", readyCalls.Load(), abortCalls.Load())
		}
	})

	t.Run("stop_before_both_complete", func(t *testing.T) {
		initialRefreshDone := make(chan struct{})
		postStartDone := make(chan struct{})
		daemonDone := make(chan struct{})
		var readyCalls, abortCalls atomic.Int32

		stop := startStartupReadyBarrier(
			initialRefreshDone,
			postStartDone,
			daemonDone,
			func() { readyCalls.Add(1) },
			func() { abortCalls.Add(1) },
		)

		joined := make(chan struct{})
		go func() {
			stop()
			// Repeated stop must remain idempotent.
			stop()
			close(joined)
		}()
		wstestutil.WaitSignal(t, "stop joined barrier cleanly", joined)
		if readyCalls.Load() != 0 || abortCalls.Load() != 1 {
			t.Fatalf("unexpected callback counts: ready=%d abort=%d", readyCalls.Load(), abortCalls.Load())
		}
	})

	t.Run("production_wrapper_completes", func(t *testing.T) {
		initialRefreshDone := make(chan struct{})
		postStartDone := make(chan struct{})
		daemonDone := make(chan struct{})
		readyCh := make(chan struct{})
		var readyCalls, abortCalls atomic.Int32

		stop := startStartupReadyBarrier(
			initialRefreshDone,
			postStartDone,
			daemonDone,
			func() {
				if readyCalls.Add(1) == 1 {
					close(readyCh)
				}
			},
			func() { abortCalls.Add(1) },
		)
		defer stop()

		close(initialRefreshDone)
		close(postStartDone)
		wstestutil.WaitSignal(t, "wrapper fired onReady", readyCh)
		stop()
		if readyCalls.Load() != 1 || abortCalls.Load() != 0 {
			t.Fatalf("unexpected callback counts: ready=%d abort=%d", readyCalls.Load(), abortCalls.Load())
		}
	})
}
