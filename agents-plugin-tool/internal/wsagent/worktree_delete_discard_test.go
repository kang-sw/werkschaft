package wsagent

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type worktreeDiscardBackend struct {
	Backend
	mu           sync.Mutex
	active, peak int
	calls        map[string]int
	release      <-chan struct{}
}

func (b *worktreeDiscardBackend) DiscardNativeSession(_ context.Context, spec DiscardSpec) error {
	b.mu.Lock()
	b.active++
	if b.active > b.peak {
		b.peak = b.active
	}
	b.calls[spec.SessionID]++
	b.mu.Unlock()
	// Count before blocking, without holding a mutex across the fake walk.
	<-b.release
	b.mu.Lock()
	b.active--
	b.mu.Unlock()
	return nil
}

func TestDeleteIdleWorktreeBoundedDiscard(t *testing.T) {
	if worktreeDiscardCapacity != 2 {
		t.Fatalf("discard capacity = %d, want 2", worktreeDiscardCapacity)
	}
	release, admission := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	admit := sync.OnceFunc(func() { close(admission) })
	defer resume()
	defer admit()
	entered := make(chan struct{})
	timer := make(chan time.Time)
	expire := sync.OnceFunc(func() { close(timer) })
	defer expire()
	b := &worktreeDiscardBackend{calls: map[string]int{}, release: release}
	var first sync.Once
	h, wt, children := worktreeParkFixture(t, worktreeDiscardCapacity+4, func(o *Options) {
		reg := o.Backends[suiteBackend]
		b.Backend = reg.Backend
		reg.Backend = b
		o.Backends[suiteBackend] = reg
		o.Timer = func(time.Duration) (<-chan time.Time, func()) { return timer, func() {} }
		o.parkRace = func(point string, c *conv) {
			if point == "deleteClose" {
				first.Do(func() {
					c.reqs <- func() { close(entered); <-admission }
				})
			}
		}
	})
	expected := map[string]bool{}
	for i, c := range children {
		native := fmt.Sprintf("unshared-discard-%d", i)
		if i == 0 {
			native = ""
		} // A responsive sibling needs no expensive walk.
		if native != "" {
			expected[native] = true
		}
		c.do(func() {
			c.update(func(rec *Record) {
				rec.SessionID = native
				rec.NativeDiscardedAt = h.runner.opts.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
			})
		})
	}
	done := make(chan struct{})
	var busy bool
	var err error
	go func() { defer close(done); busy, err = h.runner.DeleteIdleWorktree(wt, func() error { return nil }) }()
	defer func() {
		expire()
		admit()
		resume() // Release every gate before joining caller or loops.
		wstestutil.WaitSignal(t, "delete caller joined", done)
		for _, c := range children {
			wstestutil.WaitSignal(t, "child loop exited", c.done)
		}
	}()
	wstestutil.WaitSignal(t, "first closure admission blocked", entered)
	expire()
	wstestutil.WaitSignal(t, "deletion timeout returned", done)
	if busy || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("delete busy=%v err=%v", busy, err)
	}
	admit()
	wstestutil.Wait(t, "discard walks overlap", func() (bool, string) {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.active >= worktreeDiscardCapacity, fmt.Sprintf("active=%d peak=%d", b.active, b.peak)
	})
	wstestutil.WaitSignal(t, "responsive sibling closes while walks block", children[0].done)
	resume()
	for _, c := range children {
		wstestutil.WaitSignal(t, "all children closed", c.done)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.peak != worktreeDiscardCapacity || b.active != 0 {
		t.Errorf("full-run peak=%d active=%d capacity=%d", b.peak, b.active, worktreeDiscardCapacity)
	}
	if len(b.calls) != len(expected) {
		t.Errorf("discarded identities=%v want=%v", b.calls, expected)
	}
	for native := range expected {
		if b.calls[native] != 1 {
			t.Errorf("discard %s calls=%d, want 1", native, b.calls[native])
		}
	}
	for _, c := range children {
		rec, ok := h.runner.loadClosedRecord(c.id)
		if !ok || rec.ClosedAt == "" || !rec.nativeDiscardedForClose() {
			t.Errorf("child %s closure/discard incomplete: %+v", c.id, rec)
		}
	}
}
