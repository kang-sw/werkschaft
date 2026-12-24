package wsagent

import (
	"context"
	"os"
	"time"
)

// Allow both the EOF and SIGTERM grace periods plus the forced kill wait.
// Snapshot the default once, independent of individual stream tests' overrides.
var ephemeralShutdownTimeout = 3 * closeGrace

// The slot gate protects the current generation. Once detached, cleanup owns
// this value alone, even if a successor has already started on the same slot.
type ephemeralGeneration struct {
	proc           Process
	childExits     []<-chan struct{}
	pendingSend    <-chan error
	pendingControl <-chan error
	controls       processControls
	lifecycle      LifecyclePolicy
	statePruner    ephemeralStatePruner
	turns          int
	tokens         int64
	resets         int
	sessionID      string
	stateDir       string
	epoch          uint64
	// procCancel cancels the context handed to Backend.Start. It is stored
	// here at publication and called by cleanup (retirement), so a
	// successful process is governed by the pool context until it retires
	// rather than by the bounded start attempt.
	procCancel context.CancelFunc
}

// Only a background owner may wait indefinitely. Close can unblock a pending
// operation, but even a successful Close need not have joined that operation.
func (g ephemeralGeneration) cleanup() {
	if g.procCancel != nil {
		g.procCancel()
	}
	if g.proc != nil {
		if err := g.proc.Close(); err != nil && len(g.childExits) == 0 {
			// A backend without a child barrier reports exit via Events.
			for range g.proc.Events() {
			}
		}
	}
	if g.pendingSend != nil {
		<-g.pendingSend
	}
	if g.pendingControl != nil {
		<-g.pendingControl
	}
	for _, exited := range g.childExits {
		<-exited
	}
	if g.stateDir != "" {
		_ = os.RemoveAll(g.stateDir)
	}
}

// closeEvicted runs outside p.mu. The caller reserves one p.wg reference
// per slot before dropping the lock so shutdown cannot race lease release.
// Each slot signals once, even if the caller does not wait for cleanup.
func (p *EphemeralPool) closeEvicted(slots []*ephemeralSlot) <-chan struct{} {
	if len(slots) == 0 {
		return nil
	}
	done := make(chan struct{}, len(slots))
	for _, slot := range slots {
		gen := slot.ephemeralGeneration
		slot.ephemeralGeneration = ephemeralGeneration{}
		go func() {
			defer p.wg.Done()
			gen.cleanup()
			done <- struct{}{}
		}()
	}
	return done
}

// retire keeps the gate through normal cleanup. On timeout the caller can
// hand off the empty slot while cleanup retains the pool's scratch lease.
func (p *EphemeralPool) retire(slot *ephemeralSlot) {
	p.wg.Add(1) // the gate owner still holds its call reference
	done := p.closeEvicted([]*ephemeralSlot{slot})
	waitEphemeralCleanup(done, 1, p.recoveryTimeout)
}

func waitEphemeralCleanup(done <-chan struct{}, count int, timeout time.Duration) {
	if count == 0 {
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for range count {
		select {
		case <-done:
		case <-timer.C:
			return
		}
	}
}
