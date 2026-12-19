package acpshard

import (
	"errors"
	"sync"
	"sync/atomic"

	"github.com/kang-sw/devenv/internal/wsholdergo"
)

// The handler belongs to Core and captures only safe function names while the
// originating panic is still on this stack. Never format its value or payload.
type tenantPanicBoundary struct {
	mu         sync.RWMutex
	handler    func()
	registered bool
	failed     atomic.Bool
	waitFailed atomic.Bool
	isolated   atomic.Bool
}

func (b *tenantPanicBoundary) set(handler func()) {
	b.mu.Lock()
	b.handler = handler
	if handler != nil {
		b.registered = true
	}
	b.mu.Unlock()
}

func (b *tenantPanicBoundary) report(value any) {
	b.mu.RLock()
	handler, registered := b.handler, b.registered
	b.mu.RUnlock()
	if handler == nil && !registered {
		panic(value) // Standalone adapters keep their original panic behavior.
	}
	b.failed.Store(true)
	// A timer may already be runnable after successful CloseHost unregisters
	// Core. Retain no callback, but keep that formerly hosted origin contained.
	if handler != nil {
		handler()
	}
}

// call is used around callbacks and native operations whose caller must keep
// settling its barriers after a panic. Adapter locks must already be released.
func (b *tenantPanicBoundary) call(call func()) (ok bool) {
	defer func() {
		if value := recover(); value != nil {
			b.report(value)
		}
	}()
	call()
	return true
}

var errTenantPanic = errors.New("acpshard: tenant operation panicked")

// tenantLock tracks only the current goroutine's critical section. Unwind it
// before recovering, including router panics, so Core cleanup can take host.mu.
type tenantLock struct {
	mu   *sync.Mutex
	held bool
}

func (l *tenantLock) Lock()   { l.mu.Lock(); l.held = true }
func (l *tenantLock) Unlock() { l.held = false; l.mu.Unlock() }
func (l *tenantLock) release() {
	if l.held {
		l.Unlock()
	}
}

// SetTenantPanicHandler registers Core's optional panic boundary.
func (h *Host) SetTenantPanicHandler(handler func()) { h.tenantPanic.set(handler) }

func (h *Host) recoverTenant() {
	if value := recover(); value != nil {
		h.tenantPanic.report(value)
		h.failTenant()
	}
}

func (h *Host) recoverTenantError(err *error) {
	if value := recover(); value != nil {
		h.tenantPanic.report(value)
		*err = errTenantPanic
		h.failTenant()
	}
}

func (h *Host) tenantCall(call func()) bool {
	if h.tenantPanic.call(call) {
		return true
	}
	h.failTenant()
	return false
}

// Panic isolation publishes virtual failures only after the drain notification.
// Physical cleanup remains owned by CloseHost; no recovered native call proves
// that the process or its descendants have exited.
func (h *Host) failTenant() {
	if !h.tenantPanic.isolated.CompareAndSwap(false, true) {
		return
	}
	h.mu.Lock()
	h.failLocked("tenant_panic", "")
	drain := h.drain
	finish := h.pendingFinish
	h.pendingFinish = nil
	for id, p := range h.children {
		finish = append(finish, finishEntry{proc: p, exit: wsholdergo.ExitStatus{Code: -1, Reason: "tenant_panic"}})
		delete(h.children, id)
	}
	h.mu.Unlock()
	h.triggerDrain(drain)
	for _, entry := range finish {
		entry.proc.finishLocked(entry.exit)
	}
}

func (h *Host) finishPanicWait() {
	select {
	case <-h.hostWaited:
	default:
		close(h.hostWaited)
	}
	if h.tenantPanic.failed.Load() {
		h.failTenant()
	}
}

// hosted stays true after unregistration without retaining Core's callback.
func (b *tenantPanicBoundary) hosted() bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.registered
}

func (h *Host) finishStart(done chan struct{}) {
	if done == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.starting = false
	h.startDone = nil
	close(done)
}

func (h *Host) startPumps(proc wsholdergo.Process, stdoutDone, stderrDone chan struct{}) {
	go h.runStdinWriter(proc)
	go h.runStdoutReader(proc, stdoutDone)
	go h.runStderrReader(proc, stderrDone)
	go h.waitHost(proc, stdoutDone, stderrDone)
}
