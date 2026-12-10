package mcp

import (
	"context"
	"sync"
)

// inflight counts detached background work that outlives the call which
// started it, so a shutdown can wait for that work bounded by its own
// context. It starts no goroutine and touches no file; the zero value is
// ready. Every add needs exactly one done.
type inflight struct {
	mu   sync.Mutex
	n    int
	idle chan struct{} // non-nil while n > 0; closed when n returns to zero
}

// add admits one unit of work.
func (f *inflight) add() {
	f.mu.Lock()
	if f.n == 0 {
		f.idle = make(chan struct{})
	}
	f.n++
	f.mu.Unlock()
}

// done retires one unit admitted by add.
func (f *inflight) done() {
	f.mu.Lock()
	f.n--
	if f.n == 0 {
		close(f.idle)
		f.idle = nil
	}
	f.mu.Unlock()
}

// wait blocks until the count first returns to zero or ctx ends. It returns
// 0 once idle, or how many units were still running when ctx ended. Work
// admitted after that idle point is not awaited.
func (f *inflight) wait(ctx context.Context) int {
	f.mu.Lock()
	idle := f.idle
	f.mu.Unlock()
	if idle == nil {
		return 0
	}
	select {
	case <-idle:
		return 0
	case <-ctx.Done():
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.n
	}
}

// hostedRenderReleases tracks the throwaway render servers
// (hostedRenderServer) whose release still waits on their session-start
// tracker check before closing.
var hostedRenderReleases inflight

// DrainBackground waits, bounded by ctx, for the package's detached
// background work that no Server.Close joins: the whiteboard retirement
// sweeps of the shared retirement instance, and hosted render servers whose
// release waits on a session-start tracker check. The daemon calls it once
// its last render caller has stopped; tests call it during cleanup. It
// returns how many of each were still running when ctx ended; zero for both
// means everything drained.
func DrainBackground(ctx context.Context) (sweeps, renders int) {
	return retiredWhiteboardPages.wait(ctx), hostedRenderReleases.wait(ctx)
}
