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
