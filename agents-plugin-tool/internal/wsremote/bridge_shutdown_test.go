package wsremote

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestBridgeCloseBoundsStalledJoin(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Skip the already separately bounded directory flush.
	var mu sync.Mutex
	warned := false
	b := &Bridge{ctx: ctx, cancel: cancel, started: true, done: make(chan struct{}), opts: BridgeOptions{CloseTimeout: time.Millisecond, Logf: func(string, ...any) { mu.Lock(); warned = true; mu.Unlock() }}}
	b.workers.Add(1)
	t.Cleanup(func() { close(b.done); b.workers.Done() })
	closed := make(chan struct{})
	go func() { _ = b.Close(); close(closed) }()
	wstestutil.WaitSignal(t, "close returns while event loop is stalled", closed)
	mu.Lock()
	got := warned
	mu.Unlock()
	if !got {
		t.Error("missing shutdown deadline warning")
	}
	// Cleanup releases the deliberately stalled joins, including on failure.
}
