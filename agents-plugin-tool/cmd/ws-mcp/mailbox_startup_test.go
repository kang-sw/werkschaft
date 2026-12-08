package main

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestMailboxStartupReliefWaitsAndCancels(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	refreshed := make(chan struct{})
	var calls atomic.Int32
	stop := startMailboxReliefAfterRefresh(ctx, refreshed, func() { calls.Add(1) })
	close(refreshed)
	stop()
	if calls.Load() != 0 {
		t.Fatal("canceled startup ran relief")
	}

	refreshed = make(chan struct{})
	called := make(chan struct{})
	stop = startMailboxReliefAfterRefresh(context.Background(), refreshed, func() { calls.Add(1); close(called) })
	close(refreshed)
	wstestutil.WaitSignal(t, "startup relief", called)
	stop()
	if calls.Load() != 1 {
		t.Fatal("relief call count", calls.Load())
	}
}

func TestMailboxStartupReliefStopJoins(t *testing.T) {
	refreshed := make(chan struct{})
	close(refreshed)
	entered, release := make(chan struct{}), make(chan struct{})
	stop := startMailboxReliefAfterRefresh(context.Background(), refreshed, func() { close(entered); <-release })
	wstestutil.WaitSignal(t, "relief entered", entered)
	stopped := make(chan struct{})
	go func() { stop(); close(stopped) }()
	select {
	case <-stopped:
		t.Fatal("stop returned during relief")
	default:
	}
	close(release)
	wstestutil.WaitSignal(t, "relief joined", stopped)
}
