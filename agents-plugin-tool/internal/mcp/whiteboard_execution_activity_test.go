package mcp

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestWhiteboardExecutionActivityReplyIDAndRelease(t *testing.T) {
	b := &WhiteboardStores{}
	key := "opaque-session-key"
	id := wsmailbox.ReplyID(key)
	p := &boardExecution{boardKey: key}
	var calls atomic.Int64
	b.SetExecutionReleased(func(got string) {
		if got != id || b.ExecutionActiveForReplyID(got) {
			t.Errorf("release callback: reply=%q active=%t", got, b.ExecutionActiveForReplyID(got))
		}
		calls.Add(1)
	})
	if err := b.reserveExecution(p); err != nil {
		t.Fatal(err)
	}
	if !b.ExecutionActiveForReplyID(id) || b.ExecutionActiveForReplyID(key) || b.ExecutionActiveForReplyID("other") {
		t.Fatal("execution lookup confused session keys and reply IDs")
	}
	if err := b.reserveExecution(&boardExecution{boardKey: key}); err == nil {
		t.Fatal("duplicate writer admitted")
	}
	// Stale release must neither remove the writer nor publish a release.
	b.releaseExecution(&boardExecution{boardKey: key})
	if !b.ExecutionActiveForReplyID(id) || calls.Load() != 0 {
		t.Fatal("stale release changed activity")
	}
	done := make(chan struct{})
	go func() { b.releaseExecution(p); close(done) }()
	wstestutil.WaitSignal(t, "post-unlock release callback reenters store", done)
	b.releaseExecution(p)
	if calls.Load() != 1 || b.ExecutionActiveForReplyID(id) {
		t.Fatalf("release calls=%d active=%t", calls.Load(), b.ExecutionActiveForReplyID(id))
	}
	// Re-admission and a nil callback must also clear the secondary index.
	b.SetExecutionReleased(nil)
	next := &boardExecution{boardKey: key}
	if err := b.reserveExecution(next); err != nil {
		t.Fatal(err)
	}
	b.releaseExecution(p)
	if !b.ExecutionActiveForReplyID(id) {
		t.Fatal("old execution cleared its replacement")
	}
	b.releaseExecution(next)
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.executionReplies) != 0 || len(b.executions) != 0 {
		t.Fatal("released reservations retained index entries")
	}
}

func TestWhiteboardExecutionReleaseCallbackConcurrentRegistration(t *testing.T) {
	b := &WhiteboardStores{}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 100 {
			b.SetExecutionReleased(func(id string) { b.ExecutionActiveForReplyID(id) })
			b.SetExecutionReleased(nil)
		}
	}()
	go func() {
		defer wg.Done()
		for range 100 {
			p := &boardExecution{boardKey: "concurrent-board"}
			if err := b.reserveExecution(p); err != nil {
				t.Error(err)
				return
			}
			b.releaseExecution(p)
		}
	}()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "callback registration and execution release", done)
}
